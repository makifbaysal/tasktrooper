package claudecode

import (
	"context"
	"encoding/json"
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

// RemoteExecutor runs a board task or a chat turn in a headless Claude Code
// session on the ASSIGNEE'S MAC, through the control plane's runner tunnel.
// Only the executor's board runs use it here.
//
// It is the same provider as Executor and produces the same
// domain.AgentResponse; what changes is where the process runs. A server
// has neither of the two things a session needs — the working copy (a
// member's home-directory checkout) nor the Claude subscription (that
// member's own login) — so the session runs on their Mac and this type is the
// board's only handle on it.
//
// # What is reused unchanged
//
// The Mac spawns exactly what Executor spawns (`claude --print
// --output-format stream-json --verbose`) and forwards its stdout line by
// line as `output` events over the tunnel, so parseStream, initGuard,
// sessionFinisher, resumeRefused and the quota detector all apply verbatim —
// the board cannot tell where the session ran.
//
// # What is different
//
//  1. Concurrency is PER MEMBER, not process-wide: each Mac holds one
//     subscription, but every member has their own, so a global cap would let
//     one busy person throttle everyone else's Macs.
//  2. The MCP endpoint is the deployment's PUBLIC, gateway-fronted
//     `/api/mcp?t=<tenant>` — a laptop on a home network cannot resolve a pod
//     address — with a per-run token this process still mints and revokes,
//     just accepted from a non-loopback caller (see adapter/mcpserver).
//  3. `req.Env` (the Mac's own toolchain.detect answer) and
//     domain.NativeToolsForPolicy travel as claude.run parameters instead of
//     process env/argv; `--setting-sources project,local` is pinned by the
//     runner unconditionally rather than by this process.
type RemoteExecutor struct {
	tr port.RunnerTransport

	mcpProvider MCPProvider

	maxTurns   int
	runTimeout time.Duration
	slotWait   time.Duration
	shared     port.MemberSlots

	usage *usageapp.Meter

	now func() time.Time
}

var (
	_ port.TaskExecutor = (*RemoteExecutor)(nil)
	_ port.ChatExecutor = (*RemoteExecutor)(nil)
)

// DefaultRemoteSlotWait bounds how long a run queues for a member's slot.
const DefaultRemoteSlotWait = 2 * time.Minute

// RemoteConfig is the knobs that still mean something once the process is
// somebody else's Mac.
type RemoteConfig struct {
	SharedSlots port.MemberSlots
	// MaxTurns <= 0 uses the same default the local executor uses.
	MaxTurns int
	// RunTimeout bounds one session end to end, passed to the Mac as
	// timeout_ms too so a wedged session dies on the laptop instead of only
	// being abandoned by this pod.
	RunTimeout time.Duration
	// MCPProvider mints the run's public endpoint and credential. Nil leaves
	// a remote session on the CLI's native tools only.
	MCPProvider MCPProvider
	Usage       *usageapp.Meter
}

// NewRemote returns nil when there is no control plane to forward through,
// so the local edition (and a server with no control plane)
// registers nothing.
func NewRemote(tr port.RunnerTransport, cfg RemoteConfig) *RemoteExecutor {
	if tr == nil || !tr.Configured() {
		return nil
	}
	maxTurns := cfg.MaxTurns
	if maxTurns <= 0 {
		maxTurns = DefaultMaxTurns
	}
	runTimeout := cfg.RunTimeout
	if runTimeout <= 0 {
		runTimeout = DefaultRunTimeout
	}
	return &RemoteExecutor{
		tr:          tr,
		mcpProvider: cfg.MCPProvider,
		maxTurns:    maxTurns,
		runTimeout:  runTimeout,
		slotWait:    DefaultRemoteSlotWait,
		shared:      cfg.SharedSlots,
		usage:       cfg.Usage,
		now:         time.Now,
	}
}

func (e *RemoteExecutor) Supports(provider domain.LLMProviderType) bool {
	return e != nil && provider == domain.LLMProviderClaudeCode
}

// claudeRunParams is the runner's claude.run request — the runner's own
// shape, not a translation of Executor.invocation: the far side validates
// every field against its own grammar, so a field this side invented would
// simply be dropped.
type claudeRunParams struct {
	Workspace      string            `json:"workspace"`
	Prompt         string            `json:"prompt"`
	Model          string            `json:"model,omitempty"`
	PermissionMode string            `json:"permission_mode,omitempty"`
	MaxTurns       int               `json:"max_turns,omitempty"`
	Resume         string            `json:"resume,omitempty"`
	TimeoutMS      int64             `json:"timeout_ms,omitempty"`
	Tools          []string          `json:"tools,omitempty"`
	Effort         string            `json:"effort,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	MCP            *claudeRunMCP     `json:"mcp,omitempty"`
}

type claudeRunMCP struct {
	URL        string `json:"url"`
	Token      string `json:"token"`
	ServerName string `json:"server_name"`
	core.RemoteSurface
}

// permissionModeUnattended is the CLI mode an unattended board run needs —
// bypassPermissions, the wire equivalent of --dangerously-skip-permissions.
const permissionModeUnattended = "bypassPermissions"

func (e *RemoteExecutor) Execute(ctx context.Context, req domain.TaskExecution) (_ domain.AgentResponse, err error) {
	if e == nil {
		return domain.AgentResponse{}, errors.New("no control plane is configured, so there is no computer to run this on")
	}
	if req.Files.Limited() {
		if req.Files == domain.FilesNone {
			return e.answer(ctx, req)
		}
		// The run was prepared for a directory on this server's disk, and the
		// member's runner is not told its limits.
		return domain.AgentResponse{}, domain.ErrHostExecutedProvider(req.Provider)
	}
	member := strings.TrimSpace(req.MemberUID)
	if member == "" {
		return domain.AgentResponse{}, domain.UnassignedRunError(req.TaskKey)
	}
	if strings.TrimSpace(req.WorkDir) == "" {
		return domain.AgentResponse{}, errors.New("claude code executor: no task workspace to run in")
	}

	release, err := e.acquire(ctx, member)
	if err != nil {
		return domain.AgentResponse{}, err
	}
	defer release()

	// RequiresTools is deliberately false here, unlike the local executor:
	// the only reason a remote run gets no endpoint is server.public_base_url
	// not being set, a static configuration fact rather than a transient
	// "listener not bound yet" — failing every remote run on it would be
	// worse than the capability gap it reports. Said once, loudly, at boot.
	mcpCfg, releaseMCP, err := core.ResolveMCP(ctx, e.mcpProvider, core.MCPConfig{}, core.MCPRun{
		Policy:       req.Policy,
		Label:        req.TaskKey,
		SkillsOnDisk: req.SkillsOnDisk,
		Member:       member,
	})
	defer core.ReleaseUnlessDetached(releaseMCP, &err)
	if err != nil {
		return domain.AgentResponse{}, err
	}

	s, err := e.stream(ctx, member, req.TaskKey, req.ResumeKey, e.params(req, mcpCfg, core.RemoteSurfaceFor(ctx, req.Policy, req.Branch)), port.ChatStream{})
	if err != nil {
		return domain.AgentResponse{}, err
	}
	return sessionFinisher{runTimeout: e.runTimeout, maxTurns: e.maxTurns, now: e.now, usage: e.usage}.
		finish(ctx, req.TaskKey, s)
}

// stream runs one claude.run call and reassembles the session from it — the
// remote counterpart of Executor.spawn.
func (e *RemoteExecutor) stream(
	parent context.Context,
	member, label, resumeKey string,
	params claudeRunParams,
	chatOut port.ChatStream,
) (session, error) {
	runCtx, cancelRun := context.WithTimeout(parent, e.runTimeout)
	defer cancelRun()

	trace := core.NewTrace(parent, label, "claude_code_session", recordedElsewhere, ledgerToolName)
	guard := &initGuard{
		sink:    newStreamingSink(trace, chatOut),
		label:   label,
		require: params.MCP != nil,
		cancel:  cancelRun,
	}

	lines, feed := io.Pipe()
	parsed := make(chan struct{})
	var (
		out      outcome
		parseErr error
	)
	go func() {
		defer close(parsed)
		out, parseErr = parseStream(lines, guard)
	}()

	stderr := core.NewTailWriter(core.StderrTailMax)
	writeErr := error(nil)
	_, callErr := e.tr.Do(runCtx, member, port.RunnerCall{
		Method:    "claude.run",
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

	if callErr != nil && guard.fault == nil {
		return session{}, e.callError(runCtx, parent, label, member, callErr, stderr.String())
	}

	timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded) && parent.Err() == nil
	if parseErr == nil {
		parseErr = writeErr
	}
	return session{
		out:        out,
		trace:      trace,
		stderrTail: stderr.String(),
		parseErr:   parseErr,
		timedOut:   timedOut,
		initFault:  guard.fault,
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
		return fmt.Errorf("claude code on the assignee's computer did not finish within %s and was stopped: %s",
			e.runTimeout, domain.TruncateHead(strings.TrimSpace(stderrTail), 500))
	}
	log.Warn().Err(err).Str("label", label).Str("member", member).
		Msg("claude.run on the assignee's computer did not complete")
	return fmt.Errorf("the claude code session on the assignee's computer did not complete: %w%s", err, stderrNote(stderrTail))
}

func stderrNote(tail string) string {
	tail = strings.TrimSpace(tail)
	if tail == "" {
		return ""
	}
	return " — " + domain.TruncateHead(tail, 500)
}

func (e *RemoteExecutor) params(req domain.TaskExecution, mcpCfg core.MCPConfig, surface core.RemoteSurface) claudeRunParams {
	systemPrompt, prompt := flattenHistory(req.History)
	resume := strings.TrimSpace(req.ResumeSessionID)
	if resume != "" {
		systemPrompt = ""
		prompt = continuePrompt(req)
	}
	systemPrompt = withToolManifest(systemPrompt, mcpCfg.Tools)
	systemPrompt = core.WithRemoteWorkspaceNote(systemPrompt, req.Branch, req.PlatformBranch)
	maxTurns := req.MaxTurns
	if maxTurns <= 0 {
		maxTurns = e.maxTurns
	}
	sessionEnv, refusedEnv := core.RemoteSessionEnv(req.Env)
	if len(refusedEnv) > 0 {
		log.Warn().Strs("names", refusedEnv).Str("task", req.TaskKey).
			Msg("claude code (remote): dropped session environment outside the allowlist")
	}
	return claudeRunParams{
		Workspace:      req.WorkDir,
		Prompt:         joinPrompt(systemPrompt, prompt),
		Model:          strings.TrimSpace(req.Model),
		PermissionMode: permissionModeUnattended,
		MaxTurns:       maxTurns,
		Resume:         resume,
		TimeoutMS:      e.runTimeout.Milliseconds(),
		Tools:          domain.NativeToolsForPolicy(req.Policy),
		Effort:         strings.TrimSpace(req.Effort),
		Env:            sessionEnv,
		MCP:            mcpParams(mcpCfg, surface),
	}
}

func mcpParams(cfg core.MCPConfig, surface core.RemoteSurface) *claudeRunMCP {
	if !cfg.Set() {
		return nil
	}
	return &claudeRunMCP{URL: cfg.URL, Token: cfg.Token, ServerName: mcpServerName, RemoteSurface: surface}
}

func joinPrompt(systemPrompt, prompt string) string {
	systemPrompt = strings.TrimSpace(systemPrompt)
	prompt = strings.TrimSpace(prompt)
	switch {
	case systemPrompt == "":
		return prompt
	case prompt == "":
		return systemPrompt
	default:
		return systemPrompt + "\n\n" + prompt
	}
}

// acquire takes one of this MEMBER's places under their own limit, waiting
// until one frees, until slotWait passes, or until ctx ends. Keyed by member:
// two people's laptops are two subscriptions, and making them queue against
// each other would idle one machine to protect the other. Without the shared
// count (no database, or it cannot be read) the session runs without a place.
func (e *RemoteExecutor) acquire(ctx context.Context, member string) (func(), error) {
	if release, handled, err := e.acquireShared(ctx, member); handled {
		return release, err
	}
	return func() {}, nil
}

// ExecuteChat runs one chat turn on the assignee's computer.
func (e *RemoteExecutor) ExecuteChat(ctx context.Context, req domain.ChatExecution, out port.ChatStream) (domain.ChatResult, error) {
	if e == nil {
		return domain.ChatResult{}, errors.New("claude code executor is not configured")
	}
	if strings.TrimSpace(req.WorkDir) == "" {
		return domain.ChatResult{}, errors.New("claude code executor: no chat workspace to run in")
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
	resumed := resume != ""
	surface := core.RemoteSurfaceFor(ctx, req.Policy, req.Branch)
	s, err := e.stream(ctx, member, req.SessionID, "", e.chatParams(req, resume, mcpCfg, surface), out)
	if err != nil {
		return domain.ChatResult{}, err
	}

	if resumed && resumeRefused(s) {
		log.Info().
			Str("session_id", req.SessionID).
			Str("cli_session_id", req.ResumeSessionID).
			Msg("claude code on the assignee's computer could not resume this chat's cli session; starting a fresh one from the stored history")
		out.SegmentBreak()
		if s, err = e.stream(ctx, member, req.SessionID, "", e.chatParams(req, "", mcpCfg, surface), out); err != nil {
			return domain.ChatResult{}, err
		}
		resumed = false
	}

	resp, err := sessionFinisher{runTimeout: e.runTimeout, maxTurns: e.maxTurns, now: e.now, usage: e.usage}.finish(ctx, req.SessionID, s)
	return domain.ChatResult{
		Response:     resp,
		CLISessionID: s.sessionID(),
		Resumed:      resumed,
	}, err
}

func (e *RemoteExecutor) chatParams(req domain.ChatExecution, resume string, mcpCfg core.MCPConfig, surface core.RemoteSurface) claudeRunParams {
	systemPrompt, prompt := flattenHistory(req.History)
	if resume != "" {
		systemPrompt = ""
		prompt = strings.TrimSpace(req.Prompt)
		if prompt == "" {
			_, prompt = flattenHistory(req.History)
		}
	}
	systemPrompt = withToolManifest(systemPrompt, mcpCfg.Tools)
	systemPrompt = core.WithRemoteWorkspaceNote(systemPrompt, req.Branch, "")
	return claudeRunParams{
		Workspace:      req.WorkDir,
		Prompt:         joinPrompt(systemPrompt, prompt),
		Model:          strings.TrimSpace(req.Model),
		PermissionMode: permissionModeUnattended,
		MaxTurns:       e.maxTurns,
		Resume:         resume,
		TimeoutMS:      e.runTimeout.Milliseconds(),
		Tools:          domain.NativeToolsForPolicy(req.Policy),
		MCP:            mcpParams(mcpCfg, surface),
	}
}

const (
	// answerWorkspace exists because the runner wants a directory; a session
	// without native tools runs in an empty one of its own instead.
	answerWorkspace = "session-answers"
	// answerTool is no tool. A policy that names only mcp__ tools makes the
	// runner start the session with no built-in tool, no settings and an
	// environment of only what the CLI needs, and no MCP server is sent.
	answerTool = "mcp__tasktrooper__none"
)

// answer is a FilesNone run: one prompt to one answer on the member's
// computer, reaching nothing of that computer.
func (e *RemoteExecutor) answer(ctx context.Context, req domain.TaskExecution) (domain.AgentResponse, error) {
	member := strings.TrimSpace(req.MemberUID)
	if member == "" {
		return domain.AgentResponse{}, domain.ErrHostExecutedProvider(req.Provider)
	}
	release, err := e.acquire(ctx, member)
	if err != nil {
		return domain.AgentResponse{}, err
	}
	defer release()
	raw, err := e.tr.Do(ctx, member, port.RunnerCall{Method: "workspace.ensure", Params: map[string]string{"dir": answerWorkspace}})
	if err != nil {
		return domain.AgentResponse{}, err
	}
	// The runner chooses where the directory goes (under agents/), so the run
	// names the path it answered with, not the one asked for.
	var ensured struct {
		Rel string `json:"rel"`
	}
	if err := json.Unmarshal(raw, &ensured); err != nil {
		return domain.AgentResponse{}, fmt.Errorf("workspace.ensure returned something this build cannot read: %w", err)
	}
	if strings.TrimSpace(ensured.Rel) == "" {
		return domain.AgentResponse{}, errors.New("workspace.ensure did not say where the directory landed")
	}
	systemPrompt, prompt := flattenHistory(req.History)
	maxTurns := req.MaxTurns
	if maxTurns <= 0 {
		maxTurns = e.maxTurns
	}
	s, err := e.stream(ctx, member, req.TaskKey, "", claudeRunParams{
		Workspace: ensured.Rel,
		Prompt:    joinPrompt(systemPrompt, prompt),
		Model:     strings.TrimSpace(req.Model),
		MaxTurns:  maxTurns,
		TimeoutMS: e.runTimeout.Milliseconds(),
		Tools:     []string{answerTool},
		Effort:    strings.TrimSpace(req.Effort),
	}, port.ChatStream{})
	if err != nil {
		return domain.AgentResponse{}, err
	}
	return sessionFinisher{runTimeout: e.runTimeout, maxTurns: maxTurns, now: e.now, usage: e.usage}.finish(ctx, req.TaskKey, s)
}
