// Package audiencejobs carries audience research out on this computer: the
// cloud offers a job, this process claims it, asks the member's own model, and
// hands every answer and the outcome back. An offer is kept on disk, so a job
// goes on after the app was closed, with the people who have not answered yet.
package audiencejobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/claudecode"
	"github.com/makifbaysal/tasktrooper/server/internal/adapter/executorapi"
	"github.com/makifbaysal/tasktrooper/server/internal/adapter/runner"
	"github.com/makifbaysal/tasktrooper/server/internal/adapter/tools/web"
	"github.com/makifbaysal/tasktrooper/server/internal/application/agent"
	"github.com/makifbaysal/tasktrooper/server/internal/application/audience"
	usageapp "github.com/makifbaysal/tasktrooper/server/internal/application/usage"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/platform/urlguard"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

const (
	callTimeout = 2 * time.Minute
	maxAnswer   = 32 << 20
	retryFirst  = 2 * time.Second
	retryMax    = 2 * time.Minute
	// maxStarts ends a job that takes the app down with it each time.
	maxStarts   = 5
	usageSettle = 250 * time.Millisecond
	maxUsage    = 500
	maxJobs     = 64
)

// errGone is the server's answer that the job is over.
var errGone = errors.New("the job is no longer this computer's")

// refusal is a call the server will not serve however often it is made.
type refusal struct {
	status  int
	message string
}

func (r *refusal) Error() string {
	return fmt.Sprintf("the server answered %d: %s", r.status, r.message)
}

type Config struct {
	DataDir  string
	CloudURL string
	Runner   *runner.Client
	Settings domain.Config
	LLM      port.LLMClient
	// Executor replaces the CLI in tests, and Retry the first wait.
	Executor port.TaskExecutor
	Retry    time.Duration
}

type Service struct {
	cfg   Config
	base  string
	dir   string
	http  *http.Client
	pages *web.Reader
	// slots is this computer's limit on concurrent model calls, whatever the
	// number of jobs.
	slots chan struct{}

	life context.Context
	end  context.CancelFunc
	wg   sync.WaitGroup

	mu   sync.Mutex
	jobs map[string]*job
}

type job struct {
	kept   keptJob
	cancel context.CancelFunc
	next   *audience.JobOffer // offered anew while this one ends; under Service.mu
}

// keptJob is a job as it is kept on disk.
type keptJob struct {
	Offer  audience.JobOffer   `json:"offer"`
	Starts int                 `json:"starts,omitempty"`
	Result *audience.JobResult `json:"result,omitempty"`
}

func New(cfg Config) (*Service, error) {
	dir := filepath.Join(cfg.DataDir, "audience-jobs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if cfg.Retry <= 0 {
		cfg.Retry = retryFirst
	}
	life, end := context.WithCancel(context.Background())
	return &Service{
		cfg: cfg, base: originOf(cfg.CloudURL), dir: dir,
		http: &http.Client{
			Timeout: callTimeout,
			// The token goes to the paired server and nowhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		// A page is named by whoever planned the study: this computer's own
		// network is never theirs to read, whatever the environment allows.
		pages: web.NewReader(0, web.WithURLPolicy(urlguard.PublicOnly())),
		slots: make(chan struct{}, audience.DefaultConcurrency),
		life:  life, end: end, jobs: map[string]*job{},
	}, nil
}

// Start picks up what this computer held when the app was closed.
func (s *Service) Start() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		log.Error().Err(err).Msg("the audience jobs this computer holds could not be read")
		return
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.dir, entry.Name()))
		var kept keptJob
		if err != nil || json.Unmarshal(raw, &kept) != nil || s.valid(kept.Offer) != nil {
			continue // another pairing's stays until it is back
		}
		s.mu.Lock()
		s.begin(kept)
		s.mu.Unlock()
	}
}

// Shutdown leaves every job on disk for the next start.
func (s *Service) Shutdown(ctx context.Context) {
	s.mu.Lock()
	s.end()
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// originOf is an address's scheme, host and port; "" when it is none.
func originOf(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return ""
	}
	p := u.Port()
	if p == "" {
		p = map[string]string{"https": "443", "http": "80"}[u.Scheme]
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), p)
}

