package board

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/workflow/workflowtest"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

type stubRemoteWorkspaces struct {
	prepared port.PreparedWorkspace
}

func (s *stubRemoteWorkspaces) Prepare(context.Context, string, string, string, string) (port.PreparedWorkspace, error) {
	return s.prepared, nil
}

func (s *stubRemoteWorkspaces) Ensure(context.Context, string, string) (string, error) {
	return "", nil
}

func (s *stubRemoteWorkspaces) Available() bool { return true }

type stubAssignees struct{ assignee string }

func (s stubAssignees) TaskAssignee(context.Context, uuid.UUID) (*string, error) {
	return &s.assignee, nil
}

func (s stubAssignees) AgentOwner(context.Context, uuid.UUID) (*string, error) { return nil, nil }

type remoteRepoResolver struct{ oneRepoResolver }

func (r remoteRepoResolver) ResolveRepository(context.Context, uuid.UUID) (domain.Repository, error) {
	return domain.Repository{Name: "demo", RootPath: r.root, RemoteURL: "https://github.com/acme/demo.git"}, nil
}

func TestRemoteRunCriteriaSweepRunsOnTheSameMembersComputer(t *testing.T) {
	agentRec := claudeCodeAgent()
	ex := &fakeExecutor{
		supports: domain.LLMProviderClaudeCode,
		resp:     domain.AgentResponse{Message: domain.Message{Content: "done, I think"}},
	}
	router, _ := hostRouter(ex)
	r := NewRunner(RunnerDeps{
		AgentLoop:    router,
		Runs:         &recordingRunStore{},
		Catalog:      &agentCatalog{agent: agentRec},
		Repositories: remoteRepoResolver{oneRepoResolver{root: t.TempDir()}},
	})
	r.SetWorkflows(workflowtest.Default().Reader())
	r.SetTaskExecutor(ex)
	r.SetTaskUpdater(&criteriaUpdater{criteria: []domain.AcceptanceCriterion{
		{ID: uuid.New(), Text: "the export includes archived rows"},
	}})
	r.SetRemoteWorkspaces(&stubRemoteWorkspaces{prepared: port.PreparedWorkspace{
		Rel: "demo/task-1", Branch: "feature/tt-42",
	}})
	r.SetMemberResolution(stubAssignees{assignee: "uid-1"})
	r.SetLocalSession(&fakeLocalSession{})

	taskID := uuid.New()
	job := RunJob{
		Run:  domain.TaskAgentRun{ID: uuid.New(), TaskID: taskID, AgentID: agentRec.ID},
		Task: domain.BoardTask{ID: taskID, RepositoryID: uuid.New(), Key: "tt-42", Title: "Remote sweep", Column: domain.TaskColumnInProgress},
	}

	require.NoError(t, r.execute(context.Background(), context.Background(), func() {}, job))

	reqs := ex.requests()
	require.Len(t, reqs, 1+criteriaSweepRounds, "the run, then every sweep round, all on the CLI")
	for i, req := range reqs {
		assert.Equal(t, "uid-1", req.MemberUID, "call %d must be addressed to the assignee's computer", i)
		assert.Equal(t, "demo/task-1", req.WorkDir, "call %d must run in the remote checkout", i)
		assert.Equal(t, "feature/tt-42", req.Branch, "call %d", i)
	}
}

// fakeLocalSession is what platform/executor/boardruns puts behind a run.
type fakeLocalSession struct {
	prs []string
}

func (f *fakeLocalSession) RunContext() LocalContext { return LocalContext{} }

func (f *fakeLocalSession) ResumeSession() string { return "" }

func (f *fakeLocalSession) WorkspaceKey(rel string) string { return LocalWorkspaceKey("uid-1", rel) }

func (f *fakeLocalSession) Ask(context.Context, string, domain.ClarificationRequest) error {
	return nil
}

func (f *fakeLocalSession) EnsurePR(_ context.Context, title string) (string, error) {
	f.prs = append(f.prs, title)
	return "https://github.com/acme/demo/pull/12", nil
}

func (f *fakeLocalSession) Decided(context.Context) bool { return false }
