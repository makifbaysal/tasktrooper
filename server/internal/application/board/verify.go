package board

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/application/activity"
	"github.com/makifbaysal/tasktrooper/server/internal/application/agent"
	"github.com/makifbaysal/tasktrooper/server/internal/application/prompt"
	"github.com/makifbaysal/tasktrooper/server/internal/application/toolchain"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/platform/childenv"
	"github.com/makifbaysal/tasktrooper/server/internal/platform/hostshell"
	"github.com/rs/zerolog/log"
)

const defaultStageTimeout = 5 * time.Minute

func hasNPMScript(dir, script string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "package.json")) //
	if err != nil {
		return false
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return false
	}
	_, ok := pkg.Scripts[script]
	return ok
}

// The second return is the last round's verdict and the hand-off depends on it.
// The fourth is the advisory quality checks this repository does not enforce:
// the caller runs them after the hand-off instead of holding it on them.
func (r *Runner) verifyAndFix(
	ctx context.Context,
	job RunJob,
	agentRec domain.Agent,
	history []domain.Message,
	resp domain.AgentResponse,
	model string,
	policy domain.ToolPolicy,
	workspace string,
) (domain.AgentResponse, bool, *domain.QuotaBlock, advisoryChecks) {
	repo := r.verifyRepository(ctx, job)
	required := r.requiredVerifyCommands(ctx, job, agentRec, workspaceChanges{git: r.git, workspace: workspace})
	return r.verifyAndFixWith(ctx, job, agentRec, history, resp, model, policy, localVerifyCheck(workspace, repo, required))
}

// verifyCheck is one verification pass of a run's checkout: whether it
// passed, the report a fix round is handed (or the notes a pass carries), and
// the advisory checks still owed after the hand-off.
type verifyCheck func(ctx context.Context) (bool, string, advisoryChecks)

// Coverage is measured only once the code compiles, and it reports instead of gating.
func localVerifyCheck(workspace string, repo domain.Repository, required []domain.LocalCommand) verifyCheck {
	return func(ctx context.Context) (bool, string, advisoryChecks) {
		ok, report := runVerification(ctx, workspace, repo, required)
		if !ok {
			return false, report, advisoryChecks{}
		}
		notes, deferred := enforcedQualityChecks(ctx, workspace, repo)
		return true, appendVerifyNotes(report, notes), deferred
	}
}

func appendVerifyNotes(report string, notes []string) string {
	for _, note := range notes { //
		if note != "" {
			report = strings.TrimSpace(report + "\n" + note)
		}
	}
	return report
}

func (r *Runner) verifyRepository(ctx context.Context, job RunJob) domain.Repository {
	repo, cached := runRepositoryFrom(ctx)
	if !cached && r.projects != nil {
		fetched, err := r.projects.ResolveRepository(ctx, job.RepositoryID)
		if err != nil {
			log.Warn().Err(err).Str("repository_id", job.RepositoryID.String()).Msg("resolve repository for verification failed; using defaults")
		} else {
			repo = fetched
		}
	}
	return repo
}

