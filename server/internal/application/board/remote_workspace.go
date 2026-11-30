package board

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// The half of a board run that happens through the runner beside this process
// (local_run.go): whose computer it is, getting the task's checkout onto it,
// and parking the card when the runner is not there. A server never calls any
// of this.

// TaskAssigneeResolver answers whose computer a task's runs belong on.
type TaskAssigneeResolver interface {
	TaskAssignee(ctx context.Context, taskID uuid.UUID) (*string, error)
	AgentOwner(ctx context.Context, agentID uuid.UUID) (*string, error)
}

// SetRemoteWorkspaces wires the workspace preparer of the runner.
func (r *Runner) SetRemoteWorkspaces(w port.WorkspacePreparer) { r.workspaces = w }

// SetRemoteToolchainDetector wires toolchain.detect for a checkout that
// lives under the runner's root.
func (r *Runner) SetRemoteToolchainDetector(d port.RemoteToolchainDetector) { r.remoteToolchains = d }

// SetMemberResolution wires resolveMember.
func (r *Runner) SetMemberResolution(people TaskAssigneeResolver) { r.people = people }

// resolveMember decides whose computer a run happens on: the task's own
// assignee, then the agent's owner, and nobody else's.
func (r *Runner) resolveMember(ctx context.Context, taskID, agentID uuid.UUID) (string, error) {
	return resolveTaskMember(ctx, r.people, taskID, agentID)
}

func resolveTaskMember(ctx context.Context, people TaskAssigneeResolver, taskID, agentID uuid.UUID) (string, error) {
	if people != nil {
		if assignee, err := people.TaskAssignee(ctx, taskID); err != nil {
			log.Warn().Err(err).Str("task_id", taskID.String()).
				Msg("remote run: task assignee lookup failed, falling back to the agent owner")
		} else if assignee != nil && strings.TrimSpace(*assignee) != "" {
			return strings.TrimSpace(*assignee), nil
		}

		if owner, err := people.AgentOwner(ctx, agentID); err != nil {
			log.Warn().Err(err).Str("agent_id", agentID.String()).
				Msg("remote run: agent owner lookup failed, there is nobody else to ask")
		} else if owner != nil && strings.TrimSpace(*owner) != "" {
			return strings.TrimSpace(*owner), nil
		}
	}

	return "", domain.UnassignedRunError("this task")
}

// RemoteTaskDirRe keeps a repository name to what the Mac will accept as one
// path segment (its own rule: no separators, no leading dash, because these
// names become git argv). Sanitising here rather than discovering the
// refusal on the far end means the error, when there is one, is about the
// repository and not about a regular expression in another repository.
var RemoteTaskDirRe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// RemoteTaskDir is the path under the Mac's repos folder for one task —
// <sanitized repo>/task-<id>, the same shape the local path uses
// (<workspace_root>/task-<id>) with the repository name added: a person
// opening that folder in Finder should be able to tell whose code they are
// looking at.
func RemoteTaskDir(repo domain.Repository, task domain.BoardTask) string {
	return remoteRepoName(repo) + "/task-" + task.ID.String()
}

func remoteRepoName(repo domain.Repository) string {
	name := RemoteTaskDirRe.ReplaceAllString(strings.TrimSpace(repo.Name), "-")
	name = strings.Trim(name, "-.")
	if name == "" || !isSafeLeadingChar(name[0]) {
		name = "repo-" + repo.ID.String()
	}
	return name
}

