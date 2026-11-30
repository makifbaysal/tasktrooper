package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

type ActivityStore struct {
	pool *DB
}

func NewActivityStore(pool *DB) *ActivityStore {
	return &ActivityStore{pool: pool}
}

func (a *ActivityStore) CreateRun(ctx context.Context, sessionID *uuid.UUID, requestID, model string) (domain.SessionRun, error) {
	var run domain.SessionRun
	err := a.pool.QueryRow(ctx, `
		INSERT INTO session_runs (session_id, request_id, model, status)
		VALUES ($1, $2, $3, 'running')
		RETURNING id, session_id, request_id, status, model, started_at, completed_at
	`, sessionID, requestID, model).Scan(
		&run.ID, &run.SessionID, &run.RequestID, &run.Status, &run.Model, &run.StartedAt, &run.CompletedAt,
	)
	if err != nil {
		return domain.SessionRun{}, fmt.Errorf("create run: %w", err)
	}
	return run, nil
}

func (a *ActivityStore) CompleteRun(ctx context.Context, runID uuid.UUID, status string) error {
	_, err := a.pool.Exec(ctx, `
		UPDATE session_runs SET
			status = CASE WHEN session_runs.status = 'cancelled' THEN 'cancelled' ELSE $2 END,
			completed_at = now()
		WHERE id = $1
	`, runID, status)
	return err
}

func (a *ActivityStore) CancelRun(ctx context.Context, runID uuid.UUID) (bool, error) {
	var id uuid.UUID
	err := a.pool.QueryRow(ctx, `
		UPDATE session_runs SET status = 'cancelled', completed_at = now()
		WHERE id = $1 AND status = 'running'
		RETURNING id
	`, runID).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("cancel run: %w", err)
	}
	return true, nil
}

func (a *ActivityStore) RunStatus(ctx context.Context, runID uuid.UUID) (string, error) {
	var status string
	err := a.pool.QueryRow(ctx, `SELECT status FROM session_runs WHERE id = $1`, runID).Scan(&status)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", fmt.Errorf("run status: %w", err)
	}
	return status, nil
}

func (a *ActivityStore) AppendStep(ctx context.Context, runID uuid.UUID, stepType string, payload []byte) error {
	if len(payload) == 0 || string(payload) == "null" {
		payload = []byte("{}")
	}
	_, err := a.pool.Exec(ctx, `
		INSERT INTO session_steps (run_id, step_type, payload) VALUES ($1, $2, $3)
	`, runID, stepType, payload)
	return err
}

