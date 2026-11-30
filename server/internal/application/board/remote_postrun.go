package board

import (
	"context"
	"errors"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/application/prompt"
	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// The post-run half of a run on a member's computer — verify, commit, push,
// pull request, hand-off — done by the board through the member's computer
// (port.RemoteCheckouts) when that computer's local executor serves it. A
// computer that does not (an older desktop app, no executor) leaves the run
// exactly as before: the session commits and pushes itself and the board
// skips the post-run half.

type remotePostRun struct {
	checkouts port.RemoteCheckouts
}

// SetRemoteCheckouts wires the post-run calls to a member's computer. Nil (or
// a checkouts value that is not Available) keeps every remote run on today's
// path.
func (r *Runner) SetRemoteCheckouts(c port.RemoteCheckouts) { r.postRun.checkouts = c }

// remoteCheckout is a remote run's checkout on a computer that answered the
// post-run probe.
type remoteCheckout struct {
	checkouts port.RemoteCheckouts
	member    string
	workspace string
	repoURL   string
	// branch is what the board commits and pushes onto: the task branch,
	// cut on the computer from what is checked out when it is not there yet.
	branch string
	// head is the commit the checkout stood on when the run started.
	head string
	// pushes is whether this run's column hands the commit and push to the
	// board at all (commit_on_finish, on a task that publishes a branch).
	pushes bool
}

var remoteVerifyUnavailableKey = prompt.Define("board.remote_verify_unavailable", remoteVerifyUnavailableInput{Reason: "the computer went offline"})

type remoteVerifyUnavailableInput struct{ Reason string }

// probeRemoteCheckout asks the member's computer for git.status on the
// prepared checkout. Any failure — unsupported_method from an older runner,
// not_ready without a local executor, anything else — means the board does
// not drive the post-run half for this run.
func (r *Runner) probeRemoteCheckout(ctx context.Context, member string, prepared port.PreparedWorkspace, repo domain.Repository, task domain.BoardTask, wf domain.Workflow) *remoteCheckout {
	checkouts := r.postRun.checkouts
	if checkouts == nil || !checkouts.Available() {
		return nil
	}
	status, err := checkouts.Status(ctx, member, prepared.Rel)
	if err != nil {
		log.Info().Err(err).Str("task_key", task.Key).Str("member", member).
			Msg("remote run: this computer does not serve the post-run half; the session commits and pushes itself")
		return nil
	}
	log.Debug().Str("task_key", task.Key).Str("member", member).Str("branch", status.Branch).
		Bool("clean", status.Clean).Msg("remote run: the board verifies, commits and pushes this checkout")
	return &remoteCheckout{
		checkouts: checkouts,
		member:    member,
		workspace: prepared.Rel,
		repoURL:   repo.RemoteURL,
		branch:    domain.TaskBranchName(task),
		head:      status.Head,
		pushes:    task.TaskType.PublishesBranch() && wf.Has(task.Column, domain.BehaviourCommitOnFinish),
	}
}

// platformBranch is TaskExecution.PlatformBranch: the branch the board
// pushes after the turn, or "" when the session must push itself.
func (co *remoteCheckout) platformBranch() string {
	if co == nil || !co.pushes {
		return ""
	}
	return co.branch
}

func (co *remoteCheckout) changes() taskChanges { return remoteChanges{co: co} }

// remoteChanges is taskChanges read through git.diff on the member's
// computer.
type remoteChanges struct{ co *remoteCheckout }

func (c remoteChanges) TaskDiff(ctx context.Context) (string, error) {
	diff, err := c.co.checkouts.Diff(ctx, c.co.member, c.co.workspace, port.CheckoutDiffQuery{})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(diff.Stat + "\n\n" + diff.Patch), nil
}

func (c remoteChanges) TaskChangedFiles(ctx context.Context) ([]string, error) {
	diff, err := c.co.checkouts.Diff(ctx, c.co.member, c.co.workspace, port.CheckoutDiffQuery{NameOnly: true})
	if err != nil {
		return nil, err
	}
	return diff.Files, nil
}

// verifyAndFixAt is verifyAndFix on whichever machine holds the checkout.
func (r *Runner) verifyAndFixAt(
	ctx context.Context,
	job RunJob,
	agentRec domain.Agent,
	history []domain.Message,
	resp domain.AgentResponse,
	model string,
	policy domain.ToolPolicy,
	workspace string,
	co *remoteCheckout,
) (domain.AgentResponse, bool, *domain.QuotaBlock, advisoryChecks) {
	if co == nil {
		return r.verifyAndFix(ctx, job, agentRec, history, resp, model, policy, workspace)
	}
	return r.verifyAndFixWith(ctx, job, agentRec, history, resp, model, policy, r.remoteVerifyCheck(ctx, job, agentRec, co))
}

// remoteVerifyCheck runs each pass on the member's computer. The advisory
// checks a local hand-off runs afterwards are not run for a remote checkout.
// A pass that could not happen at all (the computer went away, the executor
// failed) is an unverified pass rather than a red build: no fix round can
// repair the tunnel.
func (r *Runner) remoteVerifyCheck(ctx context.Context, job RunJob, agentRec domain.Agent, co *remoteCheckout) verifyCheck {
	repo := r.verifyRepository(ctx, job)
	coverage, mutation := repo.EffectiveCoverageGate(""), repo.EffectiveMutationGate("")
	req := port.RemoteVerify{
		Workspace:     co.workspace,
		Commands:      r.requiredVerifyCommands(ctx, job, agentRec, co.changes()),
		VerifyCommand: repo.VerifyCommand,
		Coverage:      port.RemoteQualityGate{Enabled: coverage.Enabled, Threshold: coverage.Threshold},
		Mutation:      port.RemoteQualityGate{Enabled: mutation.Enabled, Threshold: mutation.Threshold},
		Env:           registry.SessionEnvFromContext(ctx),
	}
	return func(ctx context.Context) (bool, string, advisoryChecks) {
		result, err := co.checkouts.Verify(ctx, co.member, req, nil)
		if err != nil {
			log.Warn().Err(err).Str("task_id", job.Task.ID.String()).Str("member", co.member).
				Msg("remote verification could not run; the hand-off goes on unverified")
			return true, remoteVerifyUnavailableKey.Render(remoteVerifyUnavailableInput{Reason: truncateHead(err.Error(), 300)}), advisoryChecks{}
		}
		return result.Passed, result.Report, advisoryChecks{}
	}
}

// remoteHandOff is the commit_on_finish block for a remote checkout: commit
// and push on the member's computer, the pull request through the API, then
// the same hand-off a local run makes.
func (r *Runner) remoteHandOff(ctx context.Context, job RunJob, wf domain.Workflow, agentRec domain.Agent, summary string,
	co *remoteCheckout, usage *registry.ToolUsage, buildVerified bool, sendBackReason string) {
	pushRefused := false
	if job.Task.TaskType.PublishesBranch() {
		message := r.writeCommitMessage(ctx, commitDetails{
			TaskKey:   job.Task.Key,
			Title:     job.Task.Title,
			Summary:   summary,
			AgentName: agentRec.Name,
			Writer:    agentWriterModel(agentRec),
		})
		pushed, err := co.checkouts.CommitPush(ctx, co.member, port.RemoteCommitPush{
			Workspace: co.workspace, Message: message, Branch: co.branch, RepoURL: co.repoURL,
		})
		switch {
		case errors.Is(err, domain.ErrGitHubWorkflowScope):
			pushRefused = true
			r.parkOnWorkflowScope(ctx, job)
		case err != nil:
			log.Warn().Err(err).Str("task_id", job.Task.ID.String()).Str("member", co.member).
				Msg("remote task checkout commit/push failed")
		default:
			r.ensureRemotePR(ctx, job, pushed.Subject)
		}
	}
	switch {
	case pushRefused:
		log.Info().Str("task_id", job.Task.ID.String()).Msg("hand-off: push refused for a workflow file, task parked for a token")
	case buildVerified:
		r.advanceOnChanges(ctx, job, wf, co.changes(), usage)
		if !r.blockOnPendingQuestions(ctx, job) {
			r.advanceToAnalizReview(ctx, job, wf, usage)
		}
	case r.sendBackForRevision(ctx, job, wf, "", sendBackReason):
		log.Info().Str("task_id", job.Task.ID.String()).Str("reason", sendBackReason).
			Msg("hand-off: verification failed, task sent back for revision")
	default:
		log.Info().Str("task_id", job.Task.ID.String()).Str("reason", sendBackReason).
			Msg("hand-off: verification failed, task stays in the working column")
	}
}

func (r *Runner) ensureRemotePR(ctx context.Context, job RunJob, title string) string {
	prURL, err := r.local.EnsurePR(ctx, title)
	if err != nil {
		log.Warn().Err(err).Str("task_id", job.Task.ID.String()).Msg("the task's pull request could not be opened")
	}
	return prURL
}

// remoteReviewPRContext is reviewPRContext for a task whose branch was pushed
// from a member's computer. Best effort: without a pull request the reviewer
// still gets the run, as a local checkout with no origin does.
func (r *Runner) remoteReviewPRContext(ctx context.Context, job RunJob) string {
	prURL := r.ensureRemotePR(ctx, job, job.Task.Title)
	if prURL == "" {
		return ""
	}
	return reviewPRContextMessage(prURL)
}
