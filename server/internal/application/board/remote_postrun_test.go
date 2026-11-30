package board

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/application/workflow/workflowtest"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

type fakeRemoteCheckouts struct {
	mu        sync.Mutex
	statusErr error
	verdicts  []port.RemoteVerifyResult
	verifyErr error
	pushErr   error
	diff      port.CheckoutDiff

	statuses []string
	verifies []port.RemoteVerify
	pushes   []port.RemoteCommitPush
	members  []string
}

func (f *fakeRemoteCheckouts) Available() bool { return true }

func (f *fakeRemoteCheckouts) Status(_ context.Context, member, workspace string) (port.CheckoutStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statuses = append(f.statuses, workspace)
	f.members = append(f.members, member)
	if f.statusErr != nil {
		return port.CheckoutStatus{}, f.statusErr
	}
	return port.CheckoutStatus{Branch: "main", Clean: false}, nil
}

func (f *fakeRemoteCheckouts) Verify(_ context.Context, member string, req port.RemoteVerify, _ func(json.RawMessage)) (port.RemoteVerifyResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verifies = append(f.verifies, req)
	f.members = append(f.members, member)
	if f.verifyErr != nil {
		return port.RemoteVerifyResult{}, f.verifyErr
	}
	if len(f.verdicts) == 0 {
		return port.RemoteVerifyResult{Passed: true}, nil
	}
	next := f.verdicts[0]
	f.verdicts = f.verdicts[1:]
	return next, nil
}

func (f *fakeRemoteCheckouts) Diff(_ context.Context, _, _ string, query port.CheckoutDiffQuery) (port.CheckoutDiff, error) {
	if query.NameOnly {
		return port.CheckoutDiff{Files: f.diff.Files}, nil
	}
	return f.diff, nil
}

func (f *fakeRemoteCheckouts) CommitPush(_ context.Context, member string, req port.RemoteCommitPush) (port.CheckoutPushResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pushes = append(f.pushes, req)
	f.members = append(f.members, member)
	if f.pushErr != nil {
		return port.CheckoutPushResult{}, f.pushErr
	}
	return port.CheckoutPushResult{Branch: req.Branch, Committed: true, Subject: "feat: export archived rows"}, nil
}

// terminalExecutor is a fakeExecutor whose session ran a command, which is
// what lets a hand-off with a diff through the "ran nothing" gate.
type terminalExecutor struct{ *fakeExecutor }

func (e terminalExecutor) Execute(ctx context.Context, req domain.TaskExecution) (domain.AgentResponse, error) {
	if usage := registry.ToolUsageFromContext(ctx); usage != nil {
		usage.Record("run_terminal")
	}
	return e.fakeExecutor.Execute(ctx, req)
}

type remoteRunFixture struct {
	runner    *Runner
	job       RunJob
	executor  *fakeExecutor
	checkouts *fakeRemoteCheckouts
	local     *fakeLocalSession
	updater   *fakeTaskUpdater
}

func newRemoteRunFixture(t *testing.T, checkouts *fakeRemoteCheckouts) remoteRunFixture {
	t.Helper()
	agentRec := claudeCodeAgent()
	ex := &fakeExecutor{
		supports: domain.LLMProviderClaudeCode,
		resp:     domain.AgentResponse{Message: domain.Message{Content: "implemented the export"}},
	}
	router, _ := hostRouter(terminalExecutor{ex})
	repos := remoteRepoResolver{oneRepoResolver{root: t.TempDir()}}
	r := NewRunner(RunnerDeps{
		AgentLoop:           router,
		Runs:                &recordingRunStore{},
		Catalog:             &agentCatalog{agent: agentRec},
		Repositories:        repos,
		VerificationEnabled: true,
		VerifyFixAttempts:   2,
	})
	r.SetWorkflows(workflowtest.Default().Reader())
	r.SetTaskExecutor(terminalExecutor{ex})
	updater := &fakeTaskUpdater{}
	r.SetTaskUpdater(updater)
	r.SetRemoteWorkspaces(&stubRemoteWorkspaces{prepared: port.PreparedWorkspace{Rel: "demo/task-1", Branch: "main"}})
	r.SetMemberResolution(stubAssignees{assignee: "uid-1"})
	r.SetRemoteCheckouts(checkouts)
	local := &fakeLocalSession{}
	r.SetLocalSession(local)

	taskID := uuid.New()
	job := RunJob{
		RepositoryID: uuid.New(),
		Run:          domain.TaskAgentRun{ID: uuid.New(), TaskID: taskID, AgentID: agentRec.ID},
		Task:         domain.BoardTask{ID: taskID, Key: "tt-42", Title: "Export archived rows", Column: domain.TaskColumnInProgress},
	}
	updater.task = job.Task
	return remoteRunFixture{runner: r, job: job, executor: ex, checkouts: checkouts, local: local, updater: updater}
}

