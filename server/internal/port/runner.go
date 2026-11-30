package port

import (
	"context"
	"encoding/json"
	"time"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// RunnerCall is one RPC to a member's Mac, carried by the control plane's
// runner tunnel.
//
// The wire lives in adapter/runner; this is the shape the application and the
// executors are allowed to know about, so nothing above the adapter layer has
// to import an HTTP client to ask a laptop to do something.
type RunnerCall struct {
	// Method is one of the runner's own (claude.run, opencode.run, cursor.run,
	// workspace.prepare, workspace.ensure, toolchain.detect,
	// preflight.report, and agent.run/llm.complete, which the runner forwards
	// to the local executor). The list is NOT duplicated as constants here — an
	// unknown method comes back as `unsupported_method` from the Mac, the
	// program that actually owns the list.
	Method string
	// Params is marshalled straight into the request line.
	Params any
	// ParamsOwnID says this method's own grammar uses `id` for something
	// other than the transport's own call id, so the transport must not
	// splice its id over it.
	ParamsOwnID bool
	// OnOutput receives each streamed `output` event as it arrives. nil
	// discards them, which is what a short call wants; claude.run,
	// opencode.run and cursor.run are why this field exists at all.
	OnOutput func(stream, data string)
	// OnEvent receives each streamed `event` frame's payload as it arrives:
	// the local executor's agent.run reports its run (step, tool_call,
	// tool_result, text, usage) this way rather than as CLI output lines.
	// nil discards them.
	OnEvent func(payload json.RawMessage)
	// ResumeKey names the work a streamed call does, the same each time that
	// work is dispatched again (domain.TaskExecution.ResumeKey). With one, the
	// transport first asks the member's computer about the call it last
	// started under the key, and attaches to it while it runs or has just
	// finished instead of starting another. Empty for a call nothing later
	// continues.
	ResumeKey string
	// ResumeAfterRead reads a resumed run from the first frame the earlier
	// dispatch did not read, for a caller that already kept what it read
	// (agent.run's usage and steps). Otherwise a resumed run is read from its
	// first frame, for a caller that reassembles the whole run from its
	// stream (the CLIs).
	ResumeAfterRead bool
}

// RunnerTransport carries a call to the Mac of one member of this pod's one
// tenant. The tenant is fixed (company.Settings.CompanyTenantID) rather than
// a parameter: a pod serves exactly one company.
//
// A call to a member with no Mac attached comes back as *domain.RunnerBlock,
// which the board parks on rather than fails — see domain/runner_block.go.
type RunnerTransport interface {
	Do(ctx context.Context, memberUID string, call RunnerCall) (json.RawMessage, error)
	// Configured reports whether there is a control plane to reach a Mac
	// through at all. False on the local/OSS edition, where a claude_code (or
	// opencode/cursor_agent) agent runs in this same process and there is
	// nothing to forward to.
	Configured() bool
}

// RunnerCapabilities is what a member's runner says about itself in its
// preflight.report: durable runs (`run.attach` and `run.status`), and the
// tools its local surface serves a CLI run of its own (`local_tools`).
type RunnerCapabilities struct {
	DurableRuns bool
	LocalTools  []string
	// BoardRuns: the computer carries board runs out on its own (board.offer).
	BoardRuns bool
}

// RunnerCapabilityReader reads a member's RunnerCapabilities. An older runner
// reports neither and keeps the behaviour from before them.
type RunnerCapabilityReader interface {
	Capabilities(ctx context.Context, memberUID string) (RunnerCapabilities, error)
}

// RunnerRunRef is a durable call this server started on a member's computer
// and has not seen finish.
type RunnerRunRef struct {
	CallID    string
	MemberUID string
	Method    string
	StartedAt time.Time
	// LastSeq is the last frame this server read before it lost the run.
	LastSeq int64
}

// RunnerRunLedger keeps a RunnerRunRef per RunnerCall.ResumeKey for the
// tenant on the context, where every replica and the next process can read
// it: a re-dispatch of the work may land anywhere.
type RunnerRunLedger interface {
	Remember(ctx context.Context, key string, ref RunnerRunRef) error
	Lookup(ctx context.Context, key string) (RunnerRunRef, bool, error)
	// Forget drops the key only while it still names callID.
	Forget(ctx context.Context, key, callID string) error
}

// RunnerFailure is a refusal from the far end of a RunnerTransport call: the
// runner's own code, or the local executor's (budget_exhausted,
// rate_limited, timeout, …) for a call the runner forwards to it, with the
// error object exactly as it was sent. Read it with errors.As.
type RunnerFailure interface {
	error
	FailureCode() string
	FailureMessage() string
	FailureDetail() json.RawMessage
}

// PreparedWorkspace is where a repository landed on somebody's Mac.
type PreparedWorkspace struct {
	// Path is absolute ON THE MAC. Worth recording (so a person can find the
	// checkout) and worth nothing else: no code in this process may open it.
	Path string
	// Rel is the same place relative to that Mac's workspace root, and is the
	// only form claude.run/opencode.run/cursor.run accept. Everything
	// downstream passes this as the executor's WorkDir.
	Rel string
	// Branch is what is actually checked out, which is not always what was
	// asked for: a task branch that does not exist on origin yet cannot be
	// checked out, and the session cuts it itself.
	Branch string
	// Head is the commit the checkout is on.
	Head string
	// Cloned is true when this call created the checkout rather than
	// refreshing one that was already there.
	Cloned bool
}

// WorkspacePreparer puts a repository on the machine that is going to edit
// it: the assignee's computer, reached through the runner tunnel.
type WorkspacePreparer interface {
	// Prepare clones or refreshes repoURL into dir (relative, one or more
	// safe path segments) on memberUID's Mac and checks out branch. An empty
	// branch means the remote's default.
	Prepare(ctx context.Context, memberUID, repoURL, dir, branch string) (PreparedWorkspace, error)
	// Ensure creates (or reuses) a bare directory under the Mac's own
	// workspace root, for a chat that has no repository — agent-<id> or
	// session-<id>. Returns the directory's Rel form.
	Ensure(ctx context.Context, memberUID, dir string) (string, error)
	// Available reports whether workspaces can be prepared remotely at all.
	// False keeps the local git path exactly as it was.
	Available() bool
}

// RemoteToolchainDetector asks the machine that HOLDS a checkout what that
// checkout declares it needs — port.ToolchainDetector's counterpart for a
// workspace that lives on somebody's Mac rather than this filesystem. A
// separate interface because the question needs a member to address, not
// just a path.
type RemoteToolchainDetector interface {
	// Detect returns the environment for a session in workspace (relative,
	// the Rel a PreparedWorkspace returned) on memberUID's Mac. An empty map
	// is a complete answer — the checkout declares nothing — and must not be
	// turned into a default.
	Detect(ctx context.Context, memberUID, workspace string) (map[string]string, error)
	// Available reports whether detection can be asked for at all. False
	// leaves the local resolver exactly as it was.
	Available() bool
}

// RemoteQualityGate is one of the repository's quality bars, sent with a
// verification pass so the computer measures it as the board would.
type RemoteQualityGate struct {
	Enabled bool
	// Threshold is a percentage; 0 is the board's default bar.
	Threshold float64
}

// RemoteVerify is one verification pass of a checkout on a member's
// computer, its checks picked as a board run picks them: Commands (the
// project model's required checks) when there are any, else VerifyCommand,
// else what the checkout's own build files declare.
type RemoteVerify struct {
	// Workspace is the checkout's Rel form (PreparedWorkspace.Rel).
	Workspace     string
	Commands      []domain.LocalCommand
	VerifyCommand string
	Coverage      RemoteQualityGate
	Mutation      RemoteQualityGate
	// Env is the run's session environment (the toolchain the computer
	// resolved for the checkout).
	Env map[string]string
}

// RemoteVerifyResult is the pass's verdict. A failing build is a verdict,
// not an error: Passed is false and Report is what a fix round is handed.
type RemoteVerifyResult struct {
	Passed bool
	// Report is the failure report, or on a pass the notes it carries
	// (unverified stages, coverage figures).
	Report     string
	DurationMS int64
}

// RemoteCommitPush commits a checkout on a member's computer onto Branch and
// pushes it. RepoURL decides whether the company's GitHub connection rides
// along: only for an https://github.com/ remote.
type RemoteCommitPush struct {
	Workspace string
	Message   string
	Branch    string
	RepoURL   string
}

// RemoteCheckouts is the post-run half of a board run whose checkout lives
// on a member's computer: the runner forwards each call to that computer's
// local executor, so the build, the tests and the git credentials stay
// there while the board keeps the decisions.
type RemoteCheckouts interface {
	// Verify streams the pass's verify_stage and verify_output events to
	// onEvent (nil discards them).
	Verify(ctx context.Context, memberUID string, req RemoteVerify, onEvent func(payload json.RawMessage)) (RemoteVerifyResult, error)
	Status(ctx context.Context, memberUID, workspace string) (CheckoutStatus, error)
	Diff(ctx context.Context, memberUID, workspace string, query CheckoutDiffQuery) (CheckoutDiff, error)
	// CommitPush fails wrapping domain.ErrGitHubWorkflowScope when GitHub
	// refused the push for a change to .github/workflows.
	CommitPush(ctx context.Context, memberUID string, req RemoteCommitPush) (CheckoutPushResult, error)
	// Available is false without a control plane to reach a computer
	// through; every remote post-run step is then skipped.
	Available() bool
}

// BranchPullRequestOpener opens or finds a branch's pull request from the
// hosting provider's API alone, for a task whose checkout is not on this
// host.
type BranchPullRequestOpener interface {
	// EnsureBranchPullRequest returns the open pull request for branch, or
	// opens one against the repository's default branch.
	EnsureBranchPullRequest(ctx context.Context, token, owner, repo, branch, title string) (string, error)
	BranchHeadSHA(ctx context.Context, token, owner, repo, branch string) (string, error)
}
