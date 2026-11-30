package port

import (
	"context"
	"errors"
	"time"
)

// ErrMemberSlotsFull is a wait that ended with every place on the member's
// computer still taken.
var ErrMemberSlotsFull = errors.New("no session slot came free on the member's computer")

// MemberSlots lets the remote executors share a member's own session limit. Acquire answers handled=false when it cannot (an
// error reading it), and the executor then runs the session
// without a place.
type MemberSlots interface {
	Acquire(ctx context.Context, member string, wait time.Duration) (release func(), handled bool, err error)
}
