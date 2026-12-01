package boardruns

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"

	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/antigravity"
	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/claudecode"
	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/cursor"
	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/opencode"
	"github.com/makifbaysal/tasktrooper/server/internal/adapter/executorremote"
	"github.com/makifbaysal/tasktrooper/server/internal/adapter/runner"
	"github.com/makifbaysal/tasktrooper/server/internal/application/agent"
	"github.com/makifbaysal/tasktrooper/server/internal/application/board"
	appcontext "github.com/makifbaysal/tasktrooper/server/internal/application/context"
	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
	"github.com/makifbaysal/tasktrooper/server/internal/application/prompt"
	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	usageapp "github.com/makifbaysal/tasktrooper/server/internal/application/usage"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

const (
	// tokenFresh is how long a clone and push credential is used without
	// asking; the cloud's live for an hour.
	tokenFresh = 50 * time.Minute
	// endFresh is how old an answer may be when a session ends.
	endFresh    = 5 * time.Second
	usageSettle = 250 * time.Millisecond
	maxUsage    = 2000
	maxContent  = 512 << 10
)

var errClosing = errors.New("the app is closing")

// session is one claimed run while it is carried out, standing in for every
// service the board's Runner reaches on a server.
type session struct {
	svc   *Service
	run   *localRun
	claim localrun.Claim
	b     board.LocalBundle

	mu        sync.Mutex
	snap      board.LocalSnapshot
	snapAt    time.Time
	claimedAt time.Time
	token     string
	tokenAt   time.Time
	result    *domain.TaskAgentRun
	ctx       context.Context // the run's own, which ends with it
	unmade    error           // what kept a hand-off from being answered
	usage     []domain.LLMUsageRecord
	ledger    *registry.ToolUsage
	asked     *domain.ClarificationSink
	// held is the reads the cloud keeps current with every answer; reads are
	// the run's other ones, until it writes.
	held  map[string]localrun.Read
	reads map[string]cachedRead
	// hub is nil for a repository that is not on GitHub.
	hub      *gitHub
	pipeline pipelineRead
	gen      int                 // of the run's writes
	phones   []port.ToolExecutor // the run's device tools, on this computer

	phone      sync.Mutex
	opening    string // the app a launch is about; under phone
	opened     struct{ app, lease string }
	devicesOff bool // the person has not allowed them
}

func newSession(s *Service, run *localRun, claim localrun.Claim) *session {
	now := time.Now()
	var b board.LocalBundle
	if claim.Bundle != nil {
		b = *claim.Bundle
	}
	ses := &session{
		svc: s, run: run, claim: claim, b: b,
		snap: b.Snapshot, claimedAt: now, token: claim.GitHubToken, tokenAt: now,
		held: map[string]localrun.Read{}, reads: map[string]cachedRead{},
	}
	ses.keepReads(claim.Reads)
	ses.hub = newGitHub(ses)
	return ses
}