// verifyAndFixWith is verifyAndFix around any check: the fix rounds go
// through the agent loop either way, which reaches wherever the run executes.
func (r *Runner) verifyAndFixWith(
	ctx context.Context,
	job RunJob,
	agentRec domain.Agent,
	history []domain.Message,
	resp domain.AgentResponse,
	model string,
	policy domain.ToolPolicy,
	check verifyCheck,
) (domain.AgentResponse, bool, *domain.QuotaBlock, advisoryChecks) {
	attempts := r.verifyFixAttempts
	if attempts <= 0 {
		attempts = 2
	}
	rec := activity.FromContext(ctx)
	headLen := len(history)
	for attempt := 0; ; attempt++ {
		if rec != nil {
			rec.Step("build_verification_start", map[string]any{"attempt": attempt + 1})
		}
		ok, failReport, deferred := check(ctx)
		if ok {
			if attempt > 0 {
				log.Info().Str("task_id", job.Task.ID.String()).Int("fix_rounds", attempt).Msg("verification passed after fixes")
			}
			if rec != nil {
				rec.Step("build_verification_passed", map[string]any{
					"attempt": attempt + 1, "unverified": failReport,
				})
			}
			if failReport != "" {
				note := "\n\n[verification] " + failReport
				if strings.Contains(failReport, "[unverified]") {
					note += "\nSay in your hand-off what was not checked instead of reporting a clean build."
				}
				if strings.Contains(failReport, coverageWarningMarker) {
					note += "\nThe coverage warning does not hold this hand-off: report the figure in your summary and continue."
				}
				resp.Message.Content = strings.TrimSpace(resp.Message.Content + note)
			}
			return resp, true, nil, deferred
		}
		if rec != nil {
			rec.Step("build_verification_failed", map[string]any{
				"attempt": attempt + 1, "report": truncateTail(failReport, 2000),
			})
		}
		if attempt >= attempts {
			r.reportVerificationFailure(ctx, job, failReport)
			resp.Message.Content = strings.TrimSpace(resp.Message.Content +
				"\n\n" + verificationExhaustedNoteKey.Render(verificationExhaustedNoteInput{Attempts: attempts}))
			return resp, false, nil, advisoryChecks{}
		}
		// The in-process loop hands back its whole transcript, so the fix round
		// continues the run that wrote the code instead of re-reading it all;
		// a host-executed session resumes its own transcript and gets the
		// digest in its place.
		if len(resp.Transcript) > 0 {
			history = append(append([]domain.Message(nil), resp.Transcript...),
				domain.Message{Role: domain.RoleUser, Content: verifyFixPrompt(failReport)})
		} else {
			history = append(history, domain.Message{Role: domain.RoleAssistant, Content: resp.Message.Content})
			history = withFindingsDigest(history, agent.DigestFromSteps(rec.Steps(ctx), "", 0))
			history = append(history,
				domain.Message{Role: domain.RoleUser, Content: verifyFixPrompt(failReport)},
			)
		}
		fixed, err := r.agentLoop.RunTask(ctx, history, model, agentRec.ProviderType, policy,
			agent.WithLightModel(agentRec.Model),
			agent.WithStableHead(headLen),
			agent.WithCLILabel(job.Task.Key+" verify-fix", job.Task.Title))
		if err != nil {
			if quotaErr, ok := domain.QuotaBlockOf(err); ok {
				return resp, false, quotaErr, advisoryChecks{}
			}
			r.reportVerificationFailure(ctx, job, failReport)
			return resp, false, nil, advisoryChecks{}
		}
		resp = fixed
	}
}

// verifyFixPrompt is the turn handed back to the agent when the automated
// build/vet/test pass still fails after its own hand-off.
func verifyFixPrompt(failReport string) string {
	return verifyFixPromptKey.Render(verifyFixPromptData{FailReport: failReport})
}

func withFindingsDigest(history []domain.Message, digest string) []domain.Message {
	if digest == "" {
		return history
	}
	out := make([]domain.Message, 0, len(history)+1)
	for _, m := range history { //
		if m.Role == domain.RoleSystem && agent.IsFindingsDigest(m.Content) {
			continue
		}
		out = append(out, m)
	}
	return append(out, domain.Message{Role: domain.RoleSystem, Content: digest})
}

// Comment only: the runner moves the task (to need_revision, reason
// plan_verification_failed) once the whole run is settled.
func (r *Runner) reportPlanVerificationFailure(ctx context.Context, job RunJob, verdict domain.VerificationResult) {
	if r.taskUpdater == nil {
		return
	}
	if _, err := r.taskUpdater.AddComment(ctx, job.RepositoryID, job.Task.ID, domain.CreateTaskCommentRequest{
		AuthorType: "system",
		Content:    truncateTail(planVerificationFailureComment(verdict), 3000),
	}); err != nil {
		log.Warn().Err(err).Str("task_id", job.Task.ID.String()).Msg("plan verification failure comment failed")
	}
}

func planVerificationFailureComment(verdict domain.VerificationResult) string {
	var sb strings.Builder
	sb.WriteString(prompt.Text(planVerificationIntroKey))
	if summary := strings.TrimSpace(verdict.Summary); summary != "" {
		sb.WriteString("\n" + summary + "\n")
	}
	if len(verdict.Issues) > 0 {
		sb.WriteString("\n" + prompt.Text(planVerificationIssuesHeaderKey))
		for i, issue := range verdict.Issues { //
			sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, strings.TrimSpace(issue)))
		}
	}
	sb.WriteString("\n" + prompt.Text(planVerificationFooterKey))
	return sb.String()
}

