package executorremote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/core"
	runneradapter "github.com/makifbaysal/tasktrooper/server/internal/adapter/runner"
	"github.com/makifbaysal/tasktrooper/server/internal/application/activity"
	"github.com/makifbaysal/tasktrooper/server/internal/application/agent"
	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/application/runtrace"
	"github.com/makifbaysal/tasktrooper/server/internal/application/runtrace/runtracetest"
	usageapp "github.com/makifbaysal/tasktrooper/server/internal/application/usage"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

const endpointRef = domain.LLMProviderType("8f0e7c0a-1b2c-4d5e-9f00-0123456789ab")

type transportCall struct {
	method string
	member string
	params any
}

// fakeTransport stands in for the control plane and the member's runner: it
// replays scripted executor event payloads, then answers with a result or a
// refusal. during runs inside the call, where the coordination endpoint
// would be executing the run's board tools.
type fakeTransport struct {
	mu     sync.Mutex
	calls  []transportCall
	events []string
	result string
	err    error
	during func(ctx context.Context)
}

func (f *fakeTransport) Configured() bool { return true }

func (f *fakeTransport) Do(ctx context.Context, member string, call port.RunnerCall) (json.RawMessage, error) {
	f.mu.Lock()
	f.calls = append(f.calls, transportCall{method: call.Method, member: member, params: call.Params})
	f.mu.Unlock()
	if f.during != nil {
		f.during(ctx)
	}
	for _, ev := range f.events {
		if call.OnEvent != nil {
			call.OnEvent(json.RawMessage(ev))
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	return json.RawMessage(f.result), nil
}

func (f *fakeTransport) last(t *testing.T) transportCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	require.NotEmpty(t, f.calls, "nothing reached the member's computer")
	return f.calls[len(f.calls)-1]
}

func runParamsOf(t *testing.T, tr *fakeTransport) agentRunParams {
	t.Helper()
	p, ok := tr.last(t).params.(agentRunParams)
	require.True(t, ok, "expected agentRunParams, got %T", tr.last(t).params)
	return p
}

type fakeMCP struct {
	cfg core.MCPConfig
	got core.MCPRun
}

func (f *fakeMCP) ForRun(_ context.Context, run core.MCPRun) (core.MCPConfig, func(), error) {
	f.got = run
	return f.cfg, func() {}, nil
}

type namedAgents struct{ name string }

func (n namedAgents) GetAgent(context.Context, uuid.UUID) (domain.Agent, error) {
	return domain.Agent{Name: n.name}, nil
}

type stepStore struct {
	port.ActivityStore
	mu    sync.Mutex
	steps []recordedStep
}

type recordedStep struct {
	step string
	data map[string]any
}

func (s *stepStore) CreateRun(context.Context, *uuid.UUID, string, string) (domain.SessionRun, error) {
	return domain.SessionRun{ID: uuid.New()}, nil
}

func (s *stepStore) AppendStep(_ context.Context, _ uuid.UUID, step string, payload []byte) error {
	var data map[string]any
	_ = json.Unmarshal(payload, &data)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps = append(s.steps, recordedStep{step: step, data: data})
	return nil
}

func (s *stepStore) names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.steps))
	for _, st := range s.steps {
		out = append(out, fmt.Sprintf("%s:%v", st.step, st.data["call_id"]))
	}
	return out
}

func newTestExecutor(t *testing.T, tr *fakeTransport, cfg Config) *Executor {
	t.Helper()
	if cfg.RunTimeout == 0 {
		cfg.RunTimeout = 10 * time.Minute
	}
	e := New(tr, cfg)
	require.NotNil(t, e)
	e.newRunID = func() string { return "run-1" }
	return e
}

func boardRequest() domain.TaskExecution {
	return domain.TaskExecution{
		History: []domain.Message{
			{Role: domain.RoleSystem, Content: "You are the backend developer."},
			{Role: domain.RoleSystem, Content: "Project: an invoicing API."},
			{Role: domain.RoleUser, Content: "Implement tt-7: export archived invoices."},
		},
		Model:     "claude-sonnet-4-5",
		Provider:  domain.LLMProviderAnthropic,
		MaxTurns:  40,
		Effort:    "high",
		Policy:    domain.ToolPolicy{AllowTools: []string{"read_file", "run_terminal", "move_board_task"}},
		WorkDir:   "repos/acme-api/task-7",
		Branch:    "tt-7-export-archived",
		TaskKey:   "tt-7",
		MemberUID: "member-1",
	}
}