// carryOut runs the job and answers how it ended; nil when it did not end.
func (s *session) carryOut(ctx context.Context) *localrun.FinishRequest {
	client := s.svc.cfg.Runner
	client.SetGitHubTokenSource(s.svc.gitHubToken)
	ctx = withSession(ctx, s)
	s.svc.activity.begin(s.run.held.Offer.RunID, s.secrets)
	s.svc.devices.start(ctx)
	s.phones = s.deviceTools(ctx)
	// At once when the run is stopped or the app closes: its CLI may take a
	// while to end.
	s.svc.wg.Add(1)
	ended := context.AfterFunc(ctx, func() {
		defer s.svc.wg.Done()
		s.svc.devices.release(s.b.Job.Run.ID)
	})
	defer func() {
		if ended() {
			s.svc.wg.Done()
		}
		s.svc.devices.release(s.b.Job.Run.ID)
	}()

	var ex port.TaskExecutor
	tr := &sessionTransport{RunnerTransport: client, ses: s}
	if s.svc.cfg.Executor != nil {
		ex = s.svc.cfg.Executor(tr, s)
	} else {
		ex = s.executors(tr)
	}
	cfg := s.svc.cfg.Settings
	r := board.NewRunner(board.RunnerDeps{
		AgentLoop: agent.NewHostRouter(ex), Catalog: catalog{b: s.b}, Runs: runStore{s: s},
		Repositories: repositories{s.b.Repository}, LLM: s.svc.cfg.LLM, ActivityStore: s.svc.activity,
		Budget: appcontext.Budget{
			MaxTokens: cfg.Context.MaxTokens, ReserveOutput: cfg.Context.ReserveOutput,
			SummarizeThreshold: cfg.Context.SummarizeThreshold, KeepRecentMessages: cfg.Context.KeepRecentMessages,
		},
		DefaultPolicy: s.b.DefaultPolicy, DefaultLang: s.b.Language,
		VerificationEnabled: s.b.VerifyEnabled, VerifyFixAttempts: s.b.VerifyFixAttempts, TaskTypeModels: s.b.TaskTypeModels,
	})
	r.SetTaskExecutor(ex)
	r.SetRemoteWorkspaces(runner.NewWorkspaces(client))
	r.SetRemoteToolchainDetector(runner.NewToolchains(client))
	r.SetRemoteCheckouts(checkouts{runner.NewCheckouts(client), s})
	r.SetMemberResolution(people{s.b.Member})
	r.SetWorkflows(workflows{wf: s.b.Workflow})
	r.SetRoleResolver(roles{area: s.b.AgentArea})
	r.SetProjectModel(project{s.b.Commands})
	r.SetTaskUpdater(s)
	r.SetTaskBlocker(s)
	r.SetParkJournal(board.ForwardParks(func(ctx context.Context, _ domain.TaskColumn, resource, reason string) {
		if _, err := s.write(ctx, board.LocalWrite{Kind: board.LocalWritePark, Resource: resource, Reason: reason}); err != nil {
			log.Warn().Err(err).Msg("a park could not be recorded on the board")
		}
	}))
	r.SetLocalSession(s)

	job := s.b.Job
	job.Task = s.snap.Task
	// The stage it works in, also when it moved its card already.
	job.Task.Column = s.b.Job.Task.Column
	if err := r.RunLocal(ctx, job); err != nil {
		log.Warn().Err(err).Str("run_id", job.Run.ID.String()).Msg("board run on this computer failed")
	}
	time.Sleep(usageSettle) // the meter records in the background

	return s.ended()
}

// secrets is what the run alone holds, kept out of the steps this computer
// shows of it.
func (s *session) secrets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return []string{s.run.token, s.claim.GitHubToken, s.token}
}

// ended is the run's result; nil when it has none yet.
func (s *session) ended() *localrun.FinishRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A hand-off the closing app cut off is made again when it is back.
	if s.result == nil || s.unmade != nil && s.svc.life.Err() != nil {
		return nil
	}
	run := *s.result
	if s.unmade != nil {
		run.Status = domain.TaskAgentRunStatusFailed
		run.Summary = domain.TruncateHead("The run ended, but the board could not be told: "+s.unmade.Error()+"\n\n"+run.Summary, maxContent)
	}
	return s.finished(run)
}

// finished is run as the cloud is told of it. Under mu.
func (s *session) finished(run domain.TaskAgentRun) *localrun.FinishRequest {
	return &localrun.FinishRequest{
		Usage: slices.Clone(s.usage),
		Result: port.LocalRunResult{
			Status: run.Status, Summary: run.Summary, ErrorPattern: run.ErrorPattern,
			ToolCalls: run.ToolCalls, ToolErrors: run.ToolErrors, LLMCalls: run.LLMCalls,
			PromptTokens: run.PromptTokens, CompletionTokens: run.CompletionTokens,
			CacheReadTokens: run.CacheReadTokens, CacheWriteTokens: run.CacheWriteTokens,
			CLISessionID: run.CLISessionID, CLIProvider: run.CLIProvider,
			WorkspacePath: run.WorkspacePath, QuotaResumeAt: run.QuotaResumeAt,
		},
	}
}

