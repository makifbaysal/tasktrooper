package boardruns

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	githubapi "github.com/makifbaysal/tasktrooper/server/internal/adapter/vcs/github"
	"github.com/makifbaysal/tasktrooper/server/internal/application/board"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

const (
	pullRequestTool = "get_task_pull_request"
	pipelineTool    = "get_pipeline_status"

	// A run that looks again and again is answered from memory for longer.
	manyLooks = 20
	// pipelineTTL is how long a pipeline GitHub shows no change of is not asked
	// the cloud for.
	pipelineTTL = 5 * time.Minute
	// awayFor is how long a GitHub that did not answer is not asked again.
	awayFor = 3 * time.Minute
)

var (
	// gitHubWait is one look in all. A CLI gives a tool call a minute, and the
	// cloud may have to be asked after it.
	gitHubWait = 15 * time.Second

	errNoGitHub   = errors.New("the run has no pull request it can read from here")
	errGitHubSlow = errors.New("GitHub took too long")
)

// gitHub reads the run's own pull request with the credential the run's
// checkout is cloned and pushed with. It is kept in this process: no agent
// process is given it. Nothing read here decides anything. A merge, a done
// stamp, a review's verdict and a pull request on the task's record are the
// cloud's, which asks GitHub itself.
type gitHub struct {
	s           *session
	api         *githubapi.PRAPI
	client      *http.Client
	owner, repo string
	looks       int       // under session.mu
	away        time.Time // under session.mu; until then it is not asked
}

// newGitHub is nil for a repository that is not on GitHub.
func newGitHub(s *session) *gitHub {
	owner, repo, ok := githubapi.ParseOwnerRepo(s.b.Repository.RemoteURL)
	if !ok {
		return nil
	}
	g := &gitHub{s: s, api: githubapi.NewPRAPI(), client: githubapi.NewConditionalClient(), owner: owner, repo: repo}
	g.client.Transport = reached{g, g.client.Transport}
	g.api.SetBaseURL(s.svc.cfg.GitHubAPI)
	return g
}

// reached notes a GitHub that does not answer.
type reached struct {
	g    *gitHub
	base http.RoundTripper
}

func (t reached) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	switch {
	case err != nil && req.Context().Err() == nil:
		t.g.gone()
	case err == nil && (resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests ||
		resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0"):
		t.g.gone()
	}
	return resp, err
}

func (g *gitHub) gone() {
	g.s.mu.Lock()
	g.away = time.Now().Add(awayFor)
	g.s.mu.Unlock()
}

// ownTask is the run's task, as the cloud last showed it.
type ownTask struct{ s *session }

func (t ownTask) Get(_ context.Context, _, taskID uuid.UUID) (domain.BoardTask, error) {
	task := t.s.snapshot().Task
	if task.ID != taskID {
		return domain.BoardTask{}, port.ErrNotFound
	}
	return task, nil
}

func (ownTask) SetTaskPullRequest(context.Context, uuid.UUID, string, int) error {
	return board.ErrLocalWriteRefused
}

func (ownTask) SetTaskMergeCommit(context.Context, uuid.UUID, string) error {
	return board.ErrLocalWriteRefused
}

// enter bounds one look and gives it the run's credential; "" is a look that
// is the cloud's: a run with no credential, a GitHub that is away, or a task
// record too old to say which pull request is the task's.
func (g *gitHub) enter(ctx context.Context) (context.Context, func(), string) {
	ctx, cancel := context.WithTimeoutCause(githubapi.WithClient(withSession(ctx, g.s), g.client), gitHubWait, errGitHubSlow)
	leave := func() {
		if errors.Is(context.Cause(ctx), errGitHubSlow) {
			g.gone()
		}
		cancel()
	}
	if g.s.stale() {
		return ctx, leave, ""
	}
	g.s.mu.Lock()
	token, old, away := g.s.token, time.Since(g.s.tokenAt) >= tokenFresh, time.Now().Before(g.away)
	g.s.mu.Unlock()
	if token == "" || away {
		return ctx, leave, ""
	}
	if old {
		if g.s.sync(ctx) != nil {
			// The cloud's slowness is not GitHub's.
			return ctx, cancel, ""
		}
		g.s.mu.Lock()
		if token = g.s.token; time.Since(g.s.tokenAt) >= tokenFresh {
			token = ""
		}
		g.s.mu.Unlock()
	}
	return ctx, leave, strings.TrimSpace(token)
}