func (a *ActivityStore) ListRunsBySession(ctx context.Context, sessionID uuid.UUID, limit int) ([]domain.SessionRun, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := a.pool.Query(ctx, `
		SELECT sr.id, sr.session_id, sr.request_id, sr.status, sr.model, sr.started_at, sr.completed_at,
			`+staleRunSQL+`
		FROM session_runs sr WHERE sr.session_id = $1 ORDER BY sr.started_at DESC LIMIT $2
	`, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRuns(rows)
}

func (a *ActivityStore) ListStepsByRun(ctx context.Context, runID uuid.UUID) ([]domain.SessionStep, error) {
	rows, err := a.pool.Query(ctx, `
		SELECT id, run_id, step_type, payload, created_at
		FROM session_steps WHERE run_id = $1 ORDER BY created_at ASC, id ASC
	`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSteps(rows)
}

func (a *ActivityStore) ListStepsByRunSince(ctx context.Context, runID uuid.UUID, since time.Time) ([]domain.SessionStep, error) {
	rows, err := a.pool.Query(ctx, `
		SELECT id, run_id, step_type, payload, created_at
		FROM session_steps WHERE run_id = $1 AND created_at >= $2 ORDER BY created_at ASC, id ASC
	`, runID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSteps(rows)
}

func scanSteps(rows pgx.Rows) ([]domain.SessionStep, error) {
	var steps []domain.SessionStep
	for rows.Next() {
		var s domain.SessionStep
		if err := rows.Scan(&s.ID, &s.RunID, &s.StepType, &s.Payload, &s.CreatedAt); err != nil {
			return nil, err
		}
		if len(s.Payload) == 0 || string(s.Payload) == "null" {
			s.Payload = json.RawMessage("{}")
		}
		steps = append(steps, s)
	}
	return steps, rows.Err()
}

func (a *ActivityStore) FailInterruptedRuns(ctx context.Context) (int, error) {
	tag, err := a.pool.Exec(ctx, `
		UPDATE session_runs SET status = $1, completed_at = now()
		WHERE status = $2
	`, domain.SessionRunStatusFailed, domain.SessionRunStatusRunning)
	if err != nil {
		return 0, fmt.Errorf("fail interrupted runs: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// staleRunSQL reports whether session_runs row sr reads running while nothing
// executes it. A chat turn beats every 30 seconds, so minutes of silence mean
// its process died. A row without a heartbeat was started by a board run
// (task_agent_runs carries that one's heartbeat and the board settles it) or
// by a server older than the column, so it takes a full day without a sign of
// life: a live run must never be failed. Every age is the database's clock.
const staleRunSQL = `(sr.status = 'running' AND CASE
	WHEN sr.heartbeat_at IS NOT NULL THEN sr.heartbeat_at < now() - interval '5 minutes'
	ELSE sr.started_at < now() - interval '24 hours'
		AND NOT EXISTS (
			SELECT 1 FROM session_steps st
			WHERE st.run_id = sr.id AND st.created_at > now() - interval '24 hours'
		)
		AND NOT EXISTS (
			SELECT 1 FROM task_agent_runs tar
			WHERE tar.session_run_id = sr.id AND tar.status = 'running'
		)
	END)`

func (a *ActivityStore) HeartbeatRun(ctx context.Context, runID uuid.UUID) error {
	if _, err := a.pool.Exec(ctx, `
		UPDATE session_runs SET heartbeat_at = now() WHERE id = $1 AND status = 'running'
	`, runID); err != nil {
		return fmt.Errorf("heartbeat run: %w", err)
	}
	return nil
}

func (a *ActivityStore) FailStaleRuns(ctx context.Context, sessionID uuid.UUID, live []uuid.UUID) (int, error) {
	if live == nil {
		live = []uuid.UUID{}
	}
	tag, err := a.pool.Exec(ctx, `
		UPDATE session_runs sr SET status = 'failed', completed_at = now()
		WHERE sr.session_id = $1 AND sr.id <> ALL($2::uuid[]) AND `+staleRunSQL,
		sessionID, live)
	if err != nil {
		return 0, fmt.Errorf("fail stale runs: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// A session run of an older server or of a board run has no heartbeat of its
// own, so a row whose server died reads 'running' until it is settled. The
// boot sweep settles those on a database this process started, FailStaleRuns
// when someone reads the session; a run whose heartbeat stopped is not
// reported active, and neither is one without a heartbeat past activeRunMaxAge that has shown no sign of
// life (a step, or its board run's heartbeat) within activeRunQuietFor is not
// reported active, so one dead row cannot hold the desktop awake for good.
const (
	activeRunMaxAge   = "6 hours"
	activeRunQuietFor = "30 minutes"
)

func (a *ActivityStore) ListActiveRuns(ctx context.Context) ([]domain.SessionRun, error) {
	rows, err := a.pool.Query(ctx, `
		SELECT sr.id, sr.session_id, sr.request_id, sr.status, sr.model, sr.started_at, sr.completed_at,
			s.agent_id, s.title
		FROM session_runs sr
		LEFT JOIN sessions s ON s.id = sr.session_id
		WHERE sr.status = 'running'
		  AND NOT `+staleRunSQL+`
		  AND (
			sr.heartbeat_at IS NOT NULL OR
			sr.started_at > now() - $1::interval
			OR EXISTS (
				SELECT 1 FROM session_steps st
				WHERE st.run_id = sr.id AND st.created_at > now() - $2::interval
			)
			OR EXISTS (
				SELECT 1 FROM task_agent_runs tar
				WHERE tar.session_run_id = sr.id AND tar.status = 'running'
				  AND tar.updated_at > now() - $2::interval
			)
		  )
		ORDER BY sr.started_at DESC
	`, activeRunMaxAge, activeRunQuietFor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runs []domain.SessionRun
	for rows.Next() {
		var r domain.SessionRun
		var title *string
		if err := rows.Scan(&r.ID, &r.SessionID, &r.RequestID, &r.Status, &r.Model, &r.StartedAt, &r.CompletedAt,
			&r.AgentID, &title); err != nil {
			return nil, err
		}
		if title != nil {
			r.Title = *title
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

func scanRuns(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]domain.SessionRun, error) {
	var runs []domain.SessionRun
	for rows.Next() {
		var r domain.SessionRun
		if err := rows.Scan(&r.ID, &r.SessionID, &r.RequestID, &r.Status, &r.Model, &r.StartedAt, &r.CompletedAt, &r.Stale); err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}
