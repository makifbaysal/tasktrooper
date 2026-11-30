// Package executorremote runs an API-key agent's board run or chat turn on a
// member's own computer — through the control plane's runner tunnel to the
// runner there, which forwards `agent.run` to its local executor — and
// serves one-shot model calls the same way (`llm.complete`, see OneShot).
// Only the board runs an executor carries out use it here: the
// provider keys live on that computer and never on this server.
//
// The pod builds the request (system prompt, resolved tool policy, the
// coordination MCP endpoint and a per-run token) and consumes the run's
// stream into the same places a local run writes to: activity steps, the
// usage meter, the run's tool-usage ledger and the chat stream. The board
// cannot tell where the loop ran.
package executorremote

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/core"
	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	usageapp "github.com/makifbaysal/tasktrooper/server/internal/application/usage"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

const (
	methodAgentRun    = "agent.run"
	methodLLMComplete = "llm.complete"

	kindBoard = "board"
	kindChat  = "chat"

	mcpServerName = "tasktrooper"
)

const (
	DefaultRunTimeout = 60 * time.Minute
	DefaultSlotWait   = 2 * time.Minute
)

// AgentLookup names the agent a run is for; the executor logs and labels
// the run by it. Optional.
type AgentLookup interface {
	GetAgent(ctx context.Context, id uuid.UUID) (domain.Agent, error)
}

type Config struct {
	SharedSlots port.MemberSlots
	// RunTimeout bounds one run end to end and travels as timeout_ms, so a
	// wedged run stops on the member's computer too.
	RunTimeout time.Duration
	// MCPProvider mints the run's public coordination endpoint and token,
	// the same provider the remote CLI executors use (Run.Remote, a TTL).
	MCPProvider core.MCPProvider
	Usage       *usageapp.Meter
	Agents      AgentLookup
	// Toolchains reads the checkout's toolchain pins on the member's computer
	// for a chat turn, which carries no env of its own. Nil sends none.
	Toolchains port.RemoteToolchainDetector
}

type Executor struct {
	tr         port.RunnerTransport
	mcp        core.MCPProvider
	usage      *usageapp.Meter
	agents     AgentLookup
	toolchains port.RemoteToolchainDetector
	runTimeout time.Duration
	slotWait   time.Duration
	shared     port.MemberSlots

	newRunID func() string
}

var (
	_ port.TaskExecutor = (*Executor)(nil)
	_ port.ChatExecutor = (*Executor)(nil)
)

// New returns nil when there is no runner tunnel to reach a member's
// computer through, so a build without one registers nothing.
func New(tr port.RunnerTransport, cfg Config) *Executor {
	if tr == nil || !tr.Configured() {
		return nil
	}
	runTimeout := cfg.RunTimeout
	if runTimeout <= 0 {
		runTimeout = DefaultRunTimeout
	}
	return &Executor{
		tr:         tr,
		mcp:        cfg.MCPProvider,
		usage:      cfg.Usage,
		agents:     cfg.Agents,
		toolchains: cfg.Toolchains,
		runTimeout: runTimeout,
		slotWait:   DefaultSlotWait,
		shared:     cfg.SharedSlots,
		newRunID:   uuid.NewString,
	}
}

func (e *Executor) Supports(provider domain.LLMProviderType) bool {
	return e != nil && domain.ExecutorRouted(provider)
}

func (e *Executor) Execute(ctx context.Context, req domain.TaskExecution) (_ domain.AgentResponse, err error) {
	if e == nil {
		return domain.AgentResponse{}, errors.New("no runner tunnel is configured, so there is no computer to run this agent on")
	}
	member := runMember(ctx, req.MemberUID)
	if member == "" {
		return domain.AgentResponse{}, domain.UnassignedRunError(req.TaskKey)
	}
	release, err := e.acquire(ctx, member)
	if err != nil {
		return domain.AgentResponse{}, err
	}
	defer release()

	mcpCfg, releaseMCP, err := core.ResolveMCP(ctx, e.mcp, core.MCPConfig{}, core.MCPRun{Policy: req.Policy, Label: req.TaskKey, Member: member})
	defer core.ReleaseUnlessDetached(releaseMCP, &err)
	if err != nil {
		return domain.AgentResponse{}, err
	}
	params := e.params(ctx, runInput{
		kind:     kindBoard,
		label:    req.TaskKey,
		history:  req.History,
		provider: req.Provider,
		model:    req.Model,
		policy:   req.Policy,
		maxTurns: req.MaxTurns,
		effort:   req.Effort,
		workDir:  req.WorkDir,
		branch:   req.Branch,
		pushedBy: req.PlatformBranch,
		env:      req.Env,
	}, mcpCfg)
	return e.run(ctx, member, req.ResumeKey, params, mcpCfg, port.ChatStream{})
}