func (s *session) executors(tr port.RunnerTransport) port.TaskExecutor {
	cfg := s.svc.cfg.Settings
	meter := usageapp.NewMeter(usageStore{s: s})
	mux := &hostMux{routed: executorremote.New(tr, executorremote.Config{
		RunTimeout: cfg.ClaudeCode.RunTimeout, MCPProvider: s, Usage: meter, Agents: catalog{b: s.b},
	}), defaultModel: s.claim.DefaultModel, ended: s.afterCLI, cli: map[domain.LLMProviderType]port.TaskExecutor{
		domain.LLMProviderClaudeCode: claudecode.NewRemote(tr, claudecode.RemoteConfig{
			MaxTurns: cfg.ClaudeCode.MaxTurns, RunTimeout: cfg.ClaudeCode.RunTimeout, MCPProvider: s, Usage: meter}),
		domain.LLMProviderAntigravity: antigravity.NewRemote(tr, antigravity.RemoteConfig{
			RunTimeout: cfg.Antigravity.RunTimeout, MCPProvider: s, Usage: meter}),
		domain.LLMProviderCursorAgent: cursor.NewRemote(tr, cursor.RemoteConfig{
			RunTimeout: cfg.CursorAgent.RunTimeout, MCPProvider: s, Usage: meter}),
		domain.LLMProviderOpencode: opencode.NewRemote(tr, opencode.RemoteConfig{
			RunTimeout: cfg.Opencode.RunTimeout, MCPProvider: s, Usage: meter}),
	}}
	return mux
}

// hostMux sends every provider to this computer: the CLIs by name, anything
// else to the executor's own loop.
type hostMux struct {
	cli          map[domain.LLMProviderType]port.TaskExecutor
	routed       port.TaskExecutor
	defaultModel string
	// ended is called when a session is over.
	ended func(context.Context)
}

func (m *hostMux) Supports(domain.LLMProviderType) bool { return true }

func (m *hostMux) Execute(ctx context.Context, req domain.TaskExecution) (domain.AgentResponse, error) {
	if req.Model == "" {
		ctx = usageapp.WithDefaultModel(ctx)
		req.Model = m.defaultModel
	}
	defer m.ended(ctx)
	if ex, ok := m.cli[req.Provider]; ok {
		return ex.Execute(ctx, req)
	}
	return m.routed.Execute(ctx, req)
}

// sessionIDInStream is the CLI's own session id, in the stream every one of
// them prints.
var sessionIDInStream = regexp.MustCompile(`"session_?[iI][dD]"\s*:\s*"([A-Za-z0-9_-]{6,128})"`)

// sessionTransport notes what a restart needs to pick the run up: the session
// the CLI is in, and the call it runs under.
type sessionTransport struct {
	port.RunnerTransport
	ses *session
}

func (t *sessionTransport) Do(ctx context.Context, member string, call port.RunnerCall) (json.RawMessage, error) {
	if inner := call.OnOutput; inner != nil {
		seen := false
		call.OnOutput = func(stream, data string) {
			if !seen {
				if m := sessionIDInStream.FindStringSubmatch(data); m != nil {
					seen = true
					t.ses.note(func(h *heldRun) { h.Session = m[1] })
				}
			}
			inner(stream, data)
		}
	}
	return t.RunnerTransport.Do(ctx, member, call)
}

func (s *session) note(change func(*heldRun)) { s.svc.keep(s.run, change) }

// Ledger is the runner client's record of the calls it made. The last one is
// kept with the run, so a later process can stop it; none is ever attached to
// again, because the tools it was served died with this process.
type Ledger struct{}

