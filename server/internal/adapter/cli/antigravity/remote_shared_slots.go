package antigravity

import (
	"context"
	"errors"
	"fmt"

	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

func (e *RemoteExecutor) acquireShared(ctx context.Context, member string) (func(), bool, error) {
	if e.shared == nil {
		return nil, false, nil
	}
	wait := e.slotWait
	if wait <= 0 {
		wait = DefaultRemoteSlotWait
	}
	release, handled, err := e.shared.Acquire(ctx, member, wait)
	if errors.Is(err, port.ErrMemberSlotsFull) {
		return nil, true, fmt.Errorf("the assignee's computer is busy: no session slot came free within %s (their own concurrency limit, set in Settings)", wait)
	}
	return release, handled, err
}
