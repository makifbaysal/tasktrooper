package core

import (
	"strings"

	"github.com/makifbaysal/tasktrooper/server/internal/application/prompt"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// RemoteWorkspaceNoteInput is remote_workspace_note.md's data — see
// catalog/system/prompts/cli/remote_workspace_note.md and its README's rule
// that no LLM-facing prose lives in Go.
type RemoteWorkspaceNoteInput struct {
	Branch string
	// PlatformBranch picks the note's variant: set, the board verifies,
	// commits and pushes the checkout onto it after the turn; empty, the
	// session must commit and push itself.
	PlatformBranch string
	PRTools        string
}

var remoteWorkspaceNoteKey = prompt.Define("cli.remote_workspace_note", RemoteWorkspaceNoteInput{
	Branch:         "feature/tt-123",
	PlatformBranch: "feature/tt-123",
	PRTools:        "get_task_pull_request, comment_on_pull_request, merge_task_pull_request",
})

// RemoteTaskPRTools is every PR tool a remote run keeps: each resolves
// owner/repo from the repository record (see application/board/taskpr.go's
// ownerRepo) rather than from a local git origin, so none of them needs the
// pod's own filesystem. commit_task_changes is deliberately absent — the
// commit and push of a checkout on the member's computer happen there (by
// the session, or by the board through the runner), and a tool that tried
// to commit a checkout on THIS host would be committing the wrong machine's
// (nonexistent) copy.
var RemoteTaskPRTools = []string{"get_task_pull_request", "comment_on_pull_request", "merge_task_pull_request"}

// RemoteWorkspaceNote renders the fact sheet a remote run's system prompt
// carries: which branch this checkout is on, who commits and pushes it
// (platformBranch set: the board, after the turn; empty: the session), and
// which PR tools remain reachable.
func RemoteWorkspaceNote(branch, platformBranch string) string {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		branch = "the task branch"
	}
	return remoteWorkspaceNoteKey.Render(RemoteWorkspaceNoteInput{
		Branch:         branch,
		PlatformBranch: strings.TrimSpace(platformBranch),
		PRTools:        strings.Join(RemoteTaskPRTools, ", "),
	})
}

// WithRemoteWorkspaceNote appends RemoteWorkspaceNote to systemPrompt, or
// returns it unchanged for an empty prompt (a resumed session, which already
// holds it from its first turn). A chat passes no platformBranch.
func WithRemoteWorkspaceNote(systemPrompt, branch, platformBranch string) string {
	if strings.TrimSpace(systemPrompt) == "" {
		return systemPrompt
	}
	return systemPrompt + "\n\n" + RemoteWorkspaceNote(branch, platformBranch)
}

// RemoteSessionEnv filters a TaskExecution/ChatExecution's Env down to
// domain.SessionEnvAllowed names for a remote run's `env` wire parameter —
// the same allowlist the local executor's domain.SessionEnv applies, kept as
// a map here because the wire (claude.run/opencode.run/cursor.run) takes
// `env` as a JSON object, not exec's "NAME=value" argv form.
func RemoteSessionEnv(env map[string]string) (allowed map[string]string, refused []string) {
	if len(env) == 0 {
		return nil, nil
	}
	allowed = make(map[string]string, len(env))
	for name, value := range env {
		if domain.SessionEnvAllowed(name) {
			allowed[name] = value
		} else {
			refused = append(refused, name)
		}
	}
	if len(allowed) == 0 {
		return nil, refused
	}
	return allowed, refused
}
