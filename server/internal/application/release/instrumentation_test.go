package release

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

func TestFinishJudgesAnInstrumentationTask(t *testing.T) {
	tests := []struct {
		name   string
		report domain.ConventionReport
		actor  domain.ReleaseActor
		column domain.TaskColumn
		reset  bool
	}{
		{"wrong data goes back to the developer", domain.ConventionReport{Status: domain.ConventionNonconformant}, domain.ReleaseActorAgent, domain.TaskColumnNeedRevision, true},
		{"an unknown answer waits for a person", domain.ConventionReport{Status: domain.ConventionStatusUnknown}, domain.ReleaseActorAgent, domain.TaskColumnDone, false},
		{"a person's finish is never held", domain.ConventionReport{Status: domain.ConventionNonconformant}, domain.ReleaseActorHuman, domain.TaskColumnReleased, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFinishFixture()
			merge := &fakeMergeState{}
			f.svc.mergeState = merge
			repositoryID := uuid.New()
			task := domain.BoardTask{ID: uuid.New(), RepositoryID: repositoryID, Column: domain.TaskColumnDone, Key: "T-1"}
			f.tasks.tasks[task.ID] = task
			f.tasks.instrumentation = domain.NewInstrumentationGateError(tt.report, "missing service.version")
			r, err := f.store.Create(context.Background(), domain.Release{RepositoryID: repositoryID, Status: domain.ReleaseAwaitingVerdict}, []uuid.UUID{task.ID})
			require.NoError(t, err)

			done, err := f.svc.Finish(context.Background(), r.ID, tt.actor, "clean")
			require.NoError(t, err)
			assert.Equal(t, domain.ReleaseReleased, done.Status, "what shipped stays shipped: the next release of the component is not held")
			assert.Equal(t, tt.column, f.tasks.tasks[task.ID].Column)
			assert.Equal(t, tt.reset, len(merge.reset) == 1)
			if tt.column != domain.TaskColumnReleased {
				require.Len(t, f.tasks.comments, 1)
				assert.Contains(t, f.tasks.comments[0].Content, "service.version")
			}
		})
	}
}

func TestFinishTellsAPersonWhenTheInstrumentationCheckFails(t *testing.T) {
	f := newFinishFixture()
	repositoryID := uuid.New()
	task := domain.BoardTask{ID: uuid.New(), RepositoryID: repositoryID, Column: domain.TaskColumnDone, Key: "T-1"}
	f.tasks.tasks[task.ID] = task
	f.tasks.instrumentation = errors.New("dial tcp 10.0.0.1:5432: connection refused")
	r, err := f.store.Create(context.Background(), domain.Release{RepositoryID: repositoryID, Status: domain.ReleaseAwaitingVerdict}, []uuid.UUID{task.ID})
	require.NoError(t, err)

	_, err = f.svc.Finish(context.Background(), r.ID, domain.ReleaseActorAgent, "clean")
	require.NoError(t, err)
	assert.Equal(t, domain.TaskColumnDone, f.tasks.tasks[task.ID].Column)
	require.Len(t, f.tasks.comments, 1)
	assert.Equal(t, releaseMoveFailedComment, f.tasks.comments[0].Content)
}
