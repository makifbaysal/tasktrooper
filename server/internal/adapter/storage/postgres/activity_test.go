package postgres_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/suite"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/storage/postgres"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/platform/database"
)

type ActivityStoreSuite struct {
	suite.Suite
	ctx    context.Context
	cancel context.CancelFunc
	pg     *database.Embedded
	pool   *pgxpool.Pool
	db     *postgres.DB
	store  *postgres.ActivityStore
	repoID uuid.UUID
}

func TestActivityStoreSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping embedded postgres integration test in short mode")
	}
	suite.Run(t, new(ActivityStoreSuite))
}

func (s *ActivityStoreSuite) SetupSuite() {
	s.ctx, s.cancel = context.WithCancel(context.Background())
	startupCtx, cancelStartup := context.WithTimeout(s.ctx, 3*time.Minute)
	defer cancelStartup()

	pg, err := newTestDatabase(startupCtx)
	s.Require().NoError(err)
	s.pg = pg
	pool, err := pgxpool.New(s.ctx, pg.DSN())
	s.Require().NoError(err)
	s.pool = pool
	s.db = postgres.NewDB(pool)
	s.store = postgres.NewActivityStore(s.db)

	repo, err := postgres.NewRepositoryStore(s.db).Create(s.ctx, "activity-test", "", "/tmp/activity-test-"+uuid.New().String(), "", "")
	s.Require().NoError(err)
	s.repoID = repo.ID
}

func (s *ActivityStoreSuite) TearDownSuite() {
	if s.pool != nil {
		s.pool.Close()
	}
	if s.pg != nil {
		_ = s.pg.Stop()
	}
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *ActivityStoreSuite) SetupTest() {
	_, err := s.pool.Exec(s.ctx, `DELETE FROM session_runs`)
	s.Require().NoError(err)
}

func (s *ActivityStoreSuite) newRun() domain.SessionRun {
	sess, err := postgres.NewSessionStore(s.db).Create(s.ctx, "activity chat", "sonnet", "/tmp/activity-chat", nil, nil, nil)
	s.Require().NoError(err)
	run, err := s.store.CreateRun(s.ctx, &sess.ID, "req-"+uuid.NewString(), "sonnet")
	s.Require().NoError(err)
	return run
}

func (s *ActivityStoreSuite) startedAgo(runID uuid.UUID, age time.Duration) {
	_, err := s.pool.Exec(s.ctx, `UPDATE session_runs SET started_at = now() - $2::interval WHERE id = $1`, runID, age.String())
	s.Require().NoError(err)
}

func (s *ActivityStoreSuite) stepAgo(runID uuid.UUID, age time.Duration) {
	s.Require().NoError(s.store.AppendStep(s.ctx, runID, "llm_call", []byte(`{}`)))
	_, err := s.pool.Exec(s.ctx, `UPDATE session_steps SET created_at = now() - $2::interval WHERE run_id = $1`, runID, age.String())
	s.Require().NoError(err)
}

func (s *ActivityStoreSuite) boardRunHeartbeatAgo(sessionRunID uuid.UUID, age time.Duration) {
	tasks := postgres.NewBoardTaskStore(s.db)
	num, err := tasks.NextTaskNumber(s.ctx, "task")
	s.Require().NoError(err)
	task, err := tasks.Create(s.ctx, domain.BoardTask{
		RepositoryID: s.repoID,
		TaskNumber:   num,
		Title:        "activity-test",
		TaskType:     "task",
		Column:       domain.TaskColumn("backlog"),
		Priority:     domain.TaskPriorityMedium,
		CreatedBy:    "test",
	})
	s.Require().NoError(err)
	agent, err := postgres.NewCatalogStore(s.db).CreateAgent(s.ctx, domain.Agent{
		Name:         "activity-test-" + uuid.NewString(),
		ProviderType: domain.LLMProviderAnthropic,
		Model:        "test-model",
	})
	s.Require().NoError(err)
	event, err := postgres.NewBoardEventStore(s.db).Create(s.ctx, domain.BoardEvent{
		RepositoryID: s.repoID,
		TaskID:       task.ID,
		EventType:    domain.BoardEventTaskAssigned,
		Payload:      json.RawMessage(`{}`),
	})
	s.Require().NoError(err)
	run, err := postgres.NewTaskAgentRunStore(s.db).Create(s.ctx, domain.TaskAgentRun{
		TaskID:       task.ID,
		AgentID:      agent.ID,
		BoardEventID: event.ID,
		SessionRunID: &sessionRunID,
		Status:       domain.TaskAgentRunStatusRunning,
	})
	s.Require().NoError(err)
	_, err = s.pool.Exec(s.ctx, `UPDATE task_agent_runs SET updated_at = now() - $2::interval WHERE id = $1`, run.ID, age.String())
	s.Require().NoError(err)
}

