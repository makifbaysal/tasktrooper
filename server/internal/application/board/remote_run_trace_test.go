package board

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/runtrace"
	"github.com/makifbaysal/tasktrooper/server/internal/application/runtrace/runtracetest"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

type headCheckouts struct {
	fakeRemoteCheckouts
	untracked []port.CheckoutFileStatus
}

func (h *headCheckouts) Status(_ context.Context, _, _ string) (port.CheckoutStatus, error) {
	return port.CheckoutStatus{Branch: "tt-7", Head: "def456", Files: h.untracked}, nil
}

func TestRemoteRunTraceIsComparedThroughTheMembersComputer(t *testing.T) {
	store := runtracetest.NewMemStore()
	checkouts := &headCheckouts{
		fakeRemoteCheckouts: fakeRemoteCheckouts{diff: port.CheckoutDiff{Files: []string{"a.go", "b.go"}}},
		untracked:           []port.CheckoutFileStatus{{Path: "new.txt", Worktree: "?"}},
	}
	r := &Runner{traces: store}
	co := &remoteCheckout{checkouts: checkouts, member: "m-1", workspace: "repos/acme/task-7", head: "abc123"}
	job := RunJob{Run: domain.TaskAgentRun{ID: uuid.New(), AgentID: uuid.New()}, Task: domain.BoardTask{ID: uuid.New()}}

	rec := r.startRemoteRunTrace(context.Background(), job, co, "/Users/m/work/acme/task-7", "repos/acme/task-7", "tt-7", domain.TaskColumn("todo"))
	require.NotNil(t, rec)
	h, err := store.Header(context.Background(), job.Run.ID)
	require.NoError(t, err)
	require.Equal(t, "abc123", h.BaseSHA)
	require.True(t, h.Remote)
	require.Equal(t, "repos/acme/task-7", h.WorkspacePath)

	rec.Begin(runtrace.CallStart{Tool: "edit_file", Arguments: `{"path":"/Users/m/work/acme/task-7/a.go"}`}).End(runtrace.CallResult{})
	r.finishRunTraceAt(context.Background(), rec, co)

	v := store.Finished
	require.NotNil(t, v)
	require.True(t, v.Available)
	require.Equal(t, "abc123", v.BaseSHA)
	require.Equal(t, []string{"b.go", "new.txt"}, v.Unrecorded, "a.go was edited by a recorded call; the others were not")
	require.Zero(t, v.TrackedFiles)
	require.Equal(t, "def456", store.Head)
}

func TestRemoteRunWithoutAPostRunComputerStillClosesTheTrace(t *testing.T) {
	store := runtracetest.NewMemStore()
	r := &Runner{traces: store}
	job := RunJob{Run: domain.TaskAgentRun{ID: uuid.New()}, Task: domain.BoardTask{ID: uuid.New()}}
	rec := r.startRemoteRunTrace(context.Background(), job, nil, "", "rel", "tt-7", "")
	r.finishRunTraceAt(context.Background(), rec, nil)
	require.Equal(t, "no_checkout", store.Finished.Reason)
}