// reportVerificationFailure comments the failing report. The runner then sends
// the task back to need_revision; only a workflow without that stage falls back
// to a move into the working column here.
func (r *Runner) reportVerificationFailure(ctx context.Context, job RunJob, failReport string) {
	if r.taskUpdater == nil {
		return
	}
	if len(failReport) > 3000 {
		failReport = truncateHead(failReport, 3000) + "\n…(truncated)"
	}
	wf := r.workflowFor(ctx, job.Task.TaskType)
	_, hasRevision := wf.Stage(domain.TaskColumnNeedRevision)
	comment := verificationFailureComment(failReport)
	if hasRevision {
		comment = verificationFailureRevisionCommentKey.Render(verificationFailureCommentInput{Report: failReport})
	}
	if _, err := r.taskUpdater.AddComment(ctx, job.RepositoryID, job.Task.ID, domain.CreateTaskCommentRequest{
		AuthorType: "system",
		Content:    comment,
	}); err != nil {
		log.Warn().Err(err).Str("task_id", job.Task.ID.String()).Msg("verification failure comment failed")
	}
	if hasRevision {
		return
	}
	col, ok := wf.WorkColumn()
	if !ok {
		col = domain.TaskColumnInProgress
	}
	if _, err := r.taskUpdater.UpdateTask(ctx, job.RepositoryID, job.Task.ID, domain.UpdateBoardTaskRequest{
		Column:       &col,
		SystemReason: domain.MoveReasonVerificationFailed,
	}); err != nil {
		log.Warn().Err(err).Str("task_id", job.Task.ID.String()).Msg("verification failure task move failed")
	}
}

func verificationFailureComment(failReport string) string {
	return verificationFailureCommentKey.Render(verificationFailureCommentInput{Report: failReport})
}

// requiredVerifyCommands resolves the components this run's verification
// scopes to — the task's own component, else the components its changed
// files own, else the agent's area — and asks the project model for their
// required local commands. An empty scope asks RequiredCommands for every
// component, which is also what a nil ProjectModel or a failed lookup falls
// back to via ResolveVerifyStages's VerifyCommand/detectBuild path.
func (r *Runner) requiredVerifyCommands(ctx context.Context, job RunJob, agentRec domain.Agent, changes taskChanges) []domain.LocalCommand {
	if r.projectModel == nil {
		return nil
	}
	var componentIDs []uuid.UUID
	switch {
	case job.Task.ComponentID != nil:
		componentIDs = []uuid.UUID{*job.Task.ComponentID}
	default:
		if changes != nil {
			if files, err := changes.TaskChangedFiles(ctx); err == nil && len(files) > 0 {
				if ids, err := r.projectModel.ComponentsForPaths(ctx, job.RepositoryID, files); err == nil && len(ids) > 0 {
					componentIDs = ids
				}
			}
		}
		if len(componentIDs) == 0 && r.roles != nil {
			if area := r.roles.AgentArea(ctx, agentRec.ID); area != "" {
				if ids, err := r.projectModel.ComponentsForArea(ctx, job.RepositoryID, area); err == nil {
					componentIDs = ids
				}
			}
		}
	}
	commands, err := r.projectModel.RequiredCommands(ctx, job.RepositoryID, componentIDs)
	if err != nil {
		log.Warn().Err(err).Str("repository_id", job.RepositoryID.String()).
			Msg("required verify commands unavailable; verification falls back to VerifyCommand/detectBuild")
		return nil
	}
	return commands
}

func runVerification(ctx context.Context, dir string, repo domain.Repository, required []domain.LocalCommand) (bool, string) {
	ok, report, _ := runVerificationObserved(ctx, dir, repo, required, nil, nil)
	return ok, report
}

func runVerificationObserved(ctx context.Context, dir string, repo domain.Repository, required []domain.LocalCommand, extraEnv []string, obs *VerifyObserver) (bool, string, []VerifyStageResult) {
	return runStagesObserved(ctx, dir, ResolveVerifyStages(dir, repo, required), extraEnv, obs)
}