func (e *Executor) ExecuteChat(ctx context.Context, req domain.ChatExecution, out port.ChatStream) (domain.ChatResult, error) {
	if e == nil {
		return domain.ChatResult{}, errors.New("no runner tunnel is configured, so there is no computer to run this chat on")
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

	mcpCfg, releaseMCP, err := core.ResolveMCP(ctx, e.mcp, core.MCPConfig{}, core.MCPRun{Policy: req.Policy, Label: req.SessionID, Member: member})
	defer releaseMCP()
	if err != nil {
		return domain.ChatResult{}, err
	}
	params := e.params(ctx, runInput{
		kind:     kindChat,
		label:    req.SessionID,
		history:  req.History,
		provider: req.Provider,
		model:    req.Model,
		policy:   req.Policy,
		workDir:  req.WorkDir,
		branch:   req.Branch,
		env:      e.chatEnv(ctx, member, req),
	}, mcpCfg)
	resp, err := e.run(ctx, member, "", params, mcpCfg, out)
	return domain.ChatResult{Response: resp}, err
}

// chatEnv is what a board run gets from the board: the checkout's toolchain
// pins, read where the checkout lives. A failure leaves the member's own
// defaults, which is where chat turns ran before.
func (e *Executor) chatEnv(ctx context.Context, member string, req domain.ChatExecution) map[string]string {
	if e.toolchains == nil || !e.toolchains.Available() {
		return nil
	}
	workspace := remoteWorkspace(req.WorkDir, req.SessionID)
	if workspace == "" {
		return nil
	}
	env, err := e.toolchains.Detect(ctx, member, workspace)
	if err != nil {
		log.Warn().Err(err).Str("member", member).Str("workspace", workspace).
			Msg("executor chat: toolchain pins could not be read; the turn runs on the computer's defaults")
		return nil
	}
	return env
}

type runInput struct {
	kind     string
	label    string
	history  []domain.Message
	provider domain.LLMProviderType
	model    string
	policy   domain.ToolPolicy
	maxTurns int
	effort   string
	workDir  string
	branch   string
	// pushedBy is TaskExecution.PlatformBranch; a chat has none.
	pushedBy string
	env      map[string]string
}

// params builds agent.run's request. The history is the one the in-process
// loop would have been handed — the agent's system prompt first, then every
// other block and the conversation — so the executor rebuilds exactly that
// message list: agent.system_prompt, then messages.
func (e *Executor) params(ctx context.Context, in runInput, mcpCfg core.MCPConfig) agentRunParams {
	systemPrompt, messages := splitSystemPrompt(in.history)
	workspace := remoteWorkspace(in.workDir, in.label)
	if workspace != "" && strings.TrimSpace(in.branch) != "" {
		systemPrompt = core.WithRemoteWorkspaceNote(systemPrompt, in.branch, in.pushedBy)
	}
	return agentRunParams{
		RunID: e.newRunID(),
		Kind:  in.kind,
		Agent: agentSpec{
			Name:         e.agentName(ctx, in.label),
			SystemPrompt: systemPrompt,
			ProviderID:   domain.ExecutorProviderID(in.provider),
			Model:        strings.TrimSpace(in.model),
			ToolPolicy:   in.policy,
			MaxTurns:     in.maxTurns,
			Effort:       strings.TrimSpace(in.effort),
		},
		Messages:  messages,
		Workspace: workspace,
		MCP:       mcpEndpointOf(mcpCfg),
		Index:     indexOf(ctx, in.branch),
		Env:       in.env,
		TimeoutMS: e.runTimeout.Milliseconds(),
	}
}

// runMember is whose computer a run goes to: the member the board resolved
// (assignee, agent owner, sole member) or a follow-up round inherited, else
// the person whose request started it — an orchestrator subtask of a chat
// runs on the computer of whoever is chatting.
func runMember(ctx context.Context, addressed string) string {
	if member := strings.TrimSpace(addressed); member != "" {
		return member
	}
	return strings.TrimSpace(registry.ActorUserIDFromContext(ctx))
}

func splitSystemPrompt(history []domain.Message) (string, []domain.Message) {
	if len(history) > 0 && history[0].Role == domain.RoleSystem {
		return history[0].Content, history[1:]
	}
	return "", history
}

// remoteWorkspace keeps only a path relative to the member's workspace root:
// an absolute one is this pod's own checkout, which does not exist over
// there, and the runner refuses anything that leaves its root.
func remoteWorkspace(workDir, label string) string {
	workDir = strings.TrimSpace(workDir)
	if workDir == "" {
		return ""
	}
	clean := path.Clean(strings.ReplaceAll(workDir, "\\", "/"))
	if path.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		log.Warn().Str("label", label).Str("work_dir", workDir).
			Msg("executor run: the workspace is not one on the member's computer; the run gets no file tools")
		return ""
	}
	return clean
}

