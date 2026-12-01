package boardruns

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/activity"
	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

const (
	providerKey = "sk-provider-key-0123456789"
	runToken    = "run-token-0123456789"
	cloneToken  = "ghs_clone-token-0123456789"
)

func activityRunOf(t *testing.T) (*activityLog, *session, uuid.UUID, context.Context) {
	t.Helper()
	id := uuid.New()
	log := newActivityLog(t.TempDir(), []string{providerKey})
	ses := &session{
		run:   &localRun{held: heldRun{Offer: localrun.Offer{RunID: id.String(), Token: runToken}}, token: runToken},
		claim: localrun.Claim{GitHubToken: cloneToken},
	}
	return log, ses, id, withSession(context.Background(), ses)
}

func activityLines(t *testing.T, log *activityLog, id uuid.UUID) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(log.path(id))
	require.NoError(t, err)
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(nil, maxActivityBytes)
	for sc.Scan() {
		var line map[string]any
		require.NoError(t, json.Unmarshal(sc.Bytes(), &line))
		out = append(out, line)
	}
	return out
}

func TestARunsStepsAreKeptBesideItsHeldFileWithoutItsSecrets(t *testing.T) {
	log, ses, id, ctx := activityRunOf(t)
	log.begin(id.String(), ses.secrets)
	info, err := os.Stat(filepath.Join(log.dir, id.String()+".activity.jsonl"))
	require.NoError(t, err, "the file is there before the first step")
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	ctx, rec, err := activity.StartRun(ctx, log, nil, "anything", "model")
	require.NoError(t, err)
	require.Equal(t, id, rec.RunID(), "the run is known by the id the board gave it")
	activity.FromContext(ctx).Step("assistant_message", map[string]any{"content": "hello"})
	rec.Step("tool_call_result", map[string]any{
		"content": "key " + providerKey + " token " + runToken + " clone https://x:" + cloneToken + "@github.com/a/b",
	})
	rec.Complete(domain.SessionRunStatusCompleted)

	lines := activityLines(t, log, id)
	require.Len(t, lines, 3)
	for i, line := range lines {
		require.EqualValues(t, i+1, line["seq"])
	}
	require.Equal(t, "assistant_message", lines[0]["step_type"])
	require.Equal(t, id.String(), lines[0]["run_id"])
	require.NotEmpty(t, lines[0]["id"])
	require.NotEmpty(t, lines[0]["created_at"])
	require.Equal(t, map[string]any{"content": "hello"}, lines[0]["payload"])
	require.Equal(t, "key [redacted] token [redacted] clone https://x:[redacted]@github.com/a/b",
		lines[1]["payload"].(map[string]any)["content"])
	require.Equal(t, domain.SessionRunStatusCompleted, lines[2]["ended"])
	require.NotContains(t, lines[2], "step_type")

	steps, err := log.ListStepsByRun(ctx, id)
	require.NoError(t, err)
	require.Len(t, steps, 2, "the end is not a step")

	log.forget(id.String())
	require.NoFileExists(t, log.path(id))
	rec.Step("assistant_message", map[string]any{"content": "late"})
	require.NoFileExists(t, log.path(id), "a step after the run is gone is dropped")
}

func TestARunThatHasNoFileStillRuns(t *testing.T) {
	log := newActivityLog(filepath.Join(t.TempDir(), "missing"), nil)
	id := uuid.New()
	ses := &session{run: &localRun{held: heldRun{Offer: localrun.Offer{RunID: id.String()}}}}
	_, rec, err := activity.StartRun(withSession(context.Background(), ses), log, nil, "", "")
	require.NoError(t, err)
	rec.Step("assistant_message", map[string]any{"content": "hello"})
	rec.Complete(domain.SessionRunStatusFailed)

	_, rec, err = activity.StartRun(context.Background(), log, nil, "", "")
	require.NoError(t, err, "a run nobody holds is not a failure either")
	rec.Step("assistant_message", map[string]any{"content": "hello"})
}

func TestARunsActivityIsBounded(t *testing.T) {
	log, ses, id, ctx := activityRunOf(t)
	log.begin(id.String(), ses.secrets)
	_, rec, err := activity.StartRun(ctx, log, nil, "", "")
	require.NoError(t, err)

	rec.Step("tool_call_result", map[string]any{"content": strings.Repeat("ş", maxActivityText), "n": 7})
	first := activityLines(t, log, id)[0]["payload"].(map[string]any)
	require.Len(t, first["content"], maxActivityText)
	require.EqualValues(t, 7, first["n"])

	for i := 0; i < maxActivityBytes/maxActivityText+8; i++ {
		rec.Step("tool_call_result", map[string]any{"content": strings.Repeat("x", maxActivityText)})
	}
	rec.Complete(domain.SessionRunStatusCompleted)
	info, err := os.Stat(log.path(id))
	require.NoError(t, err)
	require.Less(t, info.Size(), int64(maxActivityBytes+maxActivityStep))
	lines := activityLines(t, log, id)
	require.Equal(t, activityCutStep, lines[len(lines)-2]["step_type"], "one step says the rest was dropped")
	require.NotEqual(t, activityCutStep, lines[len(lines)-3]["step_type"])
	require.Equal(t, domain.SessionRunStatusCompleted, lines[len(lines)-1]["ended"])
}

func TestARunGoesOnAfterWhatAnEarlierStartWrote(t *testing.T) {
	log, ses, id, ctx := activityRunOf(t)
	log.begin(id.String(), ses.secrets)
	_, rec, err := activity.StartRun(ctx, log, nil, "", "")
	require.NoError(t, err)
	rec.Step("assistant_message", map[string]any{"content": "one"})
	rec.Complete(domain.SessionRunStatusCancelled)
	f, err := os.OpenFile(log.path(id), os.O_WRONLY|os.O_APPEND, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString(`{"seq":3,"step_type":"cut in the mid`)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	again := newActivityLog(log.dir, nil)
	again.begin(id.String(), ses.secrets)
	_, rec, err = activity.StartRun(ctx, again, nil, "", "")
	require.NoError(t, err)
	rec.Step("assistant_message", map[string]any{"content": "two"})

	lines := activityLines(t, again, id)
	require.Len(t, lines, 3)
	require.Equal(t, domain.SessionRunStatusCancelled, lines[1]["ended"])
	require.EqualValues(t, 3, lines[2]["seq"])
	require.Equal(t, "assistant_message", lines[2]["step_type"])
}

func TestActivityOfRunsNoLongerHeldIsSweptAtStart(t *testing.T) {
	s, err := New(Config{DataDir: t.TempDir()})
	require.NoError(t, err)
	held, gone := uuid.New(), uuid.New()
	s.activity.begin(held.String(), nil)
	s.activity.begin(gone.String(), nil)
	s.activity.sweep([]heldRun{{Offer: localrun.Offer{RunID: held.String()}}})
	require.FileExists(t, s.activity.path(held))
	require.NoFileExists(t, s.activity.path(gone))
	require.Equal(t, s.held.dir, s.activity.dir)
}
