// Package boardruns carries board runs out on this computer
// (.ai/executor.md, "Board runs"). The cloud offers
// a run; this process claims it, runs the board's own Runner over the runner
// beside it, writes to the board one short call at a time, and settles it. A
// run survives the app being closed: it is kept on disk and picked up again.
package boardruns

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/runner"
	"github.com/makifbaysal/tasktrooper/server/internal/application/board"
	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

const (
	busyFirst = time.Minute
	busyMax   = settleMax
	// maxStarts ends a run that takes the app down with it each time.
	maxStarts = 5
	// maxClaims is how often the cloud may fail to make a run's claim before
	// its server has the run back.
	maxClaims = 8
)

type Config struct {
	DataDir  string
	CloudURL string
	Runner   *runner.Client
	Settings domain.Config
	LLM      port.LLMClient
	// Loopback reaches the runner on this computer; nil is no device tools.
	Loopback http.RoundTripper
	// GitHubAPI replaces api.github.com in tests.
	GitHubAPI string
	// Secrets are scrubbed from the steps kept for this computer's own app.
	Secrets []string
	// Executor replaces the CLIs in tests.
	Executor func(tr port.RunnerTransport, run *session) port.TaskExecutor
}

type Service struct {
	cfg      Config
	cloud    *cloud
	held     *heldRuns
	activity *activityLog
	copies   *copies
	devices  *devices

	life   context.Context
	end    context.CancelFunc
	wg     sync.WaitGroup
	claims sync.Mutex

	mu      sync.Mutex
	runs    map[string]*localRun
	byToken map[string]*session
	byTask  map[uuid.UUID]*localRun
	going   int
	limit   int // -1 until the first claim said
	wake    chan struct{}
}

type localRun struct {
	mu     sync.Mutex
	held   heldRun
	cancel context.CancelFunc
	gone   bool

	place place
	// heard is the board speaking of this very run: whatever the run waits
	// for is asked for again at once.
	heard chan struct{}
	done  chan struct{}
	token string
	next  *localrun.Offer // under Service.mu
}

func New(cfg Config) (*Service, error) {
	held, err := newHeldRuns(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	kept, err := newCopies(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	life, end := context.WithCancel(context.Background())
	return &Service{
		cfg: cfg, cloud: newCloud(cfg.CloudURL), held: held, activity: newActivityLog(held.dir, cfg.Secrets), copies: kept, devices: newDevices(cfg.Loopback, cfg.DataDir), life: life, end: end,
		runs: map[string]*localRun{}, byToken: map[string]*session{}, byTask: map[uuid.UUID]*localRun{}, limit: -1, wake: make(chan struct{}),
	}, nil
}

// Start picks up what this computer held when the app was closed.
func (s *Service) Start() {
	go s.devices.start(s.life)
	runs := s.held.load()
	s.activity.sweep(runs)
	for _, run := range runs {
		s.copies.pin(run.Offer, run.Config)
	}
	s.copies.expire()
	for _, run := range runs {
		if s.cloud.offered(run.Offer) { // another pairing's stays until it is back
			s.begin(run)
		}
	}
}

// Shutdown leaves every run on disk for the next start.
func (s *Service) Shutdown(ctx context.Context) {
	s.end()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Offer takes a run. The same one may be offered any number of times.
func (s *Service) Offer(o localrun.Offer) error {
	if err := validOffer(o); err != nil {
		return err
	}
	if !s.cloud.offered(o) {
		return errors.New("base_url is not the server this computer is paired with")
	}
	if s.life.Err() != nil {
		return localrun.ErrNotNow
	}
	s.mu.Lock()
	current := s.runs[o.RunID]
	if current != nil && current.token != o.Token {
		// The board took the run back and offers it anew.
		current.next = &o
	}
	if current != nil {
		select {
		case current.heard <- struct{}{}:
		default:
		}
	}
	s.mu.Unlock()
	if current != nil {
		s.kick() // whatever it waits for may be there now
		return nil
	}
	run := heldRun{Offer: o}
	if err := s.held.save(run); err != nil {
		log.Error().Err(err).Str("run_id", o.RunID).Msg("an offered board run could not be kept")
		return localrun.ErrNotNow
	}
	s.begin(run)
	return nil
}

// Stop ends a run the board stopped.
func (s *Service) Stop(st localrun.Stop) {
	s.mu.Lock()
	run := s.runs[st.RunID]
	s.mu.Unlock()
	if run != nil && run.held.Offer.TenantID == st.TenantID {
		run.stop()
	}
}

// place is the room a run has under the member's limit. One that waits long
// for the cloud gives it back and takes it again before it goes on.
type place struct {
	mu      sync.Mutex
	release func()
}

func (p *place) set(release func()) {
	p.mu.Lock()
	p.release = release
	p.mu.Unlock()
}

func (p *place) give() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.release != nil {
		p.release()
		p.release = nil
	}
}

func (p *place) take(ctx context.Context, s *Service) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.release != nil {
		return nil
	}
	release, err := s.room(ctx)
	p.release = release
	return err
}

func (r *localRun) stop() {
	r.mu.Lock()
	r.gone = true
	cancel := r.cancel
	r.mu.Unlock()
	cancel()
}

func (r *localRun) stopped() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gone
}

