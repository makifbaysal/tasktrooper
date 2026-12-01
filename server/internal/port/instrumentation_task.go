package port

import (
	"context"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// InstrumentationTaskStore marks the board tasks whose release waits on the
// component's data conforming to the OpenTelemetry convention (migration 212).
type InstrumentationTaskStore interface {
	PutInstrumentationTask(ctx context.Context, task domain.InstrumentationTask) error
	// GetInstrumentationTask answers ErrNotFound for any other task.
	GetInstrumentationTask(ctx context.Context, taskID uuid.UUID) (domain.InstrumentationTask, error)
}