// own says whether a call is about the run's own task; def is what no task
// named means.
func (s *session) own(arguments string, def bool) bool {
	var args struct {
		TaskID string `json:"task_id"`
	}
	if json.Unmarshal([]byte(arguments), &args) != nil {
		return false
	}
	ref := strings.TrimSpace(args.TaskID)
	if ref == "" {
		return def
	}
	task := s.snapshot().Task
	return strings.EqualFold(ref, task.ID.String()) || task.Key != "" && strings.EqualFold(ref, task.Key)
}

// whole notes a part of the pull request that could not be read.
type whole struct {
	port.PullRequestClient
	failed atomic.Bool
}

func noted[T any](w *whole, v T, err error) (T, error) {
	if err != nil {
		w.failed.Store(true)
	}
	return v, err
}

func (w *whole) ListPullRequestFiles(ctx context.Context, token, owner, repo string, number int) ([]port.PullRequestFile, error) {
	out, err := w.PullRequestClient.ListPullRequestFiles(ctx, token, owner, repo, number)
	return noted(w, out, err)
}

func (w *whole) ListPullRequestReviewComments(ctx context.Context, token, owner, repo string, number int) ([]port.PullRequestComment, error) {
	out, err := w.PullRequestClient.ListPullRequestReviewComments(ctx, token, owner, repo, number)
	return noted(w, out, err)
}

func (w *whole) ListIssueComments(ctx context.Context, token, owner, repo string, number int) ([]port.PullRequestComment, error) {
	out, err := w.PullRequestClient.ListIssueComments(ctx, token, owner, repo, number)
	return noted(w, out, err)
}

func (w *whole) PullRequestDiff(ctx context.Context, token, owner, repo string, number, maxBytes int) (string, bool, error) {
	out, cut, err := w.PullRequestClient.PullRequestDiff(ctx, token, owner, repo, number, maxBytes)
	out, err = noted(w, out, err)
	return out, cut, err
}

// pullRequest answers get_task_pull_request for the run's own task. Anything
// it cannot answer whole is for the cloud to, and so is what a record may be
// behind on: no pull request, or one that is not open.
func (g *gitHub) pullRequest(ctx context.Context, arguments string) (content string, ok, partial bool) {
	var args struct {
		IncludeDiff *bool `json:"include_diff"`
	}
	if g == nil || json.Unmarshal([]byte(arguments), &args) != nil || !g.s.own(arguments, true) {
		return "", false, false
	}
	ctx, leave, token := g.enter(ctx)
	defer leave()
	if token == "" {
		return "", false, false
	}
	read := &whole{PullRequestClient: g.api}
	prs := board.NewTaskPRService(board.TaskPRServiceDeps{
		Tasks: ownTask{g.s}, Repos: repositories{g.s.b.Repository}, PRs: read,
		Tokens: func(context.Context) (string, error) { return token, nil },
	})
	task := g.s.snapshot().Task
	pr, err := prs.PullRequest(ctx, task.RepositoryID, task.ID, args.IncludeDiff == nil || *args.IncludeDiff)
	if err != nil || read.failed.Load() {
		return "", false, true
	}
	if !pr.Known || pr.Merged || !strings.EqualFold(pr.State, "open") {
		return "", false, false
	}
	out, err := json.Marshal(pr)
	return string(out), err == nil, false
}

// keepFor is how long this look is answered from memory.
func (g *gitHub) keepFor() time.Duration {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	if g.looks++; g.looks > manyLooks {
		return heldTTL
	}
	return readTTL
}