func (s *Service) begin(h heldRun) {
	ctx, cancel := context.WithCancel(s.life)
	run := &localRun{held: h, cancel: cancel, token: h.Offer.Token, done: make(chan struct{}), heard: make(chan struct{}, 1)}
	s.mu.Lock()
	if _, known := s.runs[h.Offer.RunID]; known || s.life.Err() != nil {
		s.mu.Unlock()
		cancel()
		return
	}
	s.runs[h.Offer.RunID] = run
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		defer cancel()
		defer close(run.done)
		keep := s.carryOut(ctx, run)
		if !keep {
			s.held.remove(h.Offer.RunID)
			s.activity.forget(h.Offer.RunID)
			s.copies.pin(h.Offer, "")
		}
		s.mu.Lock()
		delete(s.runs, h.Offer.RunID)
		next := run.next
		s.mu.Unlock()
		s.kick()
		if next != nil && !keep {
			_ = s.Offer(*next)
		}
	}()
}

// keep saves what changed about the run.
func (s *Service) keep(run *localRun, change func(*heldRun)) {
	run.mu.Lock()
	defer run.mu.Unlock()
	change(&run.held)
	if err := s.held.save(run.held); err != nil {
		log.Error().Err(err).Str("run_id", run.held.Offer.RunID).Msg("a board run could not be kept on this computer")
	}
}

// carryOut takes one run to its end. True leaves it on disk: the app closed
// before it was settled.
func (s *Service) carryOut(ctx context.Context, run *localRun) (keep bool) {
	id := run.held.Offer.RunID
	if run.held.Result != nil {
		return s.finish(ctx, run)
	}
	claim, release, err := s.claim(ctx, run)
	run.place.set(release)
	if err != nil {
		if s.life.Err() != nil && !run.stopped() {
			return true
		}
		if errors.Is(err, errStillGoing) {
			s.keep(run, func(h *heldRun) {
				h.Result = &localrun.FinishRequest{Result: port.LocalRunResult{
					Status: domain.TaskAgentRunStatusFailed, CLISessionID: h.Session,
					Summary: "The run's earlier session on this computer could not be stopped, so it was not resumed. Restart the app and run the task again.",
				}}
			})
			return s.finish(ctx, run)
		}
		log.Info().Err(err).Str("run_id", id).Msg("a board run was not taken")
		return false
	}
	defer run.place.give()
	if claim.Moved && run.held.Ended != nil {
		// Only its last hand-off's answer was missing.
		run.place.give()
		s.keep(run, func(h *heldRun) { h.Result = h.Ended })
		return s.finish(ctx, run)
	}
	if run.held.Starts >= maxStarts {
		run.place.give()
		s.keep(run, func(h *heldRun) {
			h.Result = &localrun.FinishRequest{Result: port.LocalRunResult{
				Status: domain.TaskAgentRunStatusFailed, Summary: "The app stopped each time it carried this run out.",
			}}
		})
		return s.finish(ctx, run)
	}
	ses := newSession(s, run, claim)
	task := ses.b.Job.Task.ID
	if err := s.alone(ctx, run, task); err != nil {
		return s.life.Err() != nil && !run.stopped()
	}
	defer s.leave(run, task)
	s.keep(run, func(h *heldRun) {
		h.Claimed, h.CallID, h.Starts, h.Member, h.Ended = true, "", h.Starts+1, ses.b.Member, nil
	})

	ses.ctx = ctx
	s.mu.Lock()
	s.byToken[run.held.Offer.Token] = ses
	s.mu.Unlock()
	result := ses.carryOut(ctx)
	s.mu.Lock()
	delete(s.byToken, run.held.Offer.Token)
	s.mu.Unlock()
	run.place.give()

	switch {
	case run.stopped():
		log.Info().Str("run_id", id).Msg("a board run was stopped")
		return false
	case result == nil && s.life.Err() != nil:
		s.keep(run, func(h *heldRun) { h.Starts-- })
		return true
	case result == nil:
		result = &localrun.FinishRequest{Result: port.LocalRunResult{
			Status: domain.TaskAgentRunStatusFailed, Summary: "The run ended without a result.",
		}}
	}
	s.keep(run, func(h *heldRun) { h.Result = result })
	return s.finish(ctx, run)
}