func runStagesObserved(ctx context.Context, dir string, stages []Stage, extraEnv []string, obs *VerifyObserver) (bool, string, []VerifyStageResult) {
	if len(stages) == 0 {
		return true, "", nil
	}
	// Judge with the repo's declared toolchain, not the host PATH: otherwise the fix loop trains against the wrong compiler.
	overlay := toolchain.Default.Overlay(dir)
	env := append(append([]string(nil), overlay.Env...), extraEnv...)
	var failures []string
	var unverified []string
	results := make([]VerifyStageResult, 0, len(stages))
	finish := func(result VerifyStageResult, started time.Time) {
		result.DurationMS = time.Since(started).Milliseconds()
		results = append(results, result)
		obs.stageFinished(result)
	}
	for _, stage := range stages { //
		args := stage.Command
		info := VerifyStageInfo{Name: stage.Name, Dir: stage.Dir, Command: args, Setup: stage.Setup}
		started := time.Now()
		obs.stageStarted(info)
		workDir, dirErr := stageWorkDir(dir, stage.Dir)
		if dirErr != nil {
			failures = append(failures, dirErr.Error())
			finish(VerifyStageResult{VerifyStageInfo: info, Outcome: VerifyStageFailed, ExitCode: -1}, started)
			continue
		}
		timeout := stage.Timeout
		if timeout <= 0 {
			timeout = defaultStageTimeout
		}
		cmdCtx, cancel := context.WithTimeout(ctx, timeout)
		argv := hostshell.ResolveArgv(args)
		cmd := exec.CommandContext(cmdCtx, argv[0], argv[1:]...) //
		cmd.Dir = workDir
		// The overlay is set unconditionally: empty used to leave cmd.Env nil, and exec reads nil as "inherit the parent".
		cmd.Env = verifyEnv(os.Environ(), env) //
		var buf bytes.Buffer
		output := obs.stageWriter(info, &buf)
		cmd.Stdout = output
		cmd.Stderr = output
		err := runTree(cmd)
		cancel()
		if err == nil {
			finish(VerifyStageResult{VerifyStageInfo: info, Outcome: VerifyStagePassed}, started)
			continue
		}
		if errors.Is(err, exec.ErrNotFound) || missingToolExit(runtime.GOOS, err) {
			unverified = append(unverified, fmt.Sprintf("%s (%s is not installed in this environment)",
				stage.Name, args[0]))
			log.Warn().Str("stage", stage.Name).Str("tool", args[0]).
				Msg("verify stage skipped: the tool is not installed")
			finish(VerifyStageResult{VerifyStageInfo: info, Outcome: VerifyStageUnverified, ExitCode: exitCodeOf(err)}, started)
			continue
		}
		finish(VerifyStageResult{VerifyStageInfo: info, Outcome: VerifyStageFailed, ExitCode: exitCodeOf(err)}, started)
		out := buf.String()
		if len(out) > 6000 {
			out = truncateTail(out, 6000)
		}
		if stage.Setup {
			log.Warn().Str("stage", stage.Name).Str("workspace", dir).
				Msg("verification setup stage failed; skipping the checks that depend on it")
			return true, "", results
		}
		failures = append(failures, fmt.Sprintf("$ %s\n%s", strings.Join(args, " "), strings.TrimSpace(out)))
	}
	if len(failures) == 0 {
		if len(unverified) > 0 {
			return true, "[unverified] " + strings.Join(unverified, "; "), results
		}
		return true, "", results
	}
	if len(unverified) > 0 {
		failures = append(failures, "[unverified] "+strings.Join(unverified, "; "))
	}
	if len(overlay.Warnings) > 0 {
		failures = append(failures, "[toolchain] "+strings.Join(overlay.Warnings, "\n[toolchain] "))
	}
	return false, strings.Join(failures, "\n\n"), results
}

func exitCodeOf(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

// stageWorkDir resolves a stage's repo-relative Dir against the workspace
// root and refuses one that escapes it — a required command's Dir comes from
// the project model, not the model running this task, but a stale or hand-
// edited row should still never point run_terminal outside the checkout.
func stageWorkDir(root, dir string) (string, error) {
	if dir == "" || dir == "." {
		return root, nil
	}
	clean := filepath.Clean(filepath.FromSlash(dir))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("stage dir %q escapes the workspace", dir)
	}
	return filepath.Join(root, clean), nil
}

func verifyEnv(parent, overlay []string) []string {
	extra := make([]string, 0, len(overlay)+1)
	extra = append(extra, overlay...)
	extra = append(extra, "npm_config_yes=false")
	return childenv.AgentWithoutGitHub(childenv.For(parent, extra))
}