func (g *gitHub) recorded(ctx context.Context, token string) (port.PullRequest, error) {
	task := g.s.snapshot().Task
	number := task.PRNumber
	if number <= 0 {
		number, _ = domain.ParsePullRequestNumber(task.PRURL)
	}
	if token == "" || number <= 0 {
		return port.PullRequest{}, errNoGitHub
	}
	return g.api.GetPullRequest(ctx, token, g.owner, g.repo, number)
}

// checks names the state of the pull request's checks; "" when they cannot be
// read.
func (g *gitHub) checks(ctx context.Context, arguments string) string {
	if g == nil || !g.s.own(arguments, false) {
		return ""
	}
	ctx, leave, token := g.enter(ctx)
	defer leave()
	pr, err := g.recorded(ctx, token)
	if err != nil || pr.HeadSHA == "" {
		return ""
	}
	state, err := g.api.ChecksState(ctx, token, g.owner, g.repo, pr.HeadSHA)
	if err != nil {
		return ""
	}
	return state
}

// open is the task's recorded pull request while it still takes the branch's
// pushes: there is nothing to ensure then.
func (g *gitHub) open(ctx context.Context) (string, bool) {
	if g == nil {
		return "", false
	}
	ctx, leave, token := g.enter(ctx)
	defer leave()
	pr, err := g.recorded(ctx, token)
	task := g.s.snapshot().Task
	if err != nil || pr.Merged || !strings.EqualFold(pr.State, "open") || pr.HeadRef != domain.TaskBranchName(task) {
		return "", false
	}
	return task.PRURL, true
}

// pipelineRead is the cloud's last answer about the task's pipeline and what
// GitHub's checks were right before it.
type pipelineRead struct {
	key, content, checks string
	until                time.Time
}

// hasPipeline says whether the cloud's answer is about a pipeline: that there
// is none yet changes without a check changing.
func hasPipeline(content string) bool {
	var doc struct {
		Status domain.PipelineStatus `json:"status"`
	}
	return json.Unmarshal([]byte(content), &doc) == nil && doc.Status != ""
}

// looked is what a call found without the cloud, and what its answer needs.
type looked struct {
	content string
	ok      bool
	// checks are GitHub's, seen before the cloud is asked: what changes
	// meanwhile must not look unchanged.
	checks string
	// keep is whether the cloud's answer may be kept.
	keep bool
}

// lookAtGitHub answers a read of the run's pull request or pipeline without
// the cloud, when GitHub can.
func (s *session) lookAtGitHub(ctx context.Context, name, key, arguments string) looked {
	out, gen := looked{keep: true}, s.generation()
	var until time.Time
	switch name {
	case pullRequestTool:
		var partial bool
		out.content, out.ok, partial = s.hub.pullRequest(ctx, arguments)
		out.keep = !partial
		if out.ok {
			until = time.Now().Add(s.hub.keepFor())
		}
	case pipelineTool:
		out.checks = s.hub.checks(ctx, arguments)
		s.mu.Lock()
		kept := s.pipeline
		s.mu.Unlock()
		if out.checks != "" && kept.key == key && kept.checks == out.checks && time.Now().Before(kept.until) {
			out.content, out.ok = kept.content, true
			if until = time.Now().Add(readTTL); until.After(kept.until) {
				until = kept.until
			}
		}
	}
	if out.ok {
		s.keep(gen, func() {
			var limit time.Time
			// What the answer rests on gets no older in memory.
			for _, seen := range []time.Time{s.snapAt, s.claimedAt} {
				if end := seen.Add(heldTTL); end.After(limit) {
					limit = end
				}
			}
			if until.After(limit) {
				until = limit
			}
			s.reads[key] = cachedRead{content: out.content, until: until}
		})
	}
	return out
}

// generation counts the run's writes: what was read before one ended is not
// kept after it.
func (s *session) generation() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen
}

func (s *session) keep(gen int, change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gen == gen {
		change()
	}
}

// forget drops what a write may have changed.
func (s *session) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gen++
	s.reads, s.pipeline = map[string]cachedRead{}, pipelineRead{}
}
