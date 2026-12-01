package claudecode

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/core"
	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// fakeTransport records the last call it was asked to make and lets a test
// script the outcome via a scripted response.
type fakeTransport struct {
	configured bool
	lastMethod string
	lastMember string
	lastParams any
	lines      []string
	events     []string
	err        error
	ensured    string
}

func (f *fakeTransport) Configured() bool { return f.configured }

func (f *fakeTransport) Do(ctx context.Context, memberUID string, call port.RunnerCall) (json.RawMessage, error) {
	f.lastMethod = call.Method
	f.lastMember = memberUID
	f.lastParams = call.Params
	if call.OnOutput != nil {
		for _, line := range f.lines {
			call.OnOutput("stdout", line)
		}
	}
	if call.OnEvent != nil {
		for _, ev := range f.events {
			call.OnEvent(json.RawMessage(ev))
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	if call.Method == "workspace.ensure" {
		if f.ensured != "" {
			return json.RawMessage(f.ensured), nil
		}
		// The runner's own rule: the directory lands under agents/.
		return json.RawMessage(`{"rel":"agents/` + call.Params.(map[string]string)["dir"] + `"}`), nil
	}
	return json.RawMessage(`{"exit_code":0}`), nil
}

var _ port.RunnerTransport = (*fakeTransport)(nil)

func paramsOf(t *testing.T, tr *fakeTransport) claudeRunParams {
	t.Helper()
	p, ok := tr.lastParams.(claudeRunParams)
	require.True(t, ok, "expected claudeRunParams, got %T", tr.lastParams)
	return p
}

type fakeMCPProvider struct {
	cfg core.MCPConfig
	err error
}

func (f *fakeMCPProvider) ForRun(ctx context.Context, run core.MCPRun) (core.MCPConfig, func(), error) {
	return f.cfg, func() {}, f.err
}

func TestRemoteExecute_NoMember_UnassignedRunError(t *testing.T) {
	tr := &fakeTransport{configured: true}
	e := NewRemote(tr, RemoteConfig{})
	require.NotNil(t, e)
	_, err := e.Execute(context.Background(), domain.TaskExecution{WorkDir: "repo/task-1", TaskKey: "tt-1"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "no assignee")
}

func TestRemoteExecute_NoWorkDir(t *testing.T) {
	tr := &fakeTransport{configured: true}
	e := NewRemote(tr, RemoteConfig{})
	_, err := e.Execute(context.Background(), domain.TaskExecution{MemberUID: "m-1", TaskKey: "tt-1"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "no task workspace")
}

func TestNewRemote_UnconfiguredIsNil(t *testing.T) {
	require.Nil(t, NewRemote(&fakeTransport{configured: false}, RemoteConfig{}))
	require.Nil(t, NewRemote(nil, RemoteConfig{}))
}

func TestRemoteExecute_ParamsBuiltCorrectly(t *testing.T) {
	tr := &fakeTransport{configured: true, lines: []string{`{"type":"result","subtype":"success","result":"all done"}`}}
	mcp := &fakeMCPProvider{cfg: core.MCPConfig{URL: "https://pod.example/api/mcp?t=tenant-1", Token: "tok-123", Tools: []string{"move_board_task"}}}
	e := NewRemote(tr, RemoteConfig{MCPProvider: mcp, RunTimeout: 5 * time.Minute})
	require.NotNil(t, e)

	resp, err := e.Execute(context.Background(), domain.TaskExecution{
		MemberUID: "member-42",
		WorkDir:   "acme-api/task-9",
		TaskKey:   "tt-9",
		Branch:    "feature/tt-9",
		Model:     "claude-sonnet",
		Effort:    "high",
		Policy:    domain.ToolPolicy{AllowTools: []string{"run_terminal"}},
		Env:       map[string]string{"GOTOOLCHAIN": "go1.24.0", "NOT_ALLOWED": "x"},
		History: []domain.Message{
			{Role: domain.RoleSystem, Content: "You are an agent."},
			{Role: domain.RoleUser, Content: "do the thing"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "all done", resp.Message.Content)

	require.Equal(t, "claude.run", tr.lastMethod)
	require.Equal(t, "member-42", tr.lastMember)
	p := paramsOf(t, tr)
	require.Equal(t, "acme-api/task-9", p.Workspace)
	require.Equal(t, "claude-sonnet", p.Model)
	require.Equal(t, "high", p.Effort)
	require.Equal(t, permissionModeUnattended, p.PermissionMode)
	require.Equal(t, map[string]string{"GOTOOLCHAIN": "go1.24.0"}, p.Env, "the allowlist drops NOT_ALLOWED")
	require.NotNil(t, p.MCP)
	require.Equal(t, "https://pod.example/api/mcp?t=tenant-1", p.MCP.URL)
	require.Equal(t, "tok-123", p.MCP.Token)
	require.Equal(t, mcpServerName, p.MCP.ServerName)
	require.Contains(t, p.Prompt, "feature/tt-9", "the remote workspace note names the branch")
	require.Contains(t, p.Prompt, "do the thing")
}

func TestRemoteExecute_ResumeSendsContinuePrompt(t *testing.T) {
	tr := &fakeTransport{configured: true, lines: []string{`{"type":"result","subtype":"success","result":"resumed"}`}}
	e := NewRemote(tr, RemoteConfig{})
	_, err := e.Execute(context.Background(), domain.TaskExecution{
		MemberUID:       "member-1",
		WorkDir:         "repo/task-1",
		TaskKey:         "tt-1",
		ResumeSessionID: "cli-session-abc",
	})
	require.NoError(t, err)
	p := paramsOf(t, tr)
	require.Equal(t, "cli-session-abc", p.Resume)
}

func TestRemoteExecute_RunnerBlockPropagates(t *testing.T) {
	tr := &fakeTransport{configured: true, err: &domain.RunnerBlock{MemberUID: "member-1", Detail: "asleep"}}
	e := NewRemote(tr, RemoteConfig{})
	_, err := e.Execute(context.Background(), domain.TaskExecution{
		MemberUID: "member-1",
		WorkDir:   "repo/task-1",
		TaskKey:   "tt-1",
	})
	block, ok := domain.RunnerBlockOf(err)
	require.True(t, ok)
	require.Equal(t, "member-1", block.MemberUID)
}

func TestRemoteExecute_NoMCPProvider_OmitsMCP(t *testing.T) {
	tr := &fakeTransport{configured: true, lines: []string{`{"type":"result","subtype":"success","result":"ok"}`}}
	e := NewRemote(tr, RemoteConfig{})
	_, err := e.Execute(context.Background(), domain.TaskExecution{
		MemberUID: "member-1",
		WorkDir:   "repo/task-1",
		TaskKey:   "tt-1",
	})
	require.NoError(t, err)
	p := paramsOf(t, tr)
	require.Nil(t, p.MCP)
}

func TestRemoteExecuteChat_MemberFromRequest(t *testing.T) {
	tr := &fakeTransport{configured: true, lines: []string{`{"type":"result","subtype":"success","result":"hi there"}`}}
	e := NewRemote(tr, RemoteConfig{})
	result, err := e.ExecuteChat(context.Background(), domain.ChatExecution{
		MemberUID: "member-7",
		WorkDir:   "repo/agent-1",
		SessionID: "chat-1",
		History:   []domain.Message{{Role: domain.RoleUser, Content: "hello"}},
	}, port.ChatStream{})
	require.NoError(t, err)
	require.Equal(t, "hi there", result.Response.Message.Content)
	require.Equal(t, "member-7", tr.lastMember)
}

func TestRemoteExecuteChat_NoMember(t *testing.T) {
	tr := &fakeTransport{configured: true}
	e := NewRemote(tr, RemoteConfig{})
	_, err := e.ExecuteChat(context.Background(), domain.ChatExecution{WorkDir: "repo/agent-1", SessionID: "chat-1"}, port.ChatStream{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "no member")
}

func TestRemoteExecute_CountsTheToolsTheMembersSurfaceRanIntoTheRunsToolUsage(t *testing.T) {
	tr := &fakeTransport{
		configured: true,
		lines:      []string{`{"type":"result","subtype":"success","result":"done"}`},
		events: []string{
			`{"kind":"tool_call","source":"local","name":"browser_screenshot","is_error":false,"duration_ms":40}`,
			`{"kind":"tool_call","source":"local","name":"browser_click","is_error":true,"duration_ms":9}`,
			`{"kind":"tool_call","source":"remote","name":"move_board_task","is_error":false}`,
			`{"kind":"step","step":"x"}`,
			`not json`,
		},
	}
	e := NewRemote(tr, RemoteConfig{})
	require.NotNil(t, e)

	ctx, usage := registry.ContextWithToolUsage(context.Background())
	_, err := e.Execute(ctx, domain.TaskExecution{
		MemberUID: "member-1", WorkDir: "repo/task-1", TaskKey: "tt-1",
		History: []domain.Message{{Role: domain.RoleUser, Content: "go"}},
	})
	require.NoError(t, err)

	require.Equal(t, 1, usage.Count("browser_screenshot"), "a successful local call is evidence")
	require.Zero(t, usage.Count("browser_click"), "a failed one is not")
	require.Equal(t, map[string]int{"browser_click": 1}, usage.Failures())
	require.Zero(t, usage.Count("move_board_task"), "only the surface's own calls are counted here; the pod sees the others")
	require.True(t, usage.UsedAny(domain.UIObservationTools...))
}

func TestRemoteExecute_AnOlderRunnerWithoutSurfaceFramesLeavesTheUsageEmpty(t *testing.T) {
	tr := &fakeTransport{configured: true, lines: []string{`{"type":"result","subtype":"success","result":"done"}`}}
	e := NewRemote(tr, RemoteConfig{})
	ctx, usage := registry.ContextWithToolUsage(context.Background())
	_, err := e.Execute(ctx, domain.TaskExecution{
		MemberUID: "member-1", WorkDir: "repo/task-1", TaskKey: "tt-1",
		History: []domain.Message{{Role: domain.RoleUser, Content: "go"}},
	})
	require.NoError(t, err)
	require.False(t, usage.UsedAny(domain.UIObservationTools...))
}