// finish settles the run. Whatever the cloud answers, the run is not carried
// out again: an answer that it is gone also follows a finish that was recorded
// and whose own answer was lost.
func (s *Service) finish(ctx context.Context, run *localRun) (keep bool) {
	err := s.cloud.settle(ctx, run.held.Offer, "finish", run.held.Result, nil, nil, run.heard)
	if err == nil {
		return false
	}
	s.left(run.held.Offer, err)
	if code := refusalCode(err); code == localrun.CodeBad || code == codeRefused {
		// The board cannot take this result, and would not the next time.
		s.keep(run, func(h *heldRun) {
			h.Result = &localrun.FinishRequest{Result: port.LocalRunResult{
				Status: domain.TaskAgentRunStatusFailed, Summary: "The board could not store this run's result.",
			}}
		})
		err = s.cloud.settle(ctx, run.held.Offer, "finish", run.held.Result, nil, nil, run.heard)
		if err == nil {
			return false
		}
	}
	if unanswered(err) {
		return s.life.Err() != nil && !run.stopped()
	}
	log.Info().Err(err).Str("run_id", run.held.Offer.RunID).Msg("the board no longer waits for this run's result")
	return false
}

// claim waits for room under the member's own limits and takes the run. It
// holds neither the room nor the turn while it waits: a run that cannot be
// taken keeps no other from going on.
func (s *Service) claim(ctx context.Context, run *localRun) (localrun.Claim, func(), error) {
	offer, failed := run.held.Offer, 0
	delay := settleFirst
	var refused refusals
	// A session an earlier process started may still go on.
	if err := s.stopCLI(ctx, run); err != nil {
		return localrun.Claim{}, nil, err
	}
	for {
		// Before the call, so nothing that happens meanwhile is missed.
		wake := s.kicked()
		claim, release, err := s.claimOnce(ctx, run)
		if err == nil {
			return claim, release, nil
		}
		if ctx.Err() != nil {
			return localrun.Claim{}, nil, ctx.Err()
		}
		s.left(offer, err)
		longest := busyMax
		err = refused.count(err)
		switch code := refusalCode(err); {
		case code == localrun.CodeBusy:
			// Another run has the task, or the place. It usually ends on this
			// very computer, which wakes the wait.
			delay = max(delay, busyFirst)
		case code == localrun.CodeRetry:
			wake = nil
			if failed++; failed == maxClaims {
				// Not beside a session of it.
				if sErr := s.stopCLI(ctx, run); sErr != nil {
					return localrun.Claim{}, nil, sErr
				}
				if rErr := s.cloud.settle(ctx, offer, "release", localrun.ReleaseRequest{Session: run.held.Session}, nil, nil, run.heard); rErr != nil {
					log.Info().Err(rErr).Str("run_id", offer.RunID).Msg("a run that could not be taken was not given back")
				}
				return localrun.Claim{}, nil, err
			}
			longest = 2 * time.Minute
		case code == localrun.CodeStale:
		case unanswered(err):
			wake = nil
		default:
			return localrun.Claim{}, nil, err
		}
		if wErr := s.cloud.waitOr(ctx, delay, wake, run.heard); wErr != nil {
			return localrun.Claim{}, nil, wErr
		}
		delay = min(delay*2, longest)
	}
}