// valid accepts an offer of the paired server only.
func (s *Service) valid(o audience.JobOffer) error {
	if _, err := uuid.Parse(o.JobID); err != nil {
		return errors.New("job_id is not an id")
	}
	if _, err := uuid.Parse(o.TenantID); err != nil {
		return errors.New("tenant_id is not an id")
	}
	if strings.TrimSpace(o.Token) == "" || len(o.Token) > 512 {
		return errors.New("token is required")
	}
	if strings.TrimSpace(o.MemberUID) == "" || len(o.MemberUID) > 256 {
		return errors.New("member_uid is required")
	}
	if s.base == "" || originOf(o.BaseURL) != s.base {
		return errors.New("base_url is not the server this computer is paired with")
	}
	return nil
}

// Offer takes a job. The same one may be offered any number of times.
func (s *Service) Offer(o audience.JobOffer) error {
	if err := s.valid(o); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.life.Err() != nil {
		return executorapi.ErrNotNow
	}
	if current := s.jobs[o.JobID]; current != nil {
		if current.kept.Offer.Token != o.Token {
			current.next = &o
		}
		return nil
	}
	if len(s.jobs) >= maxJobs {
		return executorapi.ErrNotNow
	}
	kept := keptJob{Offer: o}
	if err := s.save(kept); err != nil {
		log.Error().Err(err).Str("job_id", o.JobID).Msg("an offered audience job could not be kept")
		return executorapi.ErrNotNow
	}
	s.begin(kept)
	return nil
}

// Stop ends a job the server took back.
func (s *Service) Stop(st audience.JobStop) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j := s.jobs[st.JobID]; j != nil && j.kept.Offer.TenantID == st.TenantID {
		_ = os.Remove(s.path(st.JobID))
		j.cancel()
	}
}

// ReadPage reads a public page.
func (s *Service) ReadPage(ctx context.Context, address string) (string, error) {
	return s.pages.Read(ctx, address)
}

func (s *Service) path(id string) string {
	parsed, _ := uuid.Parse(id) // checked by valid
	return filepath.Join(s.dir, parsed.String()+".json")
}

func (s *Service) save(kept keptJob) error {
	raw, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	tmp := s.path(kept.Offer.JobID) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(kept.Offer.JobID))
}

// keep saves a job unless it was stopped meanwhile.
func (s *Service) keep(ctx context.Context, j *job) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if err := s.save(j.kept); err != nil {
		log.Warn().Err(err).Str("job_id", j.kept.Offer.JobID).Msg("an audience job could not be kept")
	}
}

// begin runs a job. Under mu.
func (s *Service) begin(kept keptJob) {
	id := kept.Offer.JobID
	if s.life.Err() != nil || s.jobs[id] != nil {
		return
	}
	ctx, cancel := context.WithCancel(s.life)
	j := &job{kept: kept, cancel: cancel}
	s.jobs[id] = j
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		over := s.carryOut(ctx, j)
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.jobs, id)
		if over {
			_ = os.Remove(s.path(id))
		}
		if j.next != nil && s.life.Err() == nil {
			again := keptJob{Offer: *j.next}
			if err := s.save(again); err == nil {
				s.begin(again)
			}
		}
	}()
}

// carryOut runs a job to its end; false leaves it for the next start.
func (s *Service) carryOut(ctx context.Context, j *job) bool {
	id := j.kept.Offer.JobID
	meter := &meter{}
	if j.kept.Result == nil {
		var snap audience.JobSnapshot
		if err := s.call(ctx, j.kept.Offer, audience.JobOpClaim, audience.JobClaimRequest{Protocol: audience.JobProtocol}, &snap); err != nil {
			return s.refused(ctx, j, err) || s.over(ctx, id, err)
		}
		j.kept.Starts++
		s.keep(ctx, j)
		var res audience.JobResult
		if j.kept.Starts > maxStarts {
			res.Error = "The app closed each time this was running. Start it again."
		} else {
			var err error
			if res, err = s.run(ctx, j.kept.Offer, snap, meter); err != nil {
				return s.refused(ctx, j, err) || s.over(ctx, id, err)
			}
		}
		j.kept.Result = &res
		s.keep(ctx, j)
	}
	time.Sleep(usageSettle) // the meter records in the background
	err := s.call(ctx, j.kept.Offer, audience.JobOpFinish, audience.JobFinishRequest{Result: *j.kept.Result, Usage: meter.take()}, nil)
	return err == nil || s.refused(ctx, j, err) || s.over(ctx, id, err)
}

// refused ends a job whose call the server will not serve: the person is told
// rather than left waiting.
func (s *Service) refused(ctx context.Context, j *job, err error) bool {
	var r *refusal
	if !errors.As(err, &r) {
		return false
	}
	failed := audience.JobResult{Error: "The result could not be saved: " + r.message}
	return s.call(ctx, j.kept.Offer, audience.JobOpFinish, audience.JobFinishRequest{Result: failed}, nil) == nil
}

