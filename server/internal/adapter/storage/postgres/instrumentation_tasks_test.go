package postgres_test

import (
	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/storage/postgres"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

func (s *MergeHoldSuite) TestAnInstrumentationTaskIsMarkedUntilItsCardGoes() {
	store := postgres.NewInstrumentationTaskStore(s.db)
	comp, err := postgres.NewProjectModelStore(s.db).SaveComponent(s.ctx, domain.Component{RepositoryID: s.repoID, Path: "otel-" + uuid.NewString()})
	s.Require().NoError(err)
	task, err := s.tasks.Create(s.ctx, domain.BoardTask{RepositoryID: s.repoID, Title: "Enable observability", Column: domain.TaskColumnTodo, TaskType: domain.TaskTypeTechnical, Priority: domain.TaskPriorityMedium})
	s.Require().NoError(err)

	_, err = store.GetInstrumentationTask(s.ctx, task.ID)
	s.ErrorIs(err, port.ErrNotFound)

	want := domain.InstrumentationTask{TaskID: task.ID, ComponentID: comp.ID, Environment: domain.EnvironmentStaging}
	s.Require().NoError(store.PutInstrumentationTask(s.ctx, want))
	want.Environment = domain.EnvironmentProduction
	s.Require().NoError(store.PutInstrumentationTask(s.ctx, want))
	got, err := store.GetInstrumentationTask(s.ctx, task.ID)
	s.Require().NoError(err)
	s.Equal(want, got)

	s.Require().NoError(s.tasks.Delete(s.ctx, s.repoID, task.ID))
	_, err = store.GetInstrumentationTask(s.ctx, task.ID)
	s.ErrorIs(err, port.ErrNotFound)
}