func TestRemoteRunVerifiesFixesCommitsPushesAndRecordsThePR(t *testing.T) {
	checkouts := &fakeRemoteCheckouts{
		verdicts: []port.RemoteVerifyResult{
			{Passed: false, Report: "$ go test ./...\n--- FAIL: TestExport"},
			{Passed: true},
		},
		diff: port.CheckoutDiff{Files: []string{"export.go"}, Stat: " export.go | 3 +++", Patch: "+archived"},
	}
	f := newRemoteRunFixture(t, checkouts)

	require.NoError(t, f.runner.execute(context.Background(), context.Background(), func() {}, f.job))

	reqs := f.executor.requests()
	require.Len(t, reqs, 2, "the run, then one fix round for the red build")
	for i, req := range reqs {
		assert.Equal(t, "uid-1", req.MemberUID, "call %d", i)
		assert.Equal(t, "demo/task-1", req.WorkDir, "call %d", i)
		assert.Equal(t, "feature/tt-42", req.PlatformBranch, "call %d is told the board pushes after it", i)
	}
	assert.Contains(t, messageContents(reqs[1].History), "--- FAIL: TestExport", "the fix round is handed the failing report")

	require.Len(t, checkouts.verifies, 2, "red, then green after the fix")
	assert.Equal(t, "demo/task-1", checkouts.verifies[0].Workspace)

	require.Len(t, checkouts.pushes, 1)
	push := checkouts.pushes[0]
	assert.Equal(t, "demo/task-1", push.Workspace)
	assert.Equal(t, "feature/tt-42", push.Branch, "the board pushes the task branch, cut on the computer from main")
	assert.Equal(t, "https://github.com/acme/demo.git", push.RepoURL)
	assert.NotEmpty(t, push.Message)
	for _, member := range checkouts.members {
		assert.Equal(t, "uid-1", member, "every post-run call goes to the assignee's computer")
	}

	assert.Equal(t, []string{"feat: export archived rows"}, f.local.prs, "the pull request is titled by the pushed commit")

	moved := false
	for _, call := range f.updater.calls {
		if call.Column != nil && *call.Column == domain.TaskColumnCodeReview {
			moved = true
		}
	}
	assert.True(t, moved, "a verified, pushed change is handed to code review")
}

func TestRemoteRunThatStaysRedIsSentBackWithoutAPush(t *testing.T) {
	checkouts := &fakeRemoteCheckouts{
		verdicts: []port.RemoteVerifyResult{
			{Passed: false, Report: "red"}, {Passed: false, Report: "red"}, {Passed: false, Report: "red"},
		},
		diff: port.CheckoutDiff{Files: []string{"export.go"}, Patch: "+x"},
	}
	f := newRemoteRunFixture(t, checkouts)

	require.NoError(t, f.runner.execute(context.Background(), context.Background(), func() {}, f.job))

	require.Len(t, checkouts.verifies, 3, "the first pass and one per fix round")
	require.Len(t, checkouts.pushes, 1, "the work is still committed and pushed, as a local run's is")
	for _, call := range f.updater.calls {
		if call.Column != nil {
			assert.NotEqual(t, domain.TaskColumnCodeReview, *call.Column, "a red build is not handed to review")
		}
	}
}