func isSafeLeadingChar(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// detectRemoteToolchain asks member's Mac what the checkout in workspace
// (relative — the Rel a PreparedWorkspace returned) declares it needs.
// Errors are logged and the run continues on the Mac's own defaults: this is
// exactly where every remote run has been until now, so the worst case of
// this call going wrong is the status quo rather than a stalled dispatch.
func (r *Runner) detectRemoteToolchain(ctx context.Context, member, workspace string) map[string]string {
	if r.remoteToolchains == nil || !r.remoteToolchains.Available() {
		return nil
	}
	env, err := r.remoteToolchains.Detect(ctx, member, workspace)
	if err != nil {
		log.Warn().Err(err).Str("member", member).Str("workspace", workspace).
			Msg("toolchain: this member's computer could not be read for version pins; the session runs on its own defaults")
		return nil
	}
	return env
}

// prepareRemoteWorkspace clones the task's repository onto member's Mac and
// returns where it landed.
//
// The BRANCH is where remote and local genuinely differ. Locally,
// EnsureTaskWorkspace cuts feature/<key> from origin/<default> when it does
// not exist. The Mac deliberately will not: it clones and checks out, and
// everything else — branching, committing, pushing — belongs to the CLI
// session, because that is where the task's judgement is. So the first run
// of a task is handed the default branch and the session cuts the branch
// itself; the second run finds the branch on origin and gets it.
func (r *Runner) prepareRemoteWorkspace(ctx context.Context, member string, repo domain.Repository, task domain.BoardTask) (port.PreparedWorkspace, error) {
	remote := strings.TrimSpace(repo.RemoteURL)
	if remote == "" {
		return port.PreparedWorkspace{}, fmt.Errorf(
			"repository %q has no remote_url on record, and a member's computer can only be given a URL to clone — "+
				"re-import it from GitHub (or set its remote) before agents can work on it", repo.Name)
	}

	dir := RemoteTaskDir(repo, task)
	branch := domain.TaskBranchName(task)
	prepared, err := r.workspaces.Prepare(ctx, member, remote, dir, branch)
	if err != nil {
		return port.PreparedWorkspace{}, err
	}
	log.Info().
		Str("task_key", task.Key).
		Str("member", member).
		Str("workspace", prepared.Rel).
		Str("branch", prepared.Branch).
		Bool("cloned", prepared.Cloned).
		Msg("task workspace prepared on the assignee's computer")
	return prepared, nil
}

// parkOnRunner ends a run that could not happen because the assignee's computer
// is not connected, and leaves the card waiting rather than failed.
//
// The run is recorded as COMPLETED rather than failed, for the same reason
// the quota park is: nothing failed. Failing would spend one of the task's
// three consecutive-failure lives on somebody's lid being shut, and would
// put "the run failed" on a task that has not started.
func (r *Runner) parkOnRunner(ctx context.Context, job RunJob, run domain.TaskAgentRun, agentRec domain.Agent, block *domain.RunnerBlock) error {
	run.Status = domain.TaskAgentRunStatusCompleted
	run.Summary = truncateHead(block.BoardDetail(), 500)

	pctx, cancelPersist := persistCtx(ctx)
	defer cancelPersist()
	if _, err := r.runs.Update(pctx, run); err != nil {
		log.Warn().Err(err).Str("task_id", job.Task.ID.String()).
			Msg("recording the offline-runner park on the run row failed")
	}

	if r.blocker != nil {
		previous, err := r.blocker.BlockOnResource(pctx, job.RepositoryID, job.Task.ID,
			domain.ResourceRunnerNotAttached, run.Summary)
		if err != nil {
			log.Warn().Err(err).Str("task_id", job.Task.ID.String()).
				Msg("parking a task on the assignee's offline computer failed")
		} else if r.parks != nil {
			r.parks.Record(pctx, job.RepositoryID, job.Task, previous,
				domain.ResourceRunnerNotAttached, domain.MoveReasonRunnerOffline)
		}
	}
	log.Info().
		Str("task_id", job.Task.ID.String()).
		Str("task_key", job.Task.Key).
		Str("agent", agentRec.Name).
		Bool("not_ready", block.NotReady).
		Msg("task parked: the assignee's computer is not connected")
	return nil
}

// maxConsecutiveRunnerParks is how many times in a row one task may park on
// an absent Mac before the next park becomes a plain failure — the same
// livelock brake maxConsecutiveQuotaParks is, needed for a stronger reason
// here: this park has no clock at all. Higher than the quota's five, because
// an offline laptop is ordinary and a spent subscription is not: a person on
// a two-day trip should find their tasks waiting, not failed. Twenty parks
// at the sweeper's five-minute interval is most of two hours of continuous
// absence before anything is called a failure.
const maxConsecutiveRunnerParks = 20

// runnerParkSummaryPrefixes is the opening of EVERY sentence
// RunnerBlock.BoardDetail can return, and it has to be every one of them —
// see runnerParkStreak.
var runnerParkSummaryPrefixes = []string{
	"Waiting for the assignee's computer",
	"The assignee's computer is connected but still starting up",
}

func isRunnerParkSummary(summary string) bool {
	summary = strings.TrimSpace(summary)
	for _, prefix := range runnerParkSummaryPrefixes {
		if strings.HasPrefix(summary, prefix) {
			return true
		}
	}
	return false
}

// runnerParkStreak counts how many of the task's most recent runs — newest
// first, current run excluded — parked on an absent Mac, stopping at the
// first run that did anything else. A park leaves no distinguishing column
// on task_agent_runs, so the marker is the summary parkOnRunner wrote.
func runnerParkStreak(prevRuns []domain.TaskAgentRun, currentRunID string) int {
	streak := 0
	for _, prev := range prevRuns {
		if prev.ID.String() == currentRunID {
			continue
		}
		if !isRunnerParkSummary(prev.Summary) {
			return streak
		}
		streak++
	}
	return streak
}

// parkOrGiveUpOnRunner is parkOnRunner with the livelock brake in front of
// it, called from both places a remote run can discover the Mac is absent:
// the workspace prepare (before the session starts) and the executor's
// Execute (after it has).
func (r *Runner) parkOrGiveUpOnRunner(
	ctx context.Context,
	job RunJob,
	run domain.TaskAgentRun,
	agentRec domain.Agent,
	block *domain.RunnerBlock,
	fail func(error) error,
) error {
	var prevRuns []domain.TaskAgentRun
	if r.runs != nil {
		if rows, err := r.runs.ListByTask(ctx, job.Task.ID, quotaParkHistoryDepth); err != nil {
			log.Warn().Err(err).Str("task_id", job.Task.ID.String()).
				Msg("offline-runner park: previous run lookup failed, parking without checking the cap")
		} else {
			prevRuns = rows
		}
	}
	if streak := runnerParkStreak(prevRuns, run.ID.String()); streak >= maxConsecutiveRunnerParks {
		log.Warn().Str("task_id", job.Task.ID.String()).Int("consecutive_parks", streak).
			Msg("offline-runner park cap reached, failing the run instead of parking it again")
		return fail(runnerParkGiveUp(streak, block))
	}
	return r.parkOnRunner(ctx, job, run, agentRec, block)
}

func runnerParkGiveUp(streak int, block *domain.RunnerBlock) error {
	return fmt.Errorf(
		"this task has waited for the assignee's computer %d times in a row without a run starting (%v). "+
			"Failing it instead of waiting again: either that person has not opened the TaskTrooper desktop app "+
			"in a long stretch, or the card is assigned to somebody who no longer has a machine on this workspace",
		streak, block)
}