func TestNewIsNilWithoutATunnel(t *testing.T) {
	require.Nil(t, New(nil, Config{}))
	require.Nil(t, New(&unconfigured{}, Config{}))
}

type unconfigured struct{ fakeTransport }

func (*unconfigured) Configured() bool { return false }

func TestExecuteBuildsTheAgentRunRequest(t *testing.T) {
	repoID := uuid.New()
	tr := &fakeTransport{result: `{"final_text":"done","usage":{"llm_calls":1}}`}
	mcp := &fakeMCP{cfg: core.MCPConfig{URL: "https://app.example/api/mcp?t=tenant-1", Token: "run-token", Tools: []string{"move_board_task"}}}
	e := newTestExecutor(t, tr, Config{MCPProvider: mcp, Agents: namedAgents{name: "backend-developer"}, RunTimeout: 30 * time.Minute})
	ctx := registry.ContextWithAgentID(registry.ContextWithRepositoryID(context.Background(), repoID), uuid.New())

	req := boardRequest()
	req.Env = map[string]string{"NODE_VERSION": "20"}
	resp, err := e.Execute(ctx, req)
	require.NoError(t, err)
	require.Equal(t, "done", resp.Message.Content)

	call := tr.last(t)
	require.Equal(t, "agent.run", call.method)
	require.Equal(t, "member-1", call.member)
	p := runParamsOf(t, tr)
	require.Equal(t, "run-1", p.RunID)
	require.Equal(t, "board", p.Kind)
	require.Equal(t, "backend-developer", p.Agent.Name)
	require.Equal(t, "anthropic", p.Agent.ProviderID)
	require.Equal(t, "claude-sonnet-4-5", p.Agent.Model)
	require.Equal(t, 40, p.Agent.MaxTurns)
	require.Equal(t, "high", p.Agent.Effort)
	require.Equal(t, []string{"read_file", "run_terminal", "move_board_task"}, p.Agent.ToolPolicy.AllowTools)
	require.Contains(t, p.Agent.SystemPrompt, "You are the backend developer.")
	require.Contains(t, p.Agent.SystemPrompt, "tt-7-export-archived", "the checkout's branch and commit duty travel in the system prompt")
	require.Equal(t, []domain.Message{
		{Role: domain.RoleSystem, Content: "Project: an invoicing API."},
		{Role: domain.RoleUser, Content: "Implement tt-7: export archived invoices."},
	}, p.Messages, "every block after the persona reaches the executor in the loop's order")
	require.Equal(t, "repos/acme-api/task-7", p.Workspace)
	require.Equal(t, &mcpEndpoint{URL: "https://app.example/api/mcp?t=tenant-1", Token: "run-token", ServerName: "tasktrooper"}, p.MCP)
	require.Equal(t, &indexSpec{RepoKey: repoID.String(), Branch: "tt-7-export-archived"}, p.Index)
	require.Equal(t, int64(30*time.Minute/time.Millisecond), p.TimeoutMS)
	require.Equal(t, map[string]string{"NODE_VERSION": "20"}, p.Env, "the run's toolchain pins reach the processes it starts")
	require.Equal(t, "tt-7", mcp.got.Label)

	var wire map[string]any
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &wire))
	for _, key := range []string{"run_id", "kind", "agent", "messages", "workspace", "mcp", "index", "env", "timeout_ms"} {
		require.Contains(t, wire, key)
	}
	require.NotContains(t, wire, "prompt", "the trigger travels as the last user message, never twice")
}

func TestExecuteAddressesACustomEndpointByItsUUID(t *testing.T) {
	tr := &fakeTransport{result: `{"final_text":"ok"}`}
	e := newTestExecutor(t, tr, Config{})
	req := boardRequest()
	req.Provider = endpointRef

	_, err := e.Execute(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, string(endpointRef), runParamsOf(t, tr).Agent.ProviderID)
	require.Nil(t, runParamsOf(t, tr).Index, "no repository on the run, no index to name")
}