func (Ledger) Remember(ctx context.Context, _ string, ref port.RunnerRunRef) error {
	if s := sessionFrom(ctx); s != nil {
		s.note(func(h *heldRun) { h.CallID = ref.CallID })
	}
	return nil
}

func (Ledger) Lookup(context.Context, string) (port.RunnerRunRef, bool, error) {
	return port.RunnerRunRef{}, false, nil
}

func (Ledger) Forget(ctx context.Context, _, callID string) error {
	if s := sessionFrom(ctx); s != nil && s.svc.life.Err() == nil {
		s.note(func(h *heldRun) {
			if h.CallID == callID {
				h.CallID = ""
			}
		})
	}
	return nil
}

type sessionKey struct{}

func withSession(ctx context.Context, s *session) context.Context {
	return context.WithValue(ctx, sessionKey{}, s)
}

func sessionFrom(ctx context.Context) *session {
	s, _ := ctx.Value(sessionKey{}).(*session)
	return s
}

// The cloud's answers.

// seen takes in what a call to the cloud said about the run itself.
func (s *session) seen(err error) error {
	s.svc.left(s.run.held.Offer, err)
	if refusalCode(err) == localrun.CodeGone {
		s.run.stop()
	}
	return err
}

// learn takes in what came along with a call's answer.
func (s *session) learn(snap board.LocalSnapshot, reads []localrun.Read) {
	s.mu.Lock()
	s.snap, s.snapAt = snap, time.Now()
	s.keepReads(reads)
	s.mu.Unlock()
}

func (s *session) keepReads(reads []localrun.Read) {
	for _, r := range reads {
		if r.Gone {
			delete(s.held, r.ID())
		} else {
			s.held[r.ID()] = r
		}
	}
}

func (s *session) have() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(s.held))
	for id, r := range s.held {
		out[id] = r.Hash()
	}
	return out
}

// writable refuses a write nobody asked for: the app is closing, so what
// failed is the closing, or the run was stopped.
func (s *session) writable() error {
	if s.svc.life.Err() != nil || s.run.stopped() {
		return errClosing
	}
	return nil
}

func (s *session) write(ctx context.Context, w board.LocalWrite) (board.LocalWriteResult, error) {
	if err := s.writable(); err != nil {
		s.missed(w, err)
		return board.LocalWriteResult{}, err
	}
	if handOff(w.Kind) && s.ctx != nil {
		ctx = s.ctx
	}
	var out localrun.CallResponse
	w.Content = domain.TruncateHead(w.Content, maxContent)
	// Until it is answered: the cloud makes a write once, whatever became of
	// its answer.
	err := s.svc.cloud.settle(ctx, s.run.held.Offer, "call", localrun.CallRequest{Key: uuid.NewString(), Have: s.have(), Write: w}, &out, s.run.place.give, s.run.heard)
	if err != nil {
		s.missed(w, err)
		err = s.seen(err)
		_ = s.run.place.take(ctx, s.svc)
		return out.Result, err
	}
	if err := s.run.place.take(ctx, s.svc); err != nil {
		s.missed(w, err)
		return out.Result, err
	}
	return s.take(out)
}

// take takes in a call's answer.
func (s *session) take(out localrun.CallResponse) (board.LocalWriteResult, error) {
	s.learn(out.Snapshot, out.Reads)
	s.forget()
	s.mu.Lock()
	if out.GitHubToken != "" {
		s.token, s.tokenAt = out.GitHubToken, time.Now()
	}
	s.mu.Unlock()
	if out.Refused != "" {
		refused := errors.New(out.Refused)
		if out.MoveRefused {
			return out.Result, domain.RefuseMove(refused)
		}
		return out.Result, refused
	}
	return out.Result, nil
}

// handOff is the writes a run's end is made of: one that was never answered
// leaves the card where it is, so the run is not complete.
func handOff(kind string) bool {
	switch kind {
	case board.LocalWriteMove, board.LocalWriteBlock, board.LocalWritePark, board.LocalWriteAsk, board.LocalWritePR:
		return true
	}
	return false
}

