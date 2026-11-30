package board

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

func surfaceFrame(name string, isError bool) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"kind": "tool_call", "source": "local", "name": name, "is_error": isError})
	return raw
}

// A remote run whose runner served browser_* and mobile_* on its local
// surface reports each call as a frame; counted into the run's tool usage,
// those calls pass the same gates a run on this machine passes, and the card
// is no longer routed to human_uat for want of evidence.
func TestSurfaceCallsPassTheQAEvidenceGate(t *testing.T) {
	qaTask := domain.BoardTask{ID: uuid.New(), Column: domain.TaskColumnInQA}
	r := &Runner{projects: uiKindRepos{kind: domain.RepoKindFrontend}}
	job := RunJob{Task: qaTask}

	none := registry.NewToolUsage()
	assert.True(t, isUngroundedQA(taskWF, qaTask, domain.AgentResponse{}, none), "a runner without the surface produces no frames")
	assert.True(t, r.qaSkippedTheUI(context.Background(), job, taskWF, none))

	used := registry.NewToolUsage()
	used.RecordSurfaceCall(surfaceFrame("browser_navigate", false))
	used.RecordSurfaceCall(surfaceFrame("browser_screenshot", false))
	assert.False(t, isUngroundedQA(taskWF, qaTask, domain.AgentResponse{}, used))
	assert.False(t, r.qaSkippedTheUI(context.Background(), job, taskWF, used))

	mobile := registry.NewToolUsage()
	mobile.RecordSurfaceCall(surfaceFrame("mobile_tap", false))
	mobile.RecordSurfaceCall(surfaceFrame("mobile_screenshot", false))
	assert.False(t, isUngroundedQA(taskWF, qaTask, domain.AgentResponse{}, mobile))
	assert.False(t, r.qaSkippedTheUI(context.Background(), job, taskWF, mobile))
}

func TestFailedSurfaceCallsAreNotEvidence(t *testing.T) {
	qaTask := domain.BoardTask{ID: uuid.New(), Column: domain.TaskColumnInQA}
	r := &Runner{projects: uiKindRepos{kind: domain.RepoKindFrontend}}
	failed := registry.NewToolUsage()
	failed.RecordSurfaceCall(surfaceFrame("browser_screenshot", true))
	assert.True(t, isUngroundedQA(taskWF, qaTask, domain.AgentResponse{}, failed))
	assert.True(t, r.qaSkippedTheUI(context.Background(), RunJob{Task: qaTask}, taskWF, failed))
}