func TestExecuteNeverSendsAPathOnThisServer(t *testing.T) {
	tr := &fakeTransport{result: `{"final_text":"ok"}`}
	e := newTestExecutor(t, tr, Config{})
	req := boardRequest()
	req.WorkDir = "/var/lib/tasktrooper/workspaces/task-7"

	_, err := e.Execute(context.Background(), req)
	require.NoError(t, err)
	p := runParamsOf(t, tr)
	require.Empty(t, p.Workspace)
	require.NotContains(t, p.Agent.SystemPrompt, "tt-7-export-archived", "no checkout, so no checkout note")
}

func TestExecuteResolvesTheMember(t *testing.T) {
	tr := &fakeTransport{result: `{"final_text":"ok"}`}
	e := newTestExecutor(t, tr, Config{})
	req := boardRequest()
	req.MemberUID = ""

	_, err := e.Execute(context.Background(), req)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no assignee")

	_, err = e.Execute(registry.ContextWithActorUserID(context.Background(), "member-chatting"), req)
	require.NoError(t, err)
	require.Equal(t, "member-chatting", tr.last(t).member, "a run started from a request goes to the requester's computer")
}

func TestExecuteRecordsTheStreamWhereALocalRunWould(t *testing.T) {
	store := &stepStore{}
	ctx, _, err := activity.StartRun(context.Background(), store, nil, "req-1", "claude-sonnet-4-5")
	require.NoError(t, err)
	ctx, tools := registry.ContextWithToolUsage(ctx)
	ctx, tokens := usageapp.ContextWithTokenUsage(ctx)

	tr := &fakeTransport{
		events: []string{
			`{"seq":1,"kind":"step","step":"iteration_start","data":{"iteration":1}}`,
			`{"seq":2,"kind":"step","step":"tool_call_start","data":{"tool":"read_file","call_id":"c1"}}`,
			`{"seq":3,"kind":"tool_call","call_id":"c1","name":"read_file","source":"local"}`,
			`{"seq":4,"kind":"tool_result","call_id":"c1","name":"read_file","source":"local","is_error":false}`,
			`{"seq":5,"kind":"step","step":"tool_call_result","data":{"tool":"read_file","call_id":"c1"}}`,
			`{"seq":6,"kind":"step","step":"tool_call_start","data":{"tool":"move_board_task","call_id":"c2"}}`,
			`{"seq":7,"kind":"tool_call","call_id":"c2","name":"move_board_task","source":"remote"}`,
			`{"seq":8,"kind":"tool_result","call_id":"c2","name":"move_board_task","source":"remote","is_error":false}`,
			`{"seq":9,"kind":"step","step":"tool_call_result","data":{"tool":"move_board_task","call_id":"c2"}}`,
			`{"seq":10,"kind":"tool_call","call_id":"c3","name":"run_terminal","source":"local"}`,
			`{"seq":11,"kind":"tool_result","call_id":"c3","name":"run_terminal","source":"local","is_error":true}`,
			`{"seq":12,"kind":"usage","provider_id":"anthropic","model":"claude-sonnet-4-5","prompt_tokens":100,"completion_tokens":20,"total_tokens":120}`,
			`{"seq":13,"kind":"text","delta":"ignored on a board run"}`,
		},
		result: `{"final_text":"done","usage":{"llm_calls":2,"prompt_tokens":150,"completion_tokens":30,"total_tokens":180},` +
			`"tool_usage":["grep_code","move_board_task","read_file"],"tool_counts":{"read_file":1,"move_board_task":1,"grep_code":1},` +
			`"tool_errors":{"run_terminal":1},"stop_reason":"end_turn"}`,
		during: func(ctx context.Context) {
			registry.ToolUsageFromContext(ctx).Record("move_board_task")
		},
	}
	e := newTestExecutor(t, tr, Config{Usage: usageapp.NewMeter(nil)})

	resp, err := e.Execute(ctx, boardRequest())
	require.NoError(t, err)

	require.Equal(t, "done", resp.Message.Content)
	require.Equal(t, domain.StopReasonEnd, resp.StopReason)
	require.Equal(t, domain.Usage{PromptTokens: 150, CompletionTokens: 30}, domain.Usage{PromptTokens: resp.Usage.PromptTokens, CompletionTokens: resp.Usage.CompletionTokens})

	require.Equal(t, []string{"iteration_start:<nil>", "tool_call_start:c1", "tool_call_result:c1"}, store.names(),
		"a board tool's steps are recorded by the endpoint that ran it, not a second time from the stream")

	require.Equal(t, 1, tools.Count("read_file"))
	require.Equal(t, 1, tools.Count("move_board_task"), "the endpoint already counted the board tool; the stream must not count it again")
	require.Equal(t, 1, tools.Count("grep_code"), "a call the events missed is topped up from the run's own counts")
	require.Equal(t, map[string]int{"run_terminal": 1}, tools.Failures())

	totals := tokens.Totals()
	require.Equal(t, int64(150), totals.PromptTokens, "the usage event plus the summary's remainder")
	require.Equal(t, int64(30), totals.CompletionTokens)
}