// stopWithin is how long a run waits for its earlier session to end before it
// says so on its card.
var stopWithin = 10 * time.Minute

var errStillGoing = errors.New("the run's earlier session could not be stopped")

// stopCLI has the runner stop the call the run was last known in, and waits
// until the runner says that it ended.
func (s *Service) stopCLI(ctx context.Context, run *localRun) error {
	call := run.held.CallID
	if call == "" {
		return nil
	}
	waited := time.Duration(0)
	for delay := time.Second; ; delay = min(delay*2, time.Minute) {
		started := time.Now()
		err := s.cfg.Runner.CancelCall(ctx, run.held.Member, call)
		if err == nil || ctx.Err() != nil {
			return ctx.Err()
		}
		log.Warn().Err(err).Str("run_id", run.held.Offer.RunID).Msg("a run's earlier session could not be stopped; it waits")
		if waited += time.Since(started) + delay; waited >= stopWithin {
			return errStillGoing
		}
		if wErr := s.cloud.wait(ctx, delay); wErr != nil {
			return wErr
		}
	}
}

// claimOnce asks for the run while it has room for it. One at a time, so no two
// runs take the last place together.
func (s *Service) claimOnce(ctx context.Context, run *localRun) (claim localrun.Claim, release func(), err error) {
	s.claims.Lock()
	defer s.claims.Unlock()
	if release, err = s.room(ctx); err != nil {
		return localrun.Claim{}, nil, err
	}
	if claim, err = s.take(ctx, run); err != nil {
		// Nobody waits for the room while this one has the turn, and waking
		// itself would have it ask again at once.
		s.mu.Lock()
		s.going--
		s.mu.Unlock()
		return localrun.Claim{}, nil, err
	}
	s.setLimit(claim)
	return claim, release, nil
}

// take makes the claim, and the run's bundle from this computer's copy of the
// configuration. The cloud is asked twice only when what it sent does not add
// up: for everything, then for the whole bundle.
func (s *Service) take(ctx context.Context, run *localRun) (localrun.Claim, error) {
	offer := run.held.Offer
	kept := s.copies.open(offer)
	var have *localrun.ConfigHave
	if kept != nil {
		have = kept.have()
	}
	for {
		var claim localrun.Claim
		if err := s.cloud.post(ctx, offer, "claim", localrun.ClaimRequest{Protocol: localrun.Protocol, Config: have}, &claim); err != nil {
			return localrun.Claim{}, err
		}
		if claim.Config == nil {
			s.goOn(run, kept, &claim)
			return claim, nil
		}
		if have == nil {
			return localrun.Claim{}, localrun.ErrConfigIncomplete
		}
		err := s.assemble(run, kept, &claim)
		if err == nil {
			return claim, nil
		}
		log.Warn().Err(err).Str("run_id", offer.RunID).Msg("the kept configuration could not be used; it is fetched again")
		if have.Have == nil {
			have = nil
		} else {
			have = &localrun.ConfigHave{V: localrun.ConfigVersion}
		}
	}
}

// assemble makes the claim's bundle from its configuration, or from the one the
// run was first claimed under while that is whole.
func (s *Service) assemble(run *localRun, kept *configCopy, claim *localrun.Claim) error {
	if claim.Fresh == nil || claim.Fresh.Member != run.held.Offer.MemberUID {
		return localrun.ErrConfigIncomplete
	}
	now, err := kept.take(*claim.Config)
	if err != nil {
		return err
	}
	job := claim.Fresh.Job
	cfg := now.LocalConfig
	first, held := s.first(run, kept, claim.First)
	if held {
		cfg = first.RestrictedAs(now.LocalConfig)
	} else {
		s.copies.pin(run.held.Offer, claim.Config.Root)
	}
	kind := []string{job.Run.AgentID.String(), job.RepositoryID.String(), string(job.Task.TaskType)}
	kept.keep(strings.Join(kind, "/"), job.Run.AgentID, job.RepositoryID, *claim.Config)
	if !held {
		s.keep(run, func(h *heldRun) { h.Config = claim.Config.Root })
	}
	bundle := board.AssembleLocal(cfg, *claim.Fresh)
	claim.Bundle, claim.Tools, claim.ToolNames, claim.DefaultModel = &bundle, now.Tools, now.ToolNames, cfg.Settings.DefaultModel
	return nil
}

