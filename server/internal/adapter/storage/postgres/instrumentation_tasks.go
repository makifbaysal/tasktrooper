package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

type InstrumentationTaskStore struct{ pool *DB }

func NewInstrumentationTaskStore(pool *DB) *InstrumentationTaskStore {
	return &InstrumentationTaskStore{pool: pool}
}

var _ port.InstrumentationTaskStore = (*InstrumentationTaskStore)(nil)

func (s *InstrumentationTaskStore) PutInstrumentationTask(ctx context.Context, t domain.InstrumentationTask) error {
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO observability_instrumentation_tasks (task_id, component_id, environment) VALUES ($1, $2, $3)
		ON CONFLICT (task_id) DO UPDATE SET component_id = EXCLUDED.component_id, environment = EXCLUDED.environment`,
		t.TaskID, t.ComponentID, t.Environment); err != nil {
		return fmt.Errorf("put instrumentation task: %w", err)
	}
	return nil
}

func (s *InstrumentationTaskStore) GetInstrumentationTask(ctx context.Context, taskID uuid.UUID) (domain.InstrumentationTask, error) {
	t := domain.InstrumentationTask{TaskID: taskID}
	err := s.pool.QueryRow(ctx, `SELECT component_id, environment FROM observability_instrumentation_tasks WHERE task_id = $1`, taskID).
		Scan(&t.ComponentID, &t.Environment)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.InstrumentationTask{}, fmt.Errorf("instrumentation task %s: %w", taskID, port.ErrNotFound)
	}
	if err != nil {
		return domain.InstrumentationTask{}, fmt.Errorf("get instrumentation task: %w", err)
	}
	return t, nil
}