func TestExecuteReadsTheClarificationTheEndpointRecorded(t *testing.T) {
	question := domain.ClarificationRequest{Context: "which archive?", Questions: []domain.ClarificationQuestion{{ID: "q1", Prompt: "Soft-deleted too?"}}}
	tr := &fakeTransport{
		result: `{"final_text":"I asked."}`,
		during: func(ctx context.Context) { domain.ClarificationSinkFrom(ctx).Record(question) },
	}
	e := newTestExecutor(t, tr, Config{})
	ctx := domain.WithClarificationSink(context.Background(), &domain.ClarificationSink{})

	resp, err := e.Execute(ctx, boardRequest())
	require.NoError(t, err)
	require.NotNil(t, resp.Clarification)
	require.Equal(t, "which archive?", resp.Clarification.Context)
}

func failure(code, message, detail string) error {
	return fmt.Errorf("forwarded: %w", &runneradapter.Error{Code: code, Message: message, Method: "agent.run", Detail: json.RawMessage(detail)})
}

func TestExecuteMapsTheExecutorsFailures(t *testing.T) {

	t.Run("no computer attached is the runner block the board parks on", func(t *testing.T) {
		e := newTestExecutor(t, &fakeTransport{err: &domain.RunnerBlock{MemberUID: "member-1", Detail: "asleep"}}, Config{})
		_, err := e.Execute(context.Background(), boardRequest())
		block, ok := domain.RunnerBlockOf(err)
		require.True(t, ok, "%v", err)
		require.Equal(t, "member-1", block.MemberUID)
	})

	t.Run("a tunnel drop parks", func(t *testing.T) {
		e := newTestExecutor(t, &fakeTransport{err: runneradapter.ErrIncomplete}, Config{})
		_, err := e.Execute(context.Background(), boardRequest())
		_, parks := domain.RunnerParkOf(err)
		require.True(t, parks, "%v", err)
	})

	t.Run("budget_exhausted is the loop's own error with its partial answer", func(t *testing.T) {
		ctx, tools := registry.ContextWithToolUsage(context.Background())
		e := newTestExecutor(t, &fakeTransport{
			events: []string{`{"kind":"step","step":"iteration_start","data":{"iteration":1}}`, `{"kind":"step","step":"iteration_start","data":{"iteration":2}}`},
			err: failure("budget_exhausted", "agent loop exceeded maximum iterations (2): …",
				`{"code":"budget_exhausted","message":"agent loop exceeded maximum iterations (2): …","partial":"half the export is done",`+
					`"run":{"usage":{"llm_calls":2,"prompt_tokens":40},"tool_usage":["read_file"],"tool_counts":{"read_file":3}}}`),
		}, Config{})

		_, err := e.Execute(ctx, boardRequest())
		var budget *agent.BudgetExhaustedError
		require.True(t, errors.As(err, &budget), "%v", err)
		require.Equal(t, "half the export is done", budget.Partial)
		require.Equal(t, 2, budget.Stats.Iterations)
		require.Equal(t, 3, budget.Stats.ByTool["read_file"])
		require.Equal(t, 40, budget.Budget)
		require.Equal(t, 3, tools.Count("read_file"), "the failed run's tool evidence still reaches the ledger")
	})

	t.Run("a stuck loop keeps saying it was stuck", func(t *testing.T) {
		e := newTestExecutor(t, &fakeTransport{err: failure("budget_exhausted", "agent loop stopped: repeated the same call with no new result (…)", "")}, Config{})
		_, err := e.Execute(context.Background(), boardRequest())
		var budget *agent.BudgetExhaustedError
		require.True(t, errors.As(err, &budget))
		require.True(t, budget.Stuck)
	})

	t.Run("rate_limited is the rate limit every caller already explains", func(t *testing.T) {
		e := newTestExecutor(t, &fakeTransport{err: failure("rate_limited", "slow down", `{"code":"rate_limited","message":"slow down","retry_after_ms":1500}`)}, Config{})
		_, err := e.Execute(context.Background(), boardRequest())
		rl, ok := domain.RateLimitOf(err)
		require.True(t, ok, "%v", err)
		require.Equal(t, 1500*time.Millisecond, rl.RetryAfter)
		require.Equal(t, "anthropic", rl.Provider)
		var chatFailed *agent.ChatFailedError
		require.True(t, errors.As(err, &chatFailed))
	})

	t.Run("upstream is a failed model call", func(t *testing.T) {
		e := newTestExecutor(t, &fakeTransport{err: failure("upstream", "provider answered 500", "")}, Config{})
		_, err := e.Execute(context.Background(), boardRequest())
		var chatFailed *agent.ChatFailedError
		require.True(t, errors.As(err, &chatFailed), "%v", err)
		var httpErr *domain.LLMHTTPError
		require.True(t, errors.As(err, &httpErr))
		require.Contains(t, err.Error(), "provider answered 500")
		_, rateLimited := domain.RateLimitOf(err)
		require.False(t, rateLimited)
	})

	t.Run("cancelled on the computer is a cancellation a board run parks on", func(t *testing.T) {
		e := newTestExecutor(t, &fakeTransport{err: failure("cancelled", "the executor is shutting down", "")}, Config{})
		_, err := e.Execute(context.Background(), boardRequest())
		require.True(t, errors.Is(err, context.Canceled), "%v", err)
		_, parks := domain.RunnerParkOf(err)
		require.True(t, parks)
	})

	t.Run("a stop from this side is the run context's own error", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		e := newTestExecutor(t, &fakeTransport{
			during: func(context.Context) { cancel() },
			err:    failure("cancelled", "cancel requested", ""),
		}, Config{})
		_, err := e.Execute(ctx, boardRequest())
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, context.Canceled, err)
	})

	t.Run("timeout is a deadline", func(t *testing.T) {
		e := newTestExecutor(t, &fakeTransport{err: failure("timeout", "the run reached its timeout of 600000ms", "")}, Config{})
		_, err := e.Execute(context.Background(), boardRequest())
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})

	t.Run("an old runner says what to update", func(t *testing.T) {
		e := newTestExecutor(t, &fakeTransport{err: failure("unsupported_method", "agent.run", "")}, Config{})
		_, err := e.Execute(context.Background(), boardRequest())
		require.ErrorIs(t, err, errExecutorMissing)
	})

	t.Run("anything else keeps the executor's code and message", func(t *testing.T) {
		e := newTestExecutor(t, &fakeTransport{err: failure("bad_request", "workspace repos/acme-api/task-7 does not exist", "")}, Config{})
		_, err := e.Execute(context.Background(), boardRequest())
		require.Error(t, err)
		require.Contains(t, err.Error(), "bad_request")
		require.Contains(t, err.Error(), "does not exist")
	})
}

