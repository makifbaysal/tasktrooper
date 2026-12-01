package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

type refusingChecker struct{ asked int }

func (c *refusingChecker) CheckInstrumentation(context.Context, uuid.UUID, *time.Time) error {
	c.asked++
	return errors.New("nonconformant")
}

func TestInstrumentationCheckHoldsOnlyTheMoveToReleased(t *testing.T) {
	move := func(prev, to domain.TaskColumn, edit func(*domain.UpdateBoardTaskRequest)) error {
		req := domain.UpdateBoardTaskRequest{Column: &to}
		if edit != nil {
			edit(&req)
		}
		return (&Service{instrumentation: &refusingChecker{}}).instrumentationCheck(context.Background(), uuid.New(), prev, req)
	}
	assert.Error(t, move(domain.TaskColumnDone, domain.TaskColumnReleased, nil))
	assert.Error(t, move(domain.TaskColumnDone, domain.TaskColumnReleased, func(r *domain.UpdateBoardTaskRequest) { r.Actor = domain.TaskActorAgent }))
	assert.NoError(t, move(domain.TaskColumnDone, domain.TaskColumnReleased, func(r *domain.UpdateBoardTaskRequest) { r.Actor = domain.TaskActorHuman }))
	assert.NoError(t, move(domain.TaskColumnDone, domain.TaskColumnReleased, func(r *domain.UpdateBoardTaskRequest) { r.SkipInstrumentationCheck = true }))
	assert.NoError(t, move(domain.TaskColumnHumanUAT, domain.TaskColumnDone, nil))
	assert.NoError(t, move(domain.TaskColumnReleased, domain.TaskColumnReleased, nil))
}