func (s *ActivityStoreSuite) runStatus(runID uuid.UUID) (string, *time.Time) {
	var status string
	var completedAt *time.Time
	s.Require().NoError(s.pool.QueryRow(s.ctx,
		`SELECT status, completed_at FROM session_runs WHERE id = $1`, runID).Scan(&status, &completedAt))
	return status, completedAt
}

func (s *ActivityStoreSuite) TestFailInterruptedRunsSettlesOnlyRunsStillRunning() {
	interrupted := s.newRun()
	completed := s.newRun()
	s.Require().NoError(s.store.CompleteRun(s.ctx, completed.ID, domain.SessionRunStatusCompleted))
	cancelled := s.newRun()
	_, err := s.store.CancelRun(s.ctx, cancelled.ID)
	s.Require().NoError(err)

	n, err := s.store.FailInterruptedRuns(s.ctx)

	s.Require().NoError(err)
	s.Equal(1, n)
	status, completedAt := s.runStatus(interrupted.ID)
	s.Equal(domain.SessionRunStatusFailed, status)
	s.NotNil(completedAt)
	status, _ = s.runStatus(completed.ID)
	s.Equal(domain.SessionRunStatusCompleted, status)
	status, _ = s.runStatus(cancelled.ID)
	s.Equal(domain.SessionRunStatusCancelled, status)

	active, err := s.store.ListActiveRuns(s.ctx)
	s.Require().NoError(err)
	s.Empty(active)
}

func (s *ActivityStoreSuite) TestListActiveRunsLeavesOutLongRunsWithNoSignOfLife() {
	tests := []struct {
		name   string
		setup  func(runID uuid.UUID)
		listed bool
	}{
		{"just started", func(uuid.UUID) {}, true},
		{"started 5h ago with no step yet", func(id uuid.UUID) { s.startedAgo(id, 5*time.Hour) }, true},
		{"started 7h ago, step a minute ago", func(id uuid.UUID) {
			s.startedAgo(id, 7*time.Hour)
			s.stepAgo(id, time.Minute)
		}, true},
		{"started 7h ago, board heartbeat a minute ago", func(id uuid.UUID) {
			s.startedAgo(id, 7*time.Hour)
			s.boardRunHeartbeatAgo(id, time.Minute)
		}, true},
		{"started 7h ago, last step 31m ago", func(id uuid.UUID) {
			s.startedAgo(id, 7*time.Hour)
			s.stepAgo(id, 31*time.Minute)
		}, false},
		{"started 7h ago, board heartbeat 31m ago", func(id uuid.UUID) {
			s.startedAgo(id, 7*time.Hour)
			s.boardRunHeartbeatAgo(id, 31*time.Minute)
		}, false},
		{"started 7h ago, never stepped", func(id uuid.UUID) { s.startedAgo(id, 7*time.Hour) }, false},
	}
	for _, tt := range tests {
		s.Run(tt.name, func() {
			s.SetupTest()
			run := s.newRun()
			tt.setup(run.ID)

			active, err := s.store.ListActiveRuns(s.ctx)

			s.Require().NoError(err)
			ids := make([]uuid.UUID, 0, len(active))
			for _, r := range active {
				ids = append(ids, r.ID)
			}
			if tt.listed {
				s.Equal([]uuid.UUID{run.ID}, ids)
			} else {
				s.Empty(ids)
			}
		})
	}
}

func (s *ActivityStoreSuite) heartbeatAgo(runID uuid.UUID, age time.Duration) {
	s.Require().NoError(s.store.HeartbeatRun(s.ctx, runID))
	_, err := s.pool.Exec(s.ctx, `UPDATE session_runs SET heartbeat_at = now() - $2::interval WHERE id = $1`, runID, age.String())
	s.Require().NoError(err)
}

