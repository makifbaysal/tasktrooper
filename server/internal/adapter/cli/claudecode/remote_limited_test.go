package claudecode

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

func TestAWorkspaceLimitedRunIsNeverSentToAnotherComputer(t *testing.T) {
	_, err := (&RemoteExecutor{}).Execute(context.Background(), domain.TaskExecution{
		Files: domain.FilesWorkspace, MemberUID: "u", WorkDir: "repo", Provider: domain.LLMProviderClaudeCode,
	})
	require.ErrorIs(t, err, domain.ErrHostExecutedUnservable)
}

func TestAnAnswerOnlyRunReachesNothingOfTheMembersComputer(t *testing.T) {
	tr := &fakeTransport{configured: true, lines: []string{`{"type":"result","subtype":"success","result":"an answer"}`}}
	e := NewRemote(tr, RemoteConfig{})
	resp, err := e.Execute(context.Background(), domain.TaskExecution{
		Files: domain.FilesNone, MemberUID: "u", WorkDir: "/tmp/on-the-server", Provider: domain.LLMProviderClaudeCode,
		Env:     map[string]string{"SECRET": "x"},
		History: []domain.Message{{Role: domain.RoleUser, Content: "who are you"}},
	})
	require.NoError(t, err)
	require.Equal(t, "an answer", resp.Message.Content)
	p := paramsOf(t, tr)
	require.Equal(t, "u", tr.lastMember)
	require.Equal(t, []string{answerTool}, p.Tools)
	require.Equal(t, "agents/"+answerWorkspace, p.Workspace)
	require.Empty(t, p.PermissionMode)
	require.Nil(t, p.MCP)
	require.Empty(t, p.Env)
}

func TestAnAnswerOnlyRunNeedsAMember(t *testing.T) {
	tr := &fakeTransport{configured: true}
	_, err := NewRemote(tr, RemoteConfig{}).Execute(context.Background(), domain.TaskExecution{Files: domain.FilesNone, Provider: domain.LLMProviderClaudeCode})
	require.Error(t, err)
	require.Empty(t, tr.lastMethod)
}

func TestAnAnswerOnlyRunStartsNothingWithoutADirectory(t *testing.T) {
	for _, body := range []string{`{}`, `{"rel":" "}`, `not json`} {
		tr := &fakeTransport{configured: true, ensured: body}
		_, err := NewRemote(tr, RemoteConfig{}).Execute(context.Background(), domain.TaskExecution{
			Files: domain.FilesNone, MemberUID: "u", Provider: domain.LLMProviderClaudeCode,
		})
		require.Error(t, err)
		require.Equal(t, "workspace.ensure", tr.lastMethod)
	}
}