func (s *session) missed(w board.LocalWrite, err error) {
	if !handOff(w.Kind) {
		return
	}
	s.mu.Lock()
	s.unmade = err
	s.mu.Unlock()
}

func (s *session) snapshot() board.LocalSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snap
}

// gitHubToken is the workspace's clone and push credential for the run on ctx.
func (s *Service) gitHubToken(ctx context.Context) (string, error) {
	ses := sessionFrom(ctx)
	if ses == nil {
		return "", nil
	}
	ses.mu.Lock()
	token, fresh := ses.token, time.Since(ses.tokenAt) < tokenFresh
	ses.mu.Unlock()
	if token == "" || fresh {
		return token, nil
	}
	_, err := ses.write(ctx, board.LocalWrite{Kind: board.LocalWriteSync})
	ses.mu.Lock()
	defer ses.mu.Unlock()
	return ses.token, err
}

// board.LocalSession

// afterCLI looks at the task once when a session ends, unless an answer just
// did: what people asked for and moved meanwhile decides what follows, and the
// run's last calls come right after it.
func (s *session) afterCLI(ctx context.Context) {
	s.svc.devices.release(s.b.Job.Run.ID)
	s.mu.Lock()
	recent := time.Since(s.snapAt) < endFresh
	s.mu.Unlock()
	if recent || ctx.Err() != nil {
		return
	}
	if err := s.look(ctx); err != nil {
		log.Info().Err(err).Msg("the task could not be looked at when the session ended")
	}
}

// look asks once whether the run is still this computer's, and where its card
// is.
func (s *session) look(ctx context.Context) error {
	_, err := s.write(ctx, board.LocalWrite{Kind: board.LocalWriteSync})
	return err
}

// fresh looks at the task when what the run holds of it is old. It is the
// CLI's own wait, so it ends and keeps the run's place.
func (s *session) fresh(ctx context.Context) error {
	if !s.stale() {
		return nil
	}
	return s.sync(ctx)
}

// stale says that what the run holds of its task is old.
func (s *session) stale() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Since(s.snapAt) >= heldTTL && time.Since(s.claimedAt) >= heldTTL
}

// sync looks at the task once, waiting no longer than ctx and keeping the
// run's place.
func (s *session) sync(ctx context.Context) error {
	_, err := s.quickly(ctx, board.LocalWrite{Kind: board.LocalWriteSync})
	return err
}

// quickly makes a write no hand-off is made of, for a caller that waits.
func (s *session) quickly(ctx context.Context, w board.LocalWrite) (board.LocalWriteResult, error) {
	if err := s.writable(); err != nil {
		return board.LocalWriteResult{}, err
	}
	var out localrun.CallResponse
	err := s.svc.cloud.write(ctx, s.run.held.Offer, "call",
		localrun.CallRequest{Key: uuid.NewString(), Have: s.have(), Write: w}, &out)
	if err != nil {
		return out.Result, s.seen(err)
	}
	return s.take(out)
}

// checkouts pushes only what is still this computer's to push.
type checkouts struct {
	port.RemoteCheckouts
	s *session
}

func (c checkouts) CommitPush(ctx context.Context, member string, req port.RemoteCommitPush) (port.CheckoutPushResult, error) {
	c.s.mu.Lock()
	recent := time.Since(c.s.snapAt) < endFresh
	c.s.mu.Unlock()
	if !recent {
		if err := c.s.look(ctx); err != nil {
			return port.CheckoutPushResult{}, err
		}
	}
	if err := c.s.writable(); err != nil {
		return port.CheckoutPushResult{}, err
	}
	return c.RemoteCheckouts.CommitPush(ctx, member, req)
}

// NoUIEvidence is why nothing on this computer could look at the app; "" is the
// usual reason.
func (s *session) NoUIEvidence() string {
	if s.devicesOff {
		return prompt.MobileLocalDevicesOffText()
	}
	return ""
}