func TestRemoteVerifyThatCannotRunIsAnUnverifiedPass(t *testing.T) {
	checkouts := &fakeRemoteCheckouts{
		verifyErr: &domain.RunnerBlock{MemberUID: "uid-1", Detail: "the tunnel dropped"},
		diff:      port.CheckoutDiff{Files: []string{"export.go"}, Patch: "+x"},
	}
	f := newRemoteRunFixture(t, checkouts)

	require.NoError(t, f.runner.execute(context.Background(), context.Background(), func() {}, f.job))

	require.Len(t, f.executor.requests(), 1, "no fix round can repair an absent computer")
	require.Len(t, checkouts.pushes, 1)
}

func TestRemoteWorkflowScopeRefusalParksForAToken(t *testing.T) {
	checkouts := &fakeRemoteCheckouts{
		pushErr: errors.Join(domain.ErrGitHubWorkflowScope, errors.New("refusing to allow an OAuth App")),
		diff:    port.CheckoutDiff{Files: []string{".github/workflows/ci.yml"}, Patch: "+x"},
	}
	f := newRemoteRunFixture(t, checkouts)
	blocker := &blockRecorder{}
	f.runner.SetTaskBlocker(blocker)
	f.runner.SetParkJournal(NewParkJournal(nil, nil))

	require.NoError(t, f.runner.execute(context.Background(), context.Background(), func() {}, f.job))

	resource, _ := blocker.parked()
	assert.Equal(t, domain.ResourceHumanDecision, resource)
	assert.Empty(t, f.local.prs, "nothing was pushed, so there is no pull request to open")
}

func TestOldRunnerKeepsTodaysRemoteRun(t *testing.T) {
	checkouts := &fakeRemoteCheckouts{
		statusErr: errors.New("runner: git.status failed (unsupported_method): no such method"),
	}
	f := newRemoteRunFixture(t, checkouts)

	require.NoError(t, f.runner.execute(context.Background(), context.Background(), func() {}, f.job))

	require.Len(t, checkouts.statuses, 1, "the probe")
	assert.Empty(t, checkouts.verifies, "an old runner gets no post-run calls")
	assert.Empty(t, checkouts.pushes)
	assert.Empty(t, f.local.prs)
	for _, req := range f.executor.requests() {
		assert.Empty(t, req.PlatformBranch, "the session keeps committing and pushing itself")
	}
	for _, call := range f.updater.calls {
		if call.Column != nil {
			assert.NotEqual(t, domain.TaskColumnCodeReview, *call.Column, "the board does not hand off a checkout it cannot read")
		}
	}
}

func TestLocalRunNeverTouchesRemoteCheckouts(t *testing.T) {
	checkouts := &fakeRemoteCheckouts{}
	runs := &recordingRunStore{}
	ex := &fakeExecutor{
		supports: domain.LLMProviderClaudeCode,
		resp:     domain.AgentResponse{Message: domain.Message{Content: "done"}},
	}
	r, job := executorRunner(t, claudeCodeAgent(), runs, ex)
	r.SetRemoteCheckouts(checkouts)
	r.SetRemoteWorkspaces(&stubRemoteWorkspaces{prepared: port.PreparedWorkspace{Rel: "demo/task-1", Branch: "main"}})
	r.SetMemberResolution(stubAssignees{assignee: "uid-1"})

	require.NoError(t, r.execute(context.Background(), context.Background(), func() {}, job))

	assert.Empty(t, checkouts.statuses, "only a local session makes a run a member's computer's")
	assert.Empty(t, ex.request().ResumeKey)
	assert.Empty(t, ex.request().PlatformBranch)
	assert.Empty(t, ex.request().MemberUID)
}

func TestRemoteReviewRunGetsTheBranchPullRequest(t *testing.T) {
	f := newRemoteRunFixture(t, &fakeRemoteCheckouts{})
	f.job.Task.Column = domain.TaskColumnCodeReview
	f.updater.task = f.job.Task

	require.NoError(t, f.runner.execute(context.Background(), context.Background(), func() {}, f.job))

	require.Equal(t, []string{"Export archived rows"}, f.local.prs)
	assert.Contains(t, messageContents(f.executor.requests()[0].History), "https://github.com/acme/demo/pull/12")
	assert.Empty(t, f.executor.requests()[0].PlatformBranch, "a review column commits nothing")
}