// first is the configuration the run was first claimed under. Which that was is
// the cloud's to say: what this computer wrote down is only used when it agrees.
func (s *Service) first(run *localRun, kept *configCopy, recorded string) (localrun.RunConfig, bool) {
	root := run.held.Config
	if root == "" || kept == nil {
		return localrun.RunConfig{}, false
	}
	if root != recorded {
		log.Warn().Str("run_id", run.held.Offer.RunID).Msg("the configuration this run is kept under is not the one the board knows; it goes on under today's")
		return localrun.RunConfig{}, false
	}
	cfg, err := localrun.DecodeConfig(root, kept.get)
	if err != nil {
		log.Warn().Err(err).Str("run_id", run.held.Offer.RunID).Msg("the configuration this run began under is gone; it goes on under today's")
	}
	return cfg, err == nil
}

// goOn has a run that began under a kept configuration go on under it when the
// server answered with the whole bundle.
func (s *Service) goOn(run *localRun, kept *configCopy, claim *localrun.Claim) {
	if claim.Bundle == nil {
		return
	}
	if cfg, ok := s.first(run, kept, claim.First); ok {
		bundle := board.KeepLocalConfig(*claim.Bundle, cfg.LocalConfig)
		claim.Bundle, claim.DefaultModel = &bundle, cfg.Settings.DefaultModel
	}
}

// left deletes the copy of a company the server says the member has left.
func (s *Service) left(offer localrun.Offer, err error) {
	var r *refusal
	if errors.As(err, &r) && r.removed {
		s.copies.forget(offer)
	}
}

// alone stops the run of the same task that is still going on here, and waits
// until it is: they share one checkout. The board settled it already, or it
// would not have given this one out.
func (s *Service) alone(ctx context.Context, run *localRun, task uuid.UUID) error {
	s.mu.Lock()
	older := s.byTask[task]
	s.byTask[task] = run
	s.mu.Unlock()
	if older == nil || older == run {
		return nil
	}
	older.stop()
	select {
	case <-older.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) leave(run *localRun, task uuid.UUID) {
	s.mu.Lock()
	if s.byTask[task] == run {
		delete(s.byTask, task)
	}
	s.mu.Unlock()
}

// room takes a place under the limit: one run at a time until the first claim
// says what the limit is, and 0 is none.
func (s *Service) room(ctx context.Context) (func(), error) {
	for {
		s.mu.Lock()
		limit := s.limit
		if limit < 0 {
			limit = 1
		}
		if limit == 0 || s.going < limit {
			s.going++
			s.mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					s.mu.Lock()
					s.going--
					s.mu.Unlock()
					s.kick()
				})
			}, nil
		}
		wake := s.wake
		s.mu.Unlock()
		select {
		case <-wake:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// setLimit: one agent works on a task at a time, so both limits bound runs.
func (s *Service) setLimit(c localrun.Claim) {
	limit := c.MaxAgents
	if c.MaxTasks > 0 && (limit <= 0 || c.MaxTasks < limit) {
		limit = c.MaxTasks
	}
	s.mu.Lock()
	s.limit = max(limit, 0)
	s.mu.Unlock()
	s.kick()
}

func (s *Service) kicked() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wake
}

func (s *Service) kick() {
	s.mu.Lock()
	close(s.wake)
	s.wake = make(chan struct{})
	s.mu.Unlock()
}

// Connector serves a held run's coordination tools from this computer; every
// other endpoint is reached as it always was.
func (s *Service) Connector(inner port.RemoteToolConnector) port.RemoteToolConnector {
	return connector{svc: s, inner: inner}
}

type connector struct {
	svc   *Service
	inner port.RemoteToolConnector
}

func (c connector) Connect(ctx context.Context, endpoint port.RemoteToolEndpoint) ([]port.ToolExecutor, func(), error) {
	c.svc.mu.Lock()
	ses := c.svc.byToken[strings.TrimSpace(endpoint.Token)]
	c.svc.mu.Unlock()
	if ses == nil {
		return c.inner.Connect(ctx, endpoint)
	}
	return append(ses.proxies(), ses.phones...), func() {}, nil
}