func (s *session) RunContext() board.LocalContext { return s.b.Context }

func (s *session) ResumeSession() string {
	s.run.mu.Lock()
	defer s.run.mu.Unlock()
	return s.run.held.Session
}

func (s *session) WorkspaceKey(rel string) string { return board.LocalWorkspaceKey(s.b.Member, rel) }

func (s *session) Ask(ctx context.Context, content string, req domain.ClarificationRequest) error {
	_, err := s.write(ctx, board.LocalWrite{Kind: board.LocalWriteAsk, Content: content, Clarification: &req})
	return err
}

func (s *session) EnsurePR(ctx context.Context, title string) (string, error) {
	if url, ok := s.hub.open(ctx); ok {
		return url, nil
	}
	out, err := s.write(ctx, board.LocalWrite{Kind: board.LocalWritePR, Content: title})
	return out.URL, err
}

func (s *session) Decided(_ context.Context) bool { return s.snapshot().Decided }

// board.TaskUpdater and what the Runner looks for behind it

func (s *session) GetTask(_ context.Context, _, _ uuid.UUID) (domain.BoardTask, error) {
	return s.snapshot().Task, nil
}

func (s *session) ListTaskCriteria(_ context.Context, _ uuid.UUID) ([]domain.AcceptanceCriterion, error) {
	return slices.Clone(s.snapshot().Criteria), nil
}

func (s *session) ListTestCases(_ context.Context, _ uuid.UUID) ([]domain.TaskTestCase, error) {
	return slices.Clone(s.snapshot().TestCases), nil
}

func (s *session) ListQuestionsByTask(_ context.Context, _ uuid.UUID) ([]domain.TaskQuestion, error) {
	return slices.Clone(s.snapshot().Questions), nil
}

func (s *session) ListComments(_ context.Context, _, _ uuid.UUID) ([]domain.TaskComment, error) {
	return slices.Clone(s.snapshot().Comments), nil
}

func (s *session) UpdateTask(ctx context.Context, _, _ uuid.UUID, req domain.UpdateBoardTaskRequest) (domain.BoardTask, error) {
	if req.Column == nil {
		return domain.BoardTask{}, board.ErrLocalWriteRefused
	}
	out, err := s.write(ctx, board.LocalWrite{
		Kind: board.LocalWriteMove, Column: *req.Column, System: req.SystemReason != "", Reason: req.SystemReason,
	})
	if err != nil {
		return domain.BoardTask{}, err
	}
	if out.Task != nil {
		return *out.Task, nil
	}
	return s.snapshot().Task, nil
}

func (s *session) AddComment(ctx context.Context, _, _ uuid.UUID, req domain.CreateTaskCommentRequest) (domain.TaskComment, error) {
	out, err := s.write(ctx, board.LocalWrite{Kind: board.LocalWriteComment, Content: req.Content, Informational: req.Informational})
	return out.Comment, err
}

// board.TaskBlocker

func (s *session) BlockOnQuestion(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) error {
	return board.ErrLocalWriteRefused
}

func (s *session) BlockOnResource(ctx context.Context, _, _ uuid.UUID, resource, detail string) (domain.TaskColumn, error) {
	out, err := s.write(ctx, board.LocalWrite{Kind: board.LocalWriteBlock, Resource: resource, Content: detail})
	return out.Column, err
}

// The rest of what the Runner reads, from the bundle.

type runStore struct {
	port.TaskAgentRunStore
	s *session
}

func (r runStore) ClaimRun(context.Context, port.RunClaim) (port.RunClaimResult, error) {
	return port.RunClaimResult{Claimed: true}, nil
}

func (r runStore) Touch(context.Context, uuid.UUID) (string, error) {
	return domain.TaskAgentRunStatusRunning, nil
}

