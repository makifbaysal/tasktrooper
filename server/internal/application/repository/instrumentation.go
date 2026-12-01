package repository

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// InstrumentationChecker is opsai.Service: it refuses releasing an
// instrumentation task whose component's data does not conform.
type InstrumentationChecker interface {
	CheckInstrumentation(ctx context.Context, taskID uuid.UUID, deployedAt *time.Time) error
}

func (s *Service) SetInstrumentationChecker(c InstrumentationChecker) { s.instrumentation = c }

// A person's move is never held: they may know what no source can answer.
func (s *Service) instrumentationCheck(ctx context.Context, taskID uuid.UUID, prev domain.TaskColumn, req domain.UpdateBoardTaskRequest) error {
	if s.instrumentation == nil || req.SkipInstrumentationCheck || req.Actor == domain.TaskActorHuman ||
		*req.Column != domain.TaskColumnReleased || prev == domain.TaskColumnReleased {
		return nil
	}
	return s.instrumentation.CheckInstrumentation(ctx, taskID, req.DeployedAt)
}