func TestExecuteChatStreamsTheAnswer(t *testing.T) {
	tr := &fakeTransport{
		events: []string{
			`{"kind":"text","delta":"Let me look."}`,
			`{"kind":"text","segment_break":true}`,
			`{"kind":"text","delta":"The routes are "}`,
			`{"kind":"text","delta":"in handler.go."}`,
		},
		result: `{"final_text":"The routes are in handler.go."}`,
	}
	e := newTestExecutor(t, tr, Config{})
	var text []string
	breaks := 0

	result, err := e.ExecuteChat(context.Background(), domain.ChatExecution{
		History: []domain.Message{
			{Role: domain.RoleSystem, Content: "You are the backend developer."},
			{Role: domain.RoleUser, Content: "Where are the routes?"},
		},
		Model:     "gpt-4.1",
		Provider:  domain.LLMProviderOpenAI,
		Policy:    domain.ToolPolicy{AllowTools: []string{"read_file", "ask_user"}},
		WorkDir:   "agent-123",
		SessionID: "chat-1",
		MemberUID: "member-9",
	}, port.ChatStream{
		OnText:         func(s string) { text = append(text, s) },
		OnSegmentBreak: func() { breaks++ },
	})
	require.NoError(t, err)

	require.Equal(t, "The routes are in handler.go.", result.Response.Message.Content)
	require.Empty(t, result.CLISessionID, "an executor run keeps no session between turns")
	require.Equal(t, []string{"Let me look.", "The routes are ", "in handler.go."}, text)
	require.Equal(t, 1, breaks)

	call := tr.last(t)
	require.Equal(t, "member-9", call.member)
	p := runParamsOf(t, tr)
	require.Equal(t, "chat", p.Kind)
	require.Equal(t, "openai", p.Agent.ProviderID)
	require.Equal(t, "agent-123", p.Workspace)
	require.Equal(t, "You are the backend developer.", p.Agent.SystemPrompt, "an unbound chat dir is no checkout, so no checkout note")
	require.Equal(t, []domain.Message{{Role: domain.RoleUser, Content: "Where are the routes?"}}, p.Messages)
}