func mcpEndpointOf(cfg core.MCPConfig) *mcpEndpoint {
	if !cfg.Set() {
		return nil
	}
	return &mcpEndpoint{URL: cfg.URL, Token: cfg.Token, ServerName: mcpServerName}
}

// indexOf names the code index the executor should search for this run, in
// place of the context this pod used to inject from its own index.
func indexOf(ctx context.Context, branch string) *indexSpec {
	repo := registry.RepositoryIDFromContext(ctx)
	if repo == uuid.Nil {
		return nil
	}
	if branch == "" {
		branch = registry.BranchFromContext(ctx)
	}
	return &indexSpec{RepoKey: repo.String(), Branch: branch}
}

func (e *Executor) agentName(ctx context.Context, fallback string) string {
	if e.agents != nil {
		if id := registry.AgentIDFromContext(ctx); id != uuid.Nil {
			if agentRec, err := e.agents.GetAgent(ctx, id); err == nil && strings.TrimSpace(agentRec.Name) != "" {
				return agentRec.Name
			}
		}
	}
	return fallback
}

// run makes one agent.run call and turns its stream into the response the
// in-process loop would have returned.
func (e *Executor) run(parent context.Context, member, resumeKey string, params agentRunParams, mcpCfg core.MCPConfig, out port.ChatStream) (domain.AgentResponse, error) {
	runCtx, cancel := context.WithTimeout(parent, e.runTimeout)
	defer cancel()

	state := newRunState(parent, e.usage, out, params, mcpCfg.Tools)
	raw, err := e.tr.Do(runCtx, member, port.RunnerCall{
		Method:    methodAgentRun,
		Params:    params,
		OnEvent:   state.onEvent,
		ResumeKey: resumeKey,
		// A resumed run's usage and steps up to the drop were recorded by the
		// dispatch that read them; its done carries the run's totals.
		ResumeAfterRead: true,
	})
	state.flushPending()
	if err != nil {
		return domain.AgentResponse{}, e.callError(runCtx, parent, member, params, state, err)
	}
	result, err := decodeResult(raw)
	if err != nil {
		return domain.AgentResponse{}, err
	}
	state.reconcile(result.runSummary)
	resp := domain.AgentResponse{
		Message:       domain.Message{Role: domain.RoleAssistant, Content: result.FinalText},
		Usage:         result.Usage.domain(),
		StopReason:    domain.NormalizeStopReason(result.StopReason),
		Clarification: result.Clarification,
		ResourceBlock: result.ResourceBlock,
	}
	if resp.Clarification == nil {
		resp.Clarification = domain.ClarificationSinkFrom(parent).Request()
	}
	return resp, nil
}

func (e *Executor) acquire(ctx context.Context, member string) (func(), error) {
	if e.shared == nil {
		return func() {}, nil
	}
	release, handled, err := e.shared.Acquire(ctx, member, e.slotWait)
	if errors.Is(err, port.ErrMemberSlotsFull) {
		return nil, fmt.Errorf("the member's computer is busy: no executor slot came free within %s (their own concurrency limit, set in Settings)", e.slotWait)
	}
	if !handled {
		return func() {}, nil
	}
	return release, err
}