func (s *ActivityStoreSuite) TestFailStaleRunsNeverTouchesALiveRun() {
	tests := []struct {
		name  string
		setup func(runID uuid.UUID)
		live  bool
		stale bool
	}{
		{"beat just now", func(id uuid.UUID) { s.heartbeatAgo(id, time.Second) }, false, false},
		{"beat just now, started 3 days ago", func(id uuid.UUID) {
			s.startedAgo(id, 72*time.Hour)
			s.heartbeatAgo(id, time.Second)
		}, false, false},
		{"beat 4m ago", func(id uuid.UUID) { s.heartbeatAgo(id, 4*time.Minute) }, false, false},
		{"beat 6m ago", func(id uuid.UUID) { s.heartbeatAgo(id, 6*time.Minute) }, false, true},
		{"beat 6m ago, executed by the caller", func(id uuid.UUID) { s.heartbeatAgo(id, 6*time.Minute) }, true, false},
		{"older server's run, started 23h ago", func(id uuid.UUID) { s.startedAgo(id, 23*time.Hour) }, false, false},
		{"older server's run, started 25h ago, step an hour ago", func(id uuid.UUID) {
			s.startedAgo(id, 25*time.Hour)
			s.stepAgo(id, time.Hour)
		}, false, false},
		{"older server's run, started 25h ago, never stepped", func(id uuid.UUID) { s.startedAgo(id, 25*time.Hour) }, false, true},
		{"board run still running, started 25h ago", func(id uuid.UUID) {
			s.startedAgo(id, 25*time.Hour)
			s.boardRunHeartbeatAgo(id, 25*time.Hour)
		}, false, false},
		{"finished run", func(id uuid.UUID) {
			s.heartbeatAgo(id, time.Hour)
			s.Require().NoError(s.store.CompleteRun(s.ctx, id, domain.SessionRunStatusCompleted))
		}, false, false},
	}
	for _, tt := range tests {
		s.Run(tt.name, func() {
			s.SetupTest()
			run := s.newRun()
			tt.setup(run.ID)
			before, _ := s.runStatus(run.ID)
			var live []uuid.UUID
			if tt.live {
				live = []uuid.UUID{run.ID}
			}
			listed, err := s.store.ListRunsBySession(s.ctx, *run.SessionID, 10)
			s.Require().NoError(err)
			s.Require().Len(listed, 1)
			s.Equal(tt.stale || tt.live, listed[0].Stale)
			active, err := s.store.ListActiveRuns(s.ctx)
			s.Require().NoError(err)
			if listed[0].Stale {
				s.Empty(active, "a dead run is not reported active")
			}

			other, err := s.store.FailStaleRuns(s.ctx, uuid.New(), live)
			s.Require().NoError(err)
			s.Zero(other, "another session's read settles nothing here")
			n, err := s.store.FailStaleRuns(s.ctx, *run.SessionID, live)
			s.Require().NoError(err)

			after, completedAt := s.runStatus(run.ID)
			if tt.stale {
				s.Equal(1, n)
				s.Equal(domain.SessionRunStatusFailed, after)
				s.NotNil(completedAt)
			} else {
				s.Zero(n)
				s.Equal(before, after)
			}
		})
	}
}

func (s *ActivityStoreSuite) TestALateHeartbeatDoesNotReviveAFinishedRunAndAFrozenTurnStillSettlesItself() {
	run := s.newRun()
	s.heartbeatAgo(run.ID, time.Hour)
	n, err := s.store.FailStaleRuns(s.ctx, *run.SessionID, nil)
	s.Require().NoError(err)
	s.Equal(1, n)

	s.Require().NoError(s.store.HeartbeatRun(s.ctx, run.ID))
	status, _ := s.runStatus(run.ID)
	s.Equal(domain.SessionRunStatusFailed, status)

	s.Require().NoError(s.store.CompleteRun(s.ctx, run.ID, domain.SessionRunStatusCompleted))
	status, _ = s.runStatus(run.ID)
	s.Equal(domain.SessionRunStatusCompleted, status)
}