func TestExecuteChatNeedsAMember(t *testing.T) {
	e := newTestExecutor(t, &fakeTransport{}, Config{})
	_, err := e.ExecuteChat(context.Background(), domain.ChatExecution{SessionID: "chat-1", Provider: domain.LLMProviderOpenAI}, port.ChatStream{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "no member")
}

// TestExecuteTakesTheLocalIndexEvents: an executor with a code index (upstream
// cloud/local-index) adds index_progress events and index_ensure /
// index_context steps to the run's stream. Progress is the desktop's to show;
// the steps are recorded like any other; neither fails the run.
func TestExecuteTakesTheLocalIndexEvents(t *testing.T) {
	store := &stepStore{}
	ctx, _, err := activity.StartRun(context.Background(), store, nil, "req-1", "claude-sonnet-4-5")
	require.NoError(t, err)

	tr := &fakeTransport{
		events: []string{
			`{"seq":1,"kind":"index_progress","phase":"scanning","files_processed":10,"files_total":40}`,
			`{"seq":2,"kind":"step","step":"index_ensure","data":{"repo_key":"acme-api","status":"ready","files":40}}`,
			`{"seq":3,"kind":"step","step":"index_context","data":{"repo_key":"acme-api","injected":true,"tools":2,"duration_ms":12}}`,
			`{"seq":4,"kind":"step","step":"iteration_start","data":{"iteration":1}}`,
		},
		result: `{"final_text":"done","usage":{"llm_calls":1,"prompt_tokens":10,"completion_tokens":2,"total_tokens":12},"stop_reason":"end_turn"}`,
	}
	e := newTestExecutor(t, tr, Config{Usage: usageapp.NewMeter(nil)})

	resp, err := e.Execute(ctx, boardRequest())
	require.NoError(t, err)
	require.Equal(t, "done", resp.Message.Content)
	require.Equal(t, []string{"index_ensure:<nil>", "index_context:<nil>", "iteration_start:<nil>"}, store.names())
}

type fakeToolchains struct {
	env       map[string]string
	err       error
	member    string
	workspace string
}

func (f *fakeToolchains) Available() bool { return true }

func (f *fakeToolchains) Detect(_ context.Context, member, workspace string) (map[string]string, error) {
	f.member, f.workspace = member, workspace
	return f.env, f.err
}

func chatInCheckout() domain.ChatExecution {
	return domain.ChatExecution{
		History:   []domain.Message{{Role: domain.RoleUser, Content: "Run the tests."}},
		Provider:  domain.LLMProviderOpenAI,
		WorkDir:   "repos/acme-api/default",
		SessionID: "chat-1",
		MemberUID: "member-9",
	}
}

func TestExecuteChatSendsTheCheckoutsToolchainEnv(t *testing.T) {
	tr := &fakeTransport{result: `{"final_text":"ok"}`}
	tc := &fakeToolchains{env: map[string]string{"NODE_VERSION": "20"}}
	e := newTestExecutor(t, tr, Config{Toolchains: tc})

	_, err := e.ExecuteChat(context.Background(), chatInCheckout(), port.ChatStream{})
	require.NoError(t, err)

	require.Equal(t, "member-9", tc.member)
	require.Equal(t, "repos/acme-api/default", tc.workspace)
	require.Equal(t, map[string]string{"NODE_VERSION": "20"}, runParamsOf(t, tr).Env)
}

func TestExecuteChatRunsOnDefaultsWhenTheToolchainCannotBeRead(t *testing.T) {
	tr := &fakeTransport{result: `{"final_text":"ok"}`}
	e := newTestExecutor(t, tr, Config{Toolchains: &fakeToolchains{err: errors.New("offline")}})

	_, err := e.ExecuteChat(context.Background(), chatInCheckout(), port.ChatStream{})
	require.NoError(t, err)
	require.Empty(t, runParamsOf(t, tr).Env)
}

func TestExecuteChatWithoutADetectorSendsNoEnv(t *testing.T) {
	tr := &fakeTransport{result: `{"final_text":"ok"}`}
	e := newTestExecutor(t, tr, Config{})

	_, err := e.ExecuteChat(context.Background(), chatInCheckout(), port.ChatStream{})
	require.NoError(t, err)
	require.Empty(t, runParamsOf(t, tr).Env)
}

func TestExecuteWritesTheMembersToolCallsIntoTheRunTrace(t *testing.T) {
	traces := runtracetest.NewMemStore()
	rec := runtrace.Start(context.Background(), traces, runtrace.Meta{RunID: uuid.New(), TaskID: uuid.New(), AgentID: uuid.New(), Remote: true, DisplayRoot: "/Users/m/work/repo"})
	ctx := runtrace.WithRecorder(context.Background(), rec)
	ctx, _, err := activity.StartRun(ctx, &stepStore{}, nil, "req-1", "claude-sonnet-4-5")
	require.NoError(t, err)
	ctx, _ = registry.ContextWithToolUsage(ctx)
	ctx, _ = usageapp.ContextWithTokenUsage(ctx)

	tr := &fakeTransport{
		events: []string{
			`{"seq":1,"kind":"step","step":"tool_call_start","data":{"tool":"run_terminal","call_id":"c1","arguments":"{\"command\":\"go test ./... --token=abcdef123456\"}"}}`,
			`{"seq":2,"kind":"tool_call","call_id":"c1","name":"run_terminal","source":"local"}`,
			`{"seq":3,"kind":"step","step":"tool_call_result","data":{"tool":"run_terminal","call_id":"c1","content":"exit error: exit status 1\noutput:\nFAIL","is_error":true}}`,
			`{"seq":4,"kind":"step","step":"tool_call_start","data":{"tool":"move_board_task","call_id":"c2","arguments":"{}"}}`,
			`{"seq":5,"kind":"tool_call","call_id":"c2","name":"move_board_task","source":"remote"}`,
			`{"seq":6,"kind":"step","step":"tool_call_result","data":{"tool":"move_board_task","call_id":"c2","content":"moved"}}`,
		},
		result: `{"final_text":"done","usage":{"llm_calls":1,"prompt_tokens":1,"completion_tokens":1,"total_tokens":2},"tool_usage":[],"stop_reason":"end_turn"}`,
	}
	e := newTestExecutor(t, tr, Config{Usage: usageapp.NewMeter(nil)})
	_, err = e.Execute(ctx, boardRequest())
	require.NoError(t, err)

	require.Len(t, traces.Events, 1, "the coordination tool is traced by the endpoint that ran it")
	ev := traces.BySeq(1)
	require.Equal(t, domain.TraceCategoryExec, ev.Category)
	require.Equal(t, domain.TraceStatusError, ev.Status)
	require.NotContains(t, string(ev.Detail), "abcdef123456")
}
