package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

type prepareParams struct {
	RepoURL string `json:"repo_url"`
	Dir     string `json:"dir"`
	Branch  string `json:"branch,omitempty"`
	Depth   int    `json:"depth,omitempty"`
	// GitHubToken is the company's GitHub connection, sent only for an
	// https://github.com/ remote. The runner hands it to git through the
	// environment for this one clone or fetch — never argv, never a file.
	GitHubToken string `json:"github_token,omitempty"`
}

type prepareResult struct {
	Path   string `json:"path"`
	Rel    string `json:"rel"`
	Branch string `json:"branch"`
	Head   string `json:"head"`
	Cloned bool   `json:"cloned"`
}

const prepareTimeout = 25 * time.Minute

// Workspaces puts a repository on a member's Mac (workspace.prepare) or makes
// a bare directory for a chat with no repository (workspace.ensure).
type Workspaces struct {
	tr port.RunnerTransport
}

var _ port.WorkspacePreparer = (*Workspaces)(nil)

// NewWorkspaces returns nil when there is no transport, so a local/OSS build
// keeps preparing checkouts locally, where that is correct: the checkout
// really is on this filesystem there.
func NewWorkspaces(tr port.RunnerTransport) *Workspaces {
	if tr == nil || !tr.Configured() {
		return nil
	}
	return &Workspaces{tr: tr}
}

func (w *Workspaces) Available() bool { return w != nil && w.tr != nil }

// Prepare clones or refreshes repoURL into dir on memberUID's Mac.
//
// When branch does not exist on origin yet, the first attempt fails
// `upstream` and this retries with no branch at all: the Mac clones the
// default and the CLI session on it cuts the task branch itself, the same
// two-attempt shape workspace.prepare's own doc describes.
func (w *Workspaces) Prepare(ctx context.Context, memberUID, repoURL, dir, branch string) (port.PreparedWorkspace, error) {
	if !w.Available() {
		return port.PreparedWorkspace{}, ErrNotConfigured
	}
	repoURL = strings.TrimSpace(repoURL)
	if repoURL == "" {
		return port.PreparedWorkspace{}, fmt.Errorf(
			"this repository has no remote_url on record, and a member's computer can only be handed a URL to clone — " +
				"re-import it from GitHub (or set its remote) before agents can work on it")
	}
	dir = strings.Trim(strings.TrimSpace(dir), "/")
	if dir == "" {
		return port.PreparedWorkspace{}, fmt.Errorf("workspace.prepare needs a directory to put the checkout in")
	}

	ctx, cancel := context.WithTimeout(ctx, prepareTimeout)
	defer cancel()

	token := w.gitHubToken(ctx, repoURL)
	out, err := w.call(ctx, memberUID, prepareParams{RepoURL: repoURL, Dir: dir, Branch: branch, GitHubToken: token})
	if err == nil {
		return out, nil
	}

	if branch == "" || !isUpstreamFailure(err) {
		return port.PreparedWorkspace{}, err
	}
	log.Info().Str("member", memberUID).Str("dir", dir).Str("branch", branch).
		Msg("the task branch is not on origin yet; preparing the default branch for the session to cut it from")
	out, retryErr := w.call(ctx, memberUID, prepareParams{RepoURL: repoURL, Dir: dir, GitHubToken: token})
	if retryErr != nil {
		return port.PreparedWorkspace{}, err
	}
	return out, nil
}

// gitHubToken is the company GitHub credential for a github.com https remote,
// or "" — for any other host, without a configured connection, or when
// reading it failed (the Mac then falls back to its own git login, which is
// what it did before this existed).
func (w *Workspaces) gitHubToken(ctx context.Context, repoURL string) string {
	client, ok := w.tr.(*Client)
	if !ok || client == nil || client.githubToken == nil || !IsGitHubHTTPS(repoURL) {
		return ""
	}
	token, err := client.githubToken(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("could not read the GitHub connection for a Mac clone; the Mac's own git login is used")
		return ""
	}
	return strings.TrimSpace(token)
}

// IsGitHubHTTPS reports an https remote on github.com — the only host the
// company's GitHub token is ever sent along for.
func IsGitHubHTTPS(repoURL string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(repoURL)), "https://github.com/")
}

type ensureParams struct {
	Dir string `json:"dir"`
}

type ensureResult struct {
	Rel string `json:"rel"`
}

const ensureTimeout = 30 * time.Second

func (w *Workspaces) Ensure(ctx context.Context, memberUID, dir string) (string, error) {
	if !w.Available() {
		return "", ErrNotConfigured
	}
	dir = strings.Trim(strings.TrimSpace(dir), "/")
	if dir == "" {
		return "", fmt.Errorf("workspace.ensure needs a directory to create")
	}

	ctx, cancel := context.WithTimeout(ctx, ensureTimeout)
	defer cancel()

	raw, err := w.tr.Do(ctx, memberUID, port.RunnerCall{Method: "workspace.ensure", Params: ensureParams{Dir: dir}})
	if err != nil {
		return "", err
	}
	var res ensureResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", fmt.Errorf("workspace.ensure returned something this build cannot read: %w", err)
	}
	rel := strings.TrimSpace(res.Rel)
	if rel == "" {
		return "", fmt.Errorf("workspace.ensure did not say where the directory landed")
	}
	return rel, nil
}

func (w *Workspaces) call(ctx context.Context, memberUID string, params prepareParams) (port.PreparedWorkspace, error) {
	raw, err := w.tr.Do(ctx, memberUID, port.RunnerCall{Method: "workspace.prepare", Params: params})
	if err != nil {
		return port.PreparedWorkspace{}, err
	}
	var res prepareResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return port.PreparedWorkspace{}, fmt.Errorf("workspace.prepare returned something this build cannot read: %w", err)
	}
	if strings.TrimSpace(res.Rel) == "" {
		return port.PreparedWorkspace{}, fmt.Errorf("workspace.prepare did not say where the checkout landed")
	}
	return port.PreparedWorkspace{
		Path:   res.Path,
		Rel:    res.Rel,
		Branch: res.Branch,
		Head:   res.Head,
		Cloned: res.Cloned,
	}, nil
}

func isUpstreamFailure(err error) bool {
	e, ok := ErrorOf(err)
	return ok && e.Code == CodeUpstream
}
