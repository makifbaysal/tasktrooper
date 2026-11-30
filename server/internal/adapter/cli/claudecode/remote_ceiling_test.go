package claudecode

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/core"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

type recordingMCP struct {
	got core.MCPRun
}

func (r *recordingMCP) ForRun(_ context.Context, run core.MCPRun) (core.MCPConfig, func(), error) {
	r.got = run
	return core.MCPConfig{URL: "https://app.example/api/mcp?t=tenant-1", Token: "tok", Tools: []string{"list_error_groups"}}, func() {}, nil
}

// A release-engineer AI job's turn carries a tool ceiling that never travels
// on its own (SessionMessageRequest.ToolCeiling is json:"-"): the session
// folds it into the turn's policy first. On the member's computer that policy
// is the whole tool surface: the CLI's built-ins, the run's MCP token and the
// local surface all get the narrowed one, on the wire.
func TestARemoteChatTurnCarriesItsToolCeilingToTheMembersComputer(t *testing.T) {
	wide := domain.ToolPolicy{AllowTools: []string{"run_terminal", "write_file", "fetch_url", "list_error_groups", "propose_error_definitions"}}
	ceiled := domain.CeilToolPolicy(wide, []string{"list_error_groups", "propose_error_definitions", "ask_user"})
	require.NotContains(t, ceiled.AllowTools, "run_terminal")

	tr := &fakeTransport{configured: true, lines: []string{`{"type":"result","subtype":"success","result":"ok"}`}}
	mcp := &recordingMCP{}
	e := NewRemote(tr, RemoteConfig{MCPProvider: mcp})
	_, err := e.ExecuteChat(context.Background(), domain.ChatExecution{
		MemberUID: "member-1", WorkDir: "repos/acme/default", SessionID: "job-chat-1",
		History: []domain.Message{{Role: domain.RoleUser, Content: "define the errors"}},
		Policy:  ceiled,
	}, port.ChatStream{})
	require.NoError(t, err)

	require.Equal(t, ceiled, mcp.got.Policy, "the run's MCP token is minted for the narrowed policy")
	raw, err := json.Marshal(tr.lastParams)
	require.NoError(t, err)
	var wire struct {
		Tools []string `json:"tools"`
		MCP   struct {
			ToolPolicy *domain.ToolPolicy `json:"tool_policy"`
		} `json:"mcp"`
	}
	require.NoError(t, json.Unmarshal(raw, &wire))
	require.Equal(t, domain.NativeToolsForPolicy(ceiled), wire.Tools)
	for _, native := range []string{"Bash", "Write", "Edit", "WebFetch"} {
		require.NotContains(t, wire.Tools, native, "a narrowed turn gets no %s on the member's computer", native)
	}
	require.NotNil(t, wire.MCP.ToolPolicy)
	require.Equal(t, ceiled, *wire.MCP.ToolPolicy, "the local surface obeys the same narrowed policy")
}
