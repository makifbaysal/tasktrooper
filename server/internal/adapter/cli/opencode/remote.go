package opencode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/core"
	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	usageapp "github.com/makifbaysal/tasktrooper/server/internal/application/usage"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// RemoteExecutor runs a board task or a chat turn in a headless OpenCode
// session on the ASSIGNEE'S MAC, through the control plane's runner tunnel —
// opencode's counterpart to claudecode.RemoteExecutor, whose own package
// comment explains the shared design in full.
//
// What differs from the claude_code remote executor:
//
//   - MCP travels as ONE environment variable, not a file: opencode.run's
//     `mcp` object is rendered into OPENCODE_CONFIG_CONTENT by the runner
//     itself, so there is nothing for this process to write or clean up.
//   - There is no init guard: the local opencode.Executor never wires one
//     either (see core.Family — opencode's stream carries no equivalent of
//     Claude Code's mcp_servers init event), so a remote run does not
//     invent one.
//   - Resume is real: opencode's own session id arrives on every event
//     (outcome.SessionID) and `resume` continues it — unlike the local
//     executor, which never reads it back.
type RemoteExecutor struct {
	tr          port.RunnerTransport
	mcpProvider core.MCPProvider
	runTimeout  time.Duration
	slotWait    time.Duration
	shared      port.MemberSlots
	usage       *usageapp.Meter

	now func() time.Time
}

var (
	_ port.TaskExecutor = (*RemoteExecutor)(nil)
	_ port.ChatExecutor = (*RemoteExecutor)(nil)
)

const DefaultRemoteSlotWait = 2 * time.Minute

// RemoteConfig is RemoteExecutor's construction-time knobs.
type RemoteConfig struct {
	SharedSlots port.MemberSlots
	RunTimeout  time.Duration
	MCPProvider core.MCPProvider
	Usage       *usageapp.Meter
}

// NewRemote returns nil when there is no control plane to forward through,
// matching claudecode.NewRemote.
func NewRemote(tr port.RunnerTransport, cfg RemoteConfig) *RemoteExecutor {
	if tr == nil || !tr.Configured() {
		return nil
	}
	runTimeout := cfg.RunTimeout
	if runTimeout <= 0 {
		runTimeout = DefaultRunTimeout
	}
	return &RemoteExecutor{
		tr:          tr,
		mcpProvider: cfg.MCPProvider,
		runTimeout:  runTimeout,
		slotWait:    DefaultRemoteSlotWait,
		shared:      cfg.SharedSlots,
		usage:       cfg.Usage,
		now:         time.Now,
	}
}

func (e *RemoteExecutor) Supports(provider domain.LLMProviderType) bool {
	return e != nil && provider == domain.LLMProviderOpencode
}