// over says whether a job that did not end is not to be taken up again.
func (s *Service) over(ctx context.Context, id string, err error) bool {
	if s.life.Err() != nil {
		return false
	}
	if ctx.Err() == nil {
		log.Warn().Err(err).Str("job_id", id).Msg("an audience job ended early")
	}
	return true
}

func (s *Service) run(ctx context.Context, o audience.JobOffer, snap audience.JobSnapshot, m *meter) (audience.JobResult, error) {
	ctx = agent.ContextWithRemoteRun(ctx, o.MemberUID)
	ex := s.cfg.Executor
	if ex == nil {
		ex = claudecode.NewRemote(s.cfg.Runner, claudecode.RemoteConfig{
			MaxTurns: s.cfg.Settings.ClaudeCode.MaxTurns, RunTimeout: s.cfg.Settings.ClaudeCode.RunTimeout, Usage: usageapp.NewMeter(m),
		})
	}
	return audience.RunJob(ctx, audience.Deps{
		Runner: agent.NewHostRouter(ex), LLM: metered{s.cfg.LLM, m}, Background: ctx, Acquire: s.acquire,
	}, snap, &sink{s: s, offer: o, meter: m})
}

func (s *Service) acquire(ctx context.Context) (func(), error) {
	select {
	case s.slots <- struct{}{}:
		return func() { <-s.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type sink struct {
	s     *Service
	offer audience.JobOffer
	meter *meter
}

func (k *sink) Answer(ctx context.Context, a domain.StudyAnswer) error {
	return k.post(ctx, audience.JobAnswerRequest{Answer: &a})
}

func (k *sink) Synthesizing(ctx context.Context) error {
	return k.post(ctx, audience.JobAnswerRequest{Synthesizing: true})
}

func (k *sink) post(ctx context.Context, req audience.JobAnswerRequest) error {
	req.Usage = k.meter.take()
	return k.s.call(ctx, k.offer, audience.JobOpAnswer, req, nil)
}

// meter keeps what the sessions used until the next call carries it.
type meter struct {
	port.LLMUsageStore
	mu   sync.Mutex
	recs []domain.LLMUsageRecord
}

func (m *meter) Record(_ context.Context, rec domain.LLMUsageRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.recs) < maxUsage {
		m.recs = append(m.recs, rec)
	}
	return nil
}

// metered records what a provider's own API used.
type metered struct {
	port.LLMClient
	meter *meter
}

func (l metered) Chat(ctx context.Context, req domain.AgentRequest) (domain.AgentResponse, error) {
	resp, err := l.LLMClient.Chat(ctx, req)
	if u := resp.Usage; u.PromptTokens+u.CompletionTokens > 0 {
		_ = l.meter.Record(ctx, domain.LLMUsageRecord{Kind: domain.LLMUsageKindAPI, Provider: string(req.ProviderType), Model: req.Model,
			PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens})
	}
	return resp, err
}

func (m *meter) take() []domain.LLMUsageRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.recs
	m.recs = nil
	return out
}

// call posts until the server answers: a deploy or a lost connection is waited
// out, for as long as the job is this computer's.
func (s *Service) call(ctx context.Context, o audience.JobOffer, op string, body, out any) error {
	delay := s.cfg.Retry
	for {
		err := s.post(ctx, o, op, body, out)
		var r *refusal
		if err == nil || errors.Is(err, errGone) || errors.As(err, &r) {
			return err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		delay = min(delay*2, retryMax)
	}
}

func (s *Service) post(ctx context.Context, o audience.JobOffer, op string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return &refusal{message: err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/api/local-runs/"+op+"?t="+url.QueryEscape(o.TenantID), bytes.NewReader(raw))
	if err != nil {
		return &refusal{message: err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+o.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusOK {
		if out == nil {
			return nil
		}
		return json.Unmarshal(answer, out)
	}
	var e struct {
		Error struct{ Code, Message string }
	}
	_ = json.Unmarshal(answer, &e)
	if resp.StatusCode == http.StatusGone {
		return errGone
	}
	// Only an answer that names a reason is this API's; a 404 or a 401 may be
	// a server that is being replaced.
	if resp.StatusCode == http.StatusRequestEntityTooLarge || resp.StatusCode == http.StatusUpgradeRequired ||
		resp.StatusCode == http.StatusBadRequest && e.Error.Code != "" {
		return &refusal{status: resp.StatusCode, message: e.Error.Message}
	}
	return fmt.Errorf("%s answered %d", op, resp.StatusCode)
}
