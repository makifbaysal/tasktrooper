package opencode

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/core"
	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

type fakeTransport struct {
	configured bool
	lastMethod string
	lastMember string
	lastParams any
	lines      []string
	events     []string
	err        error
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
	return json.RawMessage(`{"exit_code":0}`), nil
}

var _ port.RunnerTransport = (*fakeTransport)(nil)

type fakeMCPProvider struct {
	cfg core.MCPConfig
}

func (f *fakeMCPProvider) ForRun(ctx context.Context, run core.MCPRun) (core.MCPConfig, func(), error) {
	return f.cfg, func() {}, nil
}

func TestNewRemote_UnconfiguredIsNil(t *testing.T) {
	require.Nil(t, NewRemote(&fakeTransport{}, RemoteConfig{}))
	require.Nil(t, NewRemote(nil, RemoteConfig{}))
}

func TestRemoteExecute_ParamsAndMemberResolution(t *testing.T) {
	tr := &fakeTransport{configured: true, lines: []string{
		`{"type":"text","part":{"id":"t1","text":"done"}}`,
		`{"type":"step_finish","part":{"reason":"stop"}}`,
	}}
	mcp := &fakeMCPProvider{cfg: core.MCPConfig{URL: "https://pod.example/api/mcp?t=tenant-1", Token: "tok", Tools: []string{"move_board_task"}}}
	e := NewRemote(tr, RemoteConfig{MCPProvider: mcp})
	require.NotNil(t, e)

	_, err := e.Execute(context.Background(), domain.TaskExecution{
		MemberUID: "member-1",
		WorkDir:   "repo/task-1",
		TaskKey:   "tt-1",
		Model:     "openai/gpt-5",
		Branch:    "feature/tt-1",
		Env:       map[string]string{"GOTOOLCHAIN": "go1.24.0"},
		History:   []domain.Message{{Role: domain.RoleUser, Content: "do the thing"}},
	})
	require.NoError(t, err)
	require.Equal(t, "opencode.run", tr.lastMethod)
	require.Equal(t, "member-1", tr.lastMember)

	p, ok := tr.lastParams.(opencodeRunParams)
	require.True(t, ok)
	require.Equal(t, "repo/task-1", p.Workspace)
	require.Equal(t, "openai/gpt-5", p.Model)
	require.Equal(t, map[string]string{"GOTOOLCHAIN": "go1.24.0"}, p.Env)
	require.NotNil(t, p.MCP)
	require.Equal(t, "https://pod.example/api/mcp?t=tenant-1", p.MCP.URL)
	require.Equal(t, mcpServerName, p.MCP.ServerName)
	require.Contains(t, p.Prompt, "feature/tt-1")
}

func TestRemoteExecute_NoMember(t *testing.T) {
	e := NewRemote(&fakeTransport{configured: true}, RemoteConfig{})
	_, err := e.Execute(context.Background(), domain.TaskExecution{WorkDir: "repo/task-1", TaskKey: "tt-1"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "no assignee")
}

func TestRemoteExecute_RunnerBlockPropagates(t *testing.T) {
	tr := &fakeTransport{configured: true, err: &domain.RunnerBlock{MemberUID: "member-1"}}
	e := NewRemote(tr, RemoteConfig{})
	_, err := e.Execute(context.Background(), domain.TaskExecution{MemberUID: "member-1", WorkDir: "repo/task-1", TaskKey: "tt-1"})
	_, ok := domain.RunnerBlockOf(err)
	require.True(t, ok)
}

func TestRemoteExecuteChat_ResumeSendsOnlyNewMessage(t *testing.T) {
	tr := &fakeTransport{configured: true, lines: []string{`{"type":"text","part":{"id":"t1","text":"hi"}}`, `{"type":"step_finish","part":{"reason":"stop"}}`}}
	e := NewRemote(tr, RemoteConfig{})
	_, err := e.ExecuteChat(context.Background(), domain.ChatExecution{
		MemberUID:       "member-2",
		WorkDir:         "repo/agent-1",
		SessionID:       "chat-1",
		ResumeSessionID: "oc-session-1",
		Prompt:          "the new message",
	}, port.ChatStream{})
	require.NoError(t, err)
	p, ok := tr.lastParams.(opencodeRunParams)
	require.True(t, ok)
	require.Equal(t, "oc-session-1", p.Resume)
	require.Equal(t, "the new message", p.Prompt)
}

func TestRemoteExecute_CountsTheToolsTheMembersSurfaceRanIntoTheRunsToolUsage(t *testing.T) {
	tr := &fakeTransport{
		configured: true,
		lines:      []string{`{"type":"text","part":{"id":"t1","text":"done"}}`, `{"type":"step_finish","part":{"reason":"stop"}}`},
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
	tr := &fakeTransport{configured: true, lines: []string{`{"type":"text","part":{"id":"t1","text":"done"}}`, `{"type":"step_finish","part":{"reason":"stop"}}`}}
	e := NewRemote(tr, RemoteConfig{})
	ctx, usage := registry.ContextWithToolUsage(context.Background())
	_, err := e.Execute(ctx, domain.TaskExecution{
		MemberUID: "member-1", WorkDir: "repo/task-1", TaskKey: "tt-1",
		History: []domain.Message{{Role: domain.RoleUser, Content: "go"}},
	})
	require.NoError(t, err)
	require.False(t, usage.UsedAny(domain.UIObservationTools...))
}
