package boardruns

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/executorapi"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

const (
	activitySuffix = ".activity.jsonl"
	// maxActivityBytes is where a run's file stops growing: one last step says
	// so and the rest is dropped.
	maxActivityBytes = 4 << 20
	maxActivityText  = 16 << 10
	maxActivityStep  = 256 << 10
	activityCutStep  = "activity_truncated"
)

// activityStep is one line of a run's file: a session step as the UI reads
// one, and its place in the file.
type activityStep struct {
	Seq       int64           `json:"seq"`
	ID        uuid.UUID       `json:"id"`
	RunID     uuid.UUID       `json:"run_id"`
	StepType  string          `json:"step_type"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
}

// activityEnd is the line a session's end leaves. A run that goes on after a
// restart writes steps after it.
type activityEnd struct {
	Seq   int64     `json:"seq"`
	Ended string    `json:"ended"`
	At    time.Time `json:"at"`
}

// activityLog is the steps of the runs carried out here, one file per run
// beside its held file, for this computer's own app to show. Nothing in it is
// sent anywhere, and a step that cannot be written is dropped: the run never
// waits for it or fails with it.
type activityLog struct {
	dir    string
	redact func([]byte) []byte

	mu   sync.Mutex
	runs map[uuid.UUID]*activityRun
}

type activityRun struct {
	seq     int64
	size    int64
	full    bool
	status  string
	secrets func() []string
}

func newActivityLog(dir string, secrets []string) *activityLog {
	return &activityLog{dir: dir, redact: executorapi.NewRedactor(secrets...), runs: map[uuid.UUID]*activityRun{}}
}

// path is the run's file, or "" (which opens nothing) for a name that would
// leave the directory.
func (a *activityLog) path(id uuid.UUID) string {
	name := id.String() + activitySuffix
	if strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
		return ""
	}
	return filepath.Join(a.dir, name)
}

// begin makes the run's file, so the app knows the run is this computer's
// before its first step, and goes on after what an earlier start wrote.
func (a *activityLog) begin(runID string, secrets func() []string) {
	id, err := uuid.Parse(runID)
	if err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	run := &activityRun{status: domain.SessionRunStatusRunning, secrets: secrets}
	path := a.path(id)
	if raw, err := os.ReadFile(path); err == nil {
		whole := raw[:bytes.LastIndexByte(raw, '\n')+1]
		if len(whole) != len(raw) {
			// A line the last process was stopped in the middle of.
			if err := os.Truncate(path, int64(len(whole))); err != nil {
				log.Debug().Err(err).Str("run_id", runID).Msg("a run's activity could not be picked up")
				return
			}
		}
		run.size, run.seq = int64(len(whole)), lastSeq(whole)
		run.full = run.size >= maxActivityBytes
	} else if err := os.WriteFile(path, nil, 0o600); err != nil {
		log.Debug().Err(err).Str("run_id", runID).Msg("a run's activity is not kept")
		return
	}
	a.runs[id] = run
}

func lastSeq(whole []byte) int64 {
	lines := bytes.Split(bytes.TrimRight(whole, "\n"), []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		var line struct {
			Seq int64 `json:"seq"`
		}
		if json.Unmarshal(lines[i], &line) == nil && line.Seq > 0 {
			return line.Seq
		}
	}
	return 0
}

// forget removes the run's file, with its held one.
func (a *activityLog) forget(runID string) {
	id, err := uuid.Parse(runID)
	if err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.runs, id)
	if err := os.Remove(a.path(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Debug().Err(err).Str("run_id", runID).Msg("a finished board run's activity could not be removed")
	}
}

// sweep removes the files of runs this computer no longer holds.
func (a *activityLog) sweep(held []heldRun) {
	keep := make(map[string]bool, len(held))
	for _, run := range held {
		if id, err := uuid.Parse(run.Offer.RunID); err == nil {
			keep[id.String()+activitySuffix] = true
		}
	}
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if name := entry.Name(); strings.HasSuffix(name, activitySuffix) && !keep[name] {
			_ = os.Remove(filepath.Join(a.dir, name))
		}
	}
}

// write appends one line. Under mu.
func (a *activityLog) write(id uuid.UUID, run *activityRun, line any, secrets []string) {
	raw, err := json.Marshal(line)
	if err != nil {
		return
	}
	raw = append(executorapi.NewRedactor(secrets...)(a.redact(raw)), '\n')
	f, err := os.OpenFile(a.path(id), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		log.Debug().Err(err).Str("run_id", id.String()).Msg("a step of a run's activity was dropped")
		return
	}
	n, err := f.Write(raw)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	run.size += int64(n)
	if err != nil {
		log.Debug().Err(err).Str("run_id", id.String()).Msg("a step of a run's activity was dropped")
	}
}

func (a *activityLog) step(id uuid.UUID, stepType string, payload []byte) {
	a.mu.Lock()
	run := a.runs[id]
	a.mu.Unlock()
	if run == nil {
		return
	}
	var secrets []string
	if run.secrets != nil {
		secrets = run.secrets()
	}
	payload = cutPayload(payload)

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.runs[id] != run || run.full {
		return
	}
	if run.size+int64(len(payload)) > maxActivityBytes {
		run.full = true
		stepType, payload = activityCutStep, []byte(`{}`)
	}
	run.seq++
	a.write(id, run, activityStep{
		Seq: run.seq, ID: uuid.New(), RunID: id, StepType: stepType, Payload: payload, CreatedAt: time.Now().UTC(),
	}, secrets)
}

func (a *activityLog) end(id uuid.UUID, status string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	run := a.runs[id]
	if run == nil || run.status != domain.SessionRunStatusRunning {
		return false
	}
	run.status = status
	run.seq++
	a.write(id, run, activityEnd{Seq: run.seq, Ended: status, At: time.Now().UTC()}, nil)
	return true
}

func (a *activityLog) steps(id uuid.UUID, since time.Time) []domain.SessionStep {
	raw, err := os.ReadFile(a.path(id))
	if err != nil {
		return nil
	}
	var out []domain.SessionStep
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		var s activityStep
		if json.Unmarshal(line, &s) != nil || s.StepType == "" || s.CreatedAt.Before(since) {
			continue
		}
		out = append(out, domain.SessionStep{ID: s.ID, RunID: s.RunID, StepType: s.StepType, Payload: s.Payload, CreatedAt: s.CreatedAt})
	}
	return out
}

// cutPayload bounds what one step may take of the file: long text is cut as a
// preview is, and a step that is still too large keeps only its type.
func cutPayload(raw []byte) []byte {
	if len(raw) <= maxActivityText {
		return raw
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return []byte(`{}`)
	}
	out, err := json.Marshal(cutText(v))
	if err != nil || len(out) > maxActivityStep {
		return []byte(`{"truncated":true}`)
	}
	return out
}

func cutText(v any) any {
	switch t := v.(type) {
	case string:
		return domain.TruncateHead(t, maxActivityText)
	case []any:
		for i := range t {
			t[i] = cutText(t[i])
		}
	case map[string]any:
		for k, x := range t {
			t[k] = cutText(x)
		}
	}
	return v
}

// port.ActivityStore, for the board's Runner. A run is known by the id the
// board gave it, which is also its held file's.

func (a *activityLog) CreateRun(ctx context.Context, sessionID *uuid.UUID, requestID, model string) (domain.SessionRun, error) {
	run := domain.SessionRun{
		ID: uuid.New(), SessionID: sessionID, RequestID: requestID, Model: model,
		Status: domain.SessionRunStatusRunning, StartedAt: time.Now().UTC(),
	}
	ses := sessionFrom(ctx)
	if ses == nil {
		return run, nil
	}
	id, err := uuid.Parse(ses.run.held.Offer.RunID)
	if err != nil {
		return run, nil
	}
	run.ID = id
	a.mu.Lock()
	known := a.runs[id]
	if known != nil {
		known.status = domain.SessionRunStatusRunning
	}
	a.mu.Unlock()
	if known == nil {
		a.begin(id.String(), ses.secrets)
	}
	return run, nil
}

func (a *activityLog) CompleteRun(_ context.Context, runID uuid.UUID, status string) error {
	a.end(runID, status)
	return nil
}

func (a *activityLog) CancelRun(_ context.Context, runID uuid.UUID) (bool, error) {
	return a.end(runID, domain.SessionRunStatusCancelled), nil
}

func (a *activityLog) RunStatus(_ context.Context, runID uuid.UUID) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if run := a.runs[runID]; run != nil {
		return run.status, nil
	}
	return "", nil
}

func (a *activityLog) AppendStep(_ context.Context, runID uuid.UUID, stepType string, payload []byte) error {
	a.step(runID, stepType, payload)
	return nil
}

func (a *activityLog) ListRunsBySession(context.Context, uuid.UUID, int) ([]domain.SessionRun, error) {
	return nil, nil
}

func (a *activityLog) ListStepsByRun(_ context.Context, runID uuid.UUID) ([]domain.SessionStep, error) {
	return a.steps(runID, time.Time{}), nil
}

func (a *activityLog) ListStepsByRunSince(_ context.Context, runID uuid.UUID, since time.Time) ([]domain.SessionStep, error) {
	return a.steps(runID, since), nil
}

func (a *activityLog) ListActiveRuns(context.Context) ([]domain.SessionRun, error) { return nil, nil }
