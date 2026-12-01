package release

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// Finish records the release engineer's (or a human's) verdict that a
// release is good and moves every one of its tasks to released.
// awaiting_verdict is open to either actor; failed only to a human
// ("ship it anyway" overrides the machine's own refusal).
func (s *Service) Finish(ctx context.Context, releaseID uuid.UUID, actor domain.ReleaseActor, note string) (domain.Release, error) {
	r, err := s.store.Get(ctx, releaseID)
	if err != nil {
		return domain.Release{}, err
	}
	switch {
	case r.Status == domain.ReleaseAwaitingVerdict:
	case r.Status == domain.ReleaseFailed && actor == domain.ReleaseActorHuman:
	default:
		return domain.Release{}, fmt.Errorf(
			"%w: finish_release only applies to a release awaiting a verdict, or a failed one a human confirms anyway (this one is %s, actor %s)",
			domain.ErrReleaseWrongStatus, r.Status, actor)
	}

	expect := r.Status
	now := s.now()
	r.Status = domain.ReleaseReleased
	r.Verdict = note
	r.FinishedAt = &now
	updated, err := s.store.Update(ctx, r, expect)
	if err != nil {
		return domain.Release{}, err
	}
	s.releaseTasks(ctx, updated, actor)
	s.postAfterDeployComments(ctx, updated)
	s.wakeDeployDependents(ctx, updated)
	s.wakeReleaseQueue(ctx)
	s.clearOlderProposals(ctx, updated)
	return updated, nil
}

// postAfterDeployComments tells whoever reads the task what to do now that
// it shipped — one comment per task that carries after-deploy steps, posted
// once the tasks have already moved to released.
func (s *Service) postAfterDeployComments(ctx context.Context, r domain.Release) {
	if s.tasks == nil {
		return
	}
	for _, t := range r.Tasks {
		text := strings.TrimSpace(t.AfterDeploy)
		if text == "" {
			continue
		}
		if _, err := s.tasks.AddComment(ctx, r.RepositoryID, t.ID, domain.CreateTaskCommentRequest{
			AuthorType: "system",
			Content:    afterDeployCommentKey.Render(afterDeployCommentInput{Steps: text}),
		}); err != nil {
			log.Warn().Err(err).Str("task_id", t.ID.String()).Msg("release: posting an after-deploy comment failed")
		}
	}
}

const releaseMoveFailedComment = "The release finished, but this task could not be moved to released because of an unexpected error. The change is in production; move the task to released by hand."

// releaseTasks moves every task to released, but only the ones still sitting
// where the release left them: a task already released is a no-op, and
// a task a human moved elsewhere (need_revision, blocked) is left alone — the
// release's verdict is not license to override that move.
func (s *Service) releaseTasks(ctx context.Context, r domain.Release, actor domain.ReleaseActor) {
	if s.tasks == nil {
		return
	}
	for _, t := range r.Tasks {
		if s.parked != nil {
			if _, _, err := s.parked.TakeBlockedResourceTask(ctx, domain.ResourceReleaseWatch, t.ID); err != nil {
				log.Warn().Err(err).Str("task_id", t.ID.String()).Msg("release: claiming a parked card before releasing it failed")
			}
		}
		current, err := s.tasks.GetTask(ctx, r.RepositoryID, t.ID)
		if err != nil {
			log.Warn().Err(err).Str("task_id", t.ID.String()).Msg("release: reading a task before releasing it failed")
			continue
		}
		if current.Column == domain.TaskColumnReleased {
			continue
		}
		if current.Column != domain.TaskColumnDone {
			continue
		}
		col := domain.TaskColumnReleased
		if _, err := s.tasks.UpdateTask(ctx, r.RepositoryID, t.ID, domain.UpdateBoardTaskRequest{
			Column:                   &col,
			SystemReason:             domain.MoveReasonReleaseVerified,
			DeployedAt:               r.DeployedAt,
			SkipInstrumentationCheck: actor == domain.ReleaseActorHuman,
		}); err != nil {
			var gate *domain.InstrumentationGateError
			if errors.As(err, &gate) {
				s.holdInstrumentationTask(ctx, r.RepositoryID, t.ID, gate)
				continue
			}
			log.Warn().Err(err).Str("task_id", t.ID.String()).Msg("release: moving a finished release's task to released failed")
			s.commentReleaseMoveFailed(ctx, r.RepositoryID, t.ID)
		}
	}
}

// commentReleaseMoveFailed tells a person why a shipped task still sits in
// done; the error itself stays in the log, it may carry internals.
func (s *Service) commentReleaseMoveFailed(ctx context.Context, repositoryID, taskID uuid.UUID) {
	if _, err := s.tasks.AddComment(ctx, repositoryID, taskID, domain.CreateTaskCommentRequest{
		AuthorType: "system",
		Content:    releaseMoveFailedComment,
	}); err != nil {
		log.Warn().Err(err).Str("task_id", taskID.String()).Msg("release: commenting on a task left in done failed")
	}
}

// holdInstrumentationTask leaves the shipped change in production and the
// release finished: data that is wrong sends the task back to be fixed
// forward, anything else keeps it in done for a person.
func (s *Service) holdInstrumentationTask(ctx context.Context, repositoryID, taskID uuid.UUID, gate *domain.InstrumentationGateError) {
	if gate.Fixable() {
		if s.mergeState != nil {
			if err := s.mergeState.ResetMergeState(ctx, taskID); err != nil {
				log.Warn().Err(err).Str("task_id", taskID.String()).Msg("release: resetting merge state failed")
			}
		}
		col := domain.TaskColumnNeedRevision
		if _, err := s.tasks.UpdateTask(ctx, repositoryID, taskID, domain.UpdateBoardTaskRequest{
			Column:       &col,
			SystemReason: domain.MoveReasonInstrumentationNonconformant,
		}); err != nil {
			log.Warn().Err(err).Str("task_id", taskID.String()).Msg("release: sending a nonconformant instrumentation task back failed")
		}
	}
	if _, err := s.tasks.AddComment(ctx, repositoryID, taskID, domain.CreateTaskCommentRequest{AuthorType: "system", Content: gate.Error()}); err != nil {
		log.Warn().Err(err).Str("task_id", taskID.String()).Msg("release: commenting on an instrumentation task failed")
	}
}