// opencodeRunParams is the runner's opencode.run request — the runner's own
// shape, validated on the far side.
type opencodeRunParams struct {
	Workspace string            `json:"workspace"`
	Prompt    string            `json:"prompt"`
	Model     string            `json:"model,omitempty"`
	Resume    string            `json:"resume,omitempty"`
	TimeoutMS int64             `json:"timeout_ms,omitempty"`
	MCP       *opencodeRunMCP   `json:"mcp,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
}

type opencodeRunMCP struct {
	URL        string `json:"url"`
	Token      string `json:"token"`
	ServerName string `json:"server_name"`
	core.RemoteSurface
}

func opencodeMCPParams(cfg core.MCPConfig, surface core.RemoteSurface) *opencodeRunMCP {
	if !cfg.Set() {
		return nil
	}
	return &opencodeRunMCP{URL: cfg.URL, Token: cfg.Token, ServerName: mcpServerName, RemoteSurface: surface}
}

func (e *RemoteExecutor) Execute(ctx context.Context, req domain.TaskExecution) (_ domain.AgentResponse, err error) {
	if e == nil {
		return domain.AgentResponse{}, errors.New("no control plane is configured, so there is no computer to run this on")
	}
	if req.Files.Limited() {
		// The run was prepared for a directory on this server's disk, and the
		// member's runner is not told its limits.
		return domain.AgentResponse{}, domain.ErrHostExecutedProvider(req.Provider)
	}
	member := strings.TrimSpace(req.MemberUID)
	if member == "" {
		return domain.AgentResponse{}, domain.UnassignedRunError(req.TaskKey)
	}
	if strings.TrimSpace(req.WorkDir) == "" {
		return domain.AgentResponse{}, errors.New("opencode executor: no task workspace to run in")
	}

	release, err := e.acquire(ctx, member)
	if err != nil {
		return domain.AgentResponse{}, err
	}
	defer release()

	mcpCfg, releaseMCP, err := core.ResolveMCP(ctx, e.mcpProvider, core.MCPConfig{}, core.MCPRun{Policy: req.Policy, Label: req.TaskKey, Member: member})
	defer core.ReleaseUnlessDetached(releaseMCP, &err)
	if err != nil {
		return domain.AgentResponse{}, err
	}

	sessionEnv, refusedEnv := core.RemoteSessionEnv(req.Env)
	if len(refusedEnv) > 0 {
		log.Warn().Strs("names", refusedEnv).Str("task", req.TaskKey).
			Msg("opencode (remote): dropped session environment outside the allowlist")
	}

	params := opencodeRunParams{
		Workspace: req.WorkDir,
		Prompt:    core.WithRemoteWorkspaceNote(core.FlattenHistory(req.History), req.Branch, req.PlatformBranch),
		Model:     strings.TrimSpace(req.Model),
		TimeoutMS: e.runTimeout.Milliseconds(),
		MCP:       opencodeMCPParams(mcpCfg, core.RemoteSurfaceFor(ctx, req.Policy, req.Branch)),
		Env:       sessionEnv,
	}

	s, err := e.stream(ctx, member, req.TaskKey, req.ResumeKey, params, port.ChatStream{})
	if err != nil {
		return domain.AgentResponse{}, err
	}
	return e.finish(ctx, req.TaskKey, s)
}

func (e *RemoteExecutor) ExecuteChat(ctx context.Context, req domain.ChatExecution, out port.ChatStream) (domain.ChatResult, error) {
	if e == nil {
		return domain.ChatResult{}, errors.New("opencode executor is not configured")
	}
	if strings.TrimSpace(req.WorkDir) == "" {
		return domain.ChatResult{}, errors.New("opencode executor: no chat workspace to run in")
	}
	member := strings.TrimSpace(req.MemberUID)
	if member == "" {
		return domain.ChatResult{}, errors.New("this chat names no member, so there is no computer to run it on")
	}

	release, err := e.acquire(ctx, member)
	if err != nil {
		return domain.ChatResult{}, err
	}
	defer release()

	mcpCfg, releaseMCP, err := core.ResolveMCP(ctx, e.mcpProvider, core.MCPConfig{}, core.MCPRun{Policy: req.Policy, Label: req.SessionID, Member: member})
	defer releaseMCP()
	if err != nil {
		return domain.ChatResult{}, err
	}

	resume := strings.TrimSpace(req.ResumeSessionID)
	prompt := core.FlattenHistory(req.History)
	if resume != "" {
		prompt = strings.TrimSpace(req.Prompt)
		if prompt == "" {
			prompt = core.FlattenHistory(req.History)
		}
	} else {
		prompt = core.WithRemoteWorkspaceNote(prompt, req.Branch, "")
	}

	params := opencodeRunParams{
		Workspace: req.WorkDir,
		Prompt:    prompt,
		Model:     strings.TrimSpace(req.Model),
		Resume:    resume,
		TimeoutMS: e.runTimeout.Milliseconds(),
		MCP:       opencodeMCPParams(mcpCfg, core.RemoteSurfaceFor(ctx, req.Policy, req.Branch)),
	}

	s, err := e.stream(ctx, member, req.SessionID, "", params, out)
	if err != nil {
		return domain.ChatResult{}, err
	}

	resp, err := e.finish(ctx, req.SessionID, s)
	return domain.ChatResult{
		Response:     resp,
		CLISessionID: s.out.SessionID,
		Resumed:      resume != "",
	}, err
}

// remoteSession mirrors core.Session but for a call with no local process:
// no WaitErr, no InvocationModel worth keeping separate from Out.Model.
type remoteSession struct {
	out        outcome
	stderrTail string
	parseErr   error
	timedOut   bool
}

func (e *RemoteExecutor) stream(parent context.Context, member, label, resumeKey string, params opencodeRunParams, chatOut port.ChatStream) (remoteSession, error) {
	runCtx, cancel := context.WithTimeout(parent, e.runTimeout)
	defer cancel()

	trace := core.NewTrace(parent, label, "opencode_session", recordedElsewhere, ledgerToolName)
	sink := core.NewStreamingSink(trace, chatOut)

	lines, feed := io.Pipe()
	parsed := make(chan struct{})
	var (
		out      outcome
		parseErr error
	)
	go func() {
		defer close(parsed)
		out, parseErr = parseStream(lines, sink)
	}()

	stderr := core.NewTailWriter(core.StderrTailMax)
	writeErr := error(nil)
	_, callErr := e.tr.Do(runCtx, member, port.RunnerCall{
		Method:    "opencode.run",
		Params:    params,
		ResumeKey: resumeKey,
		OnEvent:   registry.ToolUsageFromContext(runCtx).RecordSurfaceCall,
		OnOutput: func(stream, data string) {
			if stream == "stderr" {
				_, _ = stderr.Write([]byte(data + "\n"))
				return
			}
			if writeErr != nil {
				return
			}
			if _, err := feed.Write([]byte(data + "\n")); err != nil {
				writeErr = err
			}
		},
	})
	_ = feed.Close()
	<-parsed

	if callErr != nil {
		return remoteSession{}, e.callError(runCtx, parent, label, member, callErr, stderr.String())
	}

	timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded) && parent.Err() == nil
	if parseErr == nil {
		parseErr = writeErr
	}
	return remoteSession{
		out:        out,
		stderrTail: stderr.String(),
		parseErr:   parseErr,
		timedOut:   timedOut,
	}, nil
}

func (e *RemoteExecutor) callError(runCtx, parent context.Context, label, member string, err error, stderrTail string) error {
	if block, ok := domain.RunnerBlockOf(err); ok {
		return block
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("opencode on the assignee's computer did not finish within %s and was stopped: %s",
			e.runTimeout, domain.TruncateHead(strings.TrimSpace(stderrTail), 500))
	}
	log.Warn().Err(err).Str("label", label).Str("member", member).
		Msg("opencode.run on the assignee's computer did not complete")
	return fmt.Errorf("the opencode session on the assignee's computer did not complete: %w%s", err, stderrNoteRemote(stderrTail))
}

func stderrNoteRemote(tail string) string {
	tail = strings.TrimSpace(tail)
	if tail == "" {
		return ""
	}
	return " — " + domain.TruncateHead(tail, 500)
}

// finish mirrors Executor.finish exactly, minus the two waitErr checks that
// have no remote equivalent: a killed or non-zero process here surfaces as
// callError's own failure before finish is ever reached.
func (e *RemoteExecutor) finish(ctx context.Context, label string, s remoteSession) (domain.AgentResponse, error) {
	out := s.out
	usageapp.TokenUsageFromContext(ctx).Add(out.Usage)
	e.usage.Record(ctx, domain.LLMUsageRecord{
		Kind:             domain.LLMUsageKindCLI,
		Provider:         string(domain.LLMProviderOpencode),
		Model:            out.Model,
		PromptTokens:     out.Usage.PromptTokens,
		CompletionTokens: out.Usage.CompletionTokens,
		CacheReadTokens:  out.Usage.CacheReadTokens,
		CacheWriteTokens: out.Usage.CacheWriteTokens,
	})

	if s.timedOut {
		return domain.AgentResponse{}, fmt.Errorf("opencode on the assignee's computer did not finish within %s and was stopped: %s",
			e.runTimeout, domain.TruncateHead(strings.TrimSpace(s.stderrTail), 500))
	}
	if s.parseErr != nil {
		return domain.AgentResponse{}, s.parseErr
	}
	if !out.SawResult {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return domain.AgentResponse{}, ctxErr
		}
		if strings.TrimSpace(out.Text) == "" {
			return domain.AgentResponse{}, fmt.Errorf("opencode on the assignee's computer ended without a result: %s",
				domain.TruncateHead(strings.TrimSpace(s.stderrTail), 500))
		}
	}
	if out.IsError {
		return domain.AgentResponse{}, fmt.Errorf("opencode on the assignee's computer failed (%s): %s",
			out.Status, domain.TruncateHead(core.FirstNonEmpty(out.Text, strings.TrimSpace(s.stderrTail)), 1000))
	}
	if strings.TrimSpace(out.Text) == "" {
		return domain.AgentResponse{}, errors.New("opencode on the assignee's computer finished without producing any answer")
	}
	return domain.AgentResponse{
		Message: domain.Message{Role: domain.RoleAssistant, Content: out.Text},
		Usage:   out.Usage,
	}, nil
}

func (e *RemoteExecutor) acquire(ctx context.Context, member string) (func(), error) {
	if release, handled, err := e.acquireShared(ctx, member); handled {
		return release, err
	}
	return func() {}, nil
}
