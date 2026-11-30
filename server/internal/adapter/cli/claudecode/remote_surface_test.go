package claudecode

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/core"
	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

type memberRecordingMCP struct {
	fakeMCPProvider
	runs []core.MCPRun
}

func (m *memberRecordingMCP) ForRun(ctx context.Context, run core.MCPRun) (core.MCPConfig, func(), error) {
	m.runs = append(m.runs, run)
	return m.fakeMCPProvider.ForRun(ctx, run)
}

// The member's computer serves some tools of its own on the run's local
// surface, so the credential is minted for that member, and the surface
// gets the run's policy and code index with the run's mcp block.
func TestRemoteExecute_TheSurfaceGetsThePolicyAndIndexAndTheCredentialTheMember(t *testing.T) {
	tr := &fakeTransport{configured: true, lines: []string{`{"type":"result","subtype":"success","result":"done"}`}}
	mcp := &memberRecordingMCP{fakeMCPProvider: fakeMCPProvider{cfg: core.MCPConfig{URL: "https://pod.example/api/mcp?t=t-1", Token: "tok-1"}}}
	e := NewRemote(tr, RemoteConfig{MCPProvider: mcp, RunTimeout: time.Minute})
	repo := uuid.New()
	policy := domain.ToolPolicy{AllowTools: []string{"browser_click", "move_board_task"}}

	_, err := e.Execute(registry.ContextWithRepositoryID(context.Background(), repo), domain.TaskExecution{
		MemberUID: "member-7",
		WorkDir:   "acme/task-3",
		TaskKey:   "tt-3",
		Branch:    "feature/tt-3",
		Policy:    policy,
		History:   []domain.Message{{Role: domain.RoleUser, Content: "go"}},
	})
	require.NoError(t, err)
	require.Len(t, mcp.runs, 1)
	require.Equal(t, "member-7", mcp.runs[0].Member)

	raw, err := json.Marshal(paramsOf(t, tr).MCP)
	require.NoError(t, err)
	require.JSONEq(t, `{"url":"https://pod.example/api/mcp?t=t-1","token":"tok-1","server_name":"tasktrooper",
		"tool_policy":{"allow_tools":["browser_click","move_board_task"]},
		"index":{"repo_key":"`+repo.String()+`","branch":"feature/tt-3"}}`, string(raw))
}

func TestRemoteExecuteChat_AnUnboundChatSendsNoIndex(t *testing.T) {
	tr := &fakeTransport{configured: true, lines: []string{`{"type":"result","subtype":"success","result":"hi"}`}}
	mcp := &memberRecordingMCP{fakeMCPProvider: fakeMCPProvider{cfg: core.MCPConfig{URL: "https://pod.example/api/mcp?t=t-1", Token: "tok-2"}}}
	e := NewRemote(tr, RemoteConfig{MCPProvider: mcp, RunTimeout: time.Minute})

	_, err := e.ExecuteChat(context.Background(), domain.ChatExecution{
		MemberUID: "member-8", WorkDir: "session-1", SessionID: "s-1",
		History: []domain.Message{{Role: domain.RoleUser, Content: "hello"}},
	}, port.ChatStream{})
	require.NoError(t, err)
	require.Equal(t, "member-8", mcp.runs[0].Member)

	raw, err := json.Marshal(paramsOf(t, tr).MCP)
	require.NoError(t, err)
	require.JSONEq(t, `{"url":"https://pod.example/api/mcp?t=t-1","token":"tok-2","server_name":"tasktrooper"}`, string(raw),
		"no policy (everything allowed) and no repository: nothing more to send")
}