func (r runStore) Update(_ context.Context, run domain.TaskAgentRun) (domain.TaskAgentRun, error) {
	// An end the closing app or a stop caused is not the run's own.
	if domain.TaskAgentRunIsTerminal(run.Status) && r.s.writable() == nil {
		r.s.mu.Lock()
		r.s.result = &run
		ended := r.s.finished(run)
		r.s.mu.Unlock()
		r.s.note(func(h *heldRun) { h.Ended = ended })
	}
	return run, nil
}

func (r runStore) ListByTask(_ context.Context, _ uuid.UUID, limit int) ([]domain.TaskAgentRun, error) {
	runs := r.s.b.Context.PrevRuns
	return slices.Clone(runs[:min(len(runs), limit)]), nil
}

func (r runStore) GetByID(context.Context, uuid.UUID) (domain.TaskAgentRun, error) {
	return r.s.b.Job.Run, nil
}

type catalog struct {
	port.CatalogStore
	b board.LocalBundle
}

func (c catalog) GetAgent(context.Context, uuid.UUID) (domain.Agent, error) { return c.b.Agent, nil }

func (c catalog) ListSkillsByAgent(context.Context, uuid.UUID) ([]domain.Skill, error) {
	return c.b.Skills, nil
}

func (c catalog) ListTechStacksByAgent(context.Context, uuid.UUID) ([]domain.TechStack, error) {
	return c.b.TechStacks, nil
}

func (c catalog) ListEnabledRulesByAgent(context.Context, uuid.UUID) ([]domain.OrchestratorRule, error) {
	rules := make([]domain.OrchestratorRule, 0, len(c.b.Rules))
	for _, content := range c.b.Rules {
		rules = append(rules, domain.OrchestratorRule{Content: content, Enabled: true})
	}
	return rules, nil
}

type repositories struct{ repo domain.Repository }

func (r repositories) ResolveRootPath(context.Context, uuid.UUID) (string, error) {
	return r.repo.RootPath, nil
}

func (r repositories) ResolveDescription(context.Context, uuid.UUID) (string, error) {
	return r.repo.Description, nil
}

func (r repositories) ResolveRepository(context.Context, uuid.UUID) (domain.Repository, error) {
	return r.repo, nil
}

type people struct{ member string }

func (p people) TaskAssignee(context.Context, uuid.UUID) (*string, error) { return &p.member, nil }
func (p people) AgentOwner(context.Context, uuid.UUID) (*string, error)   { return &p.member, nil }

type workflows struct {
	port.WorkflowReader
	wf domain.Workflow
}

func (w workflows) Workflow(context.Context, domain.TaskType) (domain.Workflow, error) {
	return w.wf, nil
}

type roles struct {
	port.RoleResolver
	area string
}

func (r roles) AgentArea(context.Context, uuid.UUID) string { return r.area }

type project struct{ c board.LocalCommands }

func (p project) RequiredCommands(_ context.Context, _ uuid.UUID, ids []uuid.UUID) ([]domain.LocalCommand, error) {
	if len(ids) == 0 {
		return p.c.All, nil
	}
	var out []domain.LocalCommand
	for _, id := range ids {
		out = append(out, p.c.ByComponent[id]...)
	}
	return out, nil
}

func (p project) ComponentsForPaths(_ context.Context, _ uuid.UUID, paths []string) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for _, path := range paths {
		if c, ok := domain.OwningComponent(p.c.Components, path); ok && !slices.Contains(out, c.ID) {
			out = append(out, c.ID)
		}
	}
	return out, nil
}

func (p project) ComponentsForArea(context.Context, uuid.UUID, string) ([]uuid.UUID, error) {
	return p.c.Area, nil
}

func (p project) ComponentStacks(context.Context, uuid.UUID, []uuid.UUID) ([]domain.ComponentStack, error) {
	return nil, nil
}

type usageStore struct {
	port.LLMUsageStore
	s *session
}

func (u usageStore) Record(_ context.Context, rec domain.LLMUsageRecord) error {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	if len(u.s.usage) < maxUsage {
		u.s.usage = append(u.s.usage, rec)
	}
	return nil
}
