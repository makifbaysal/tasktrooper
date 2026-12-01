package audience

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type slotKey struct{}

func TestOnePersonsCallsDoNotHoldUpAnothers(t *testing.T) {
	s := NewService(Deps{Concurrency: 1, SlotKey: func(ctx context.Context) string { k, _ := ctx.Value(slotKey{}).(string); return k }})
	as := func(who string) context.Context { return context.WithValue(context.Background(), slotKey{}, who) }

	releaseA, err := s.acquire(as("a"))
	require.NoError(t, err)
	releaseB, err := s.acquire(as("b"))
	require.NoError(t, err, "b has a limit of their own")

	waiting, cancel := context.WithTimeout(as("a"), 20*time.Millisecond)
	defer cancel()
	_, err = s.acquire(waiting)
	require.ErrorIs(t, err, context.DeadlineExceeded, "a is at their limit")

	releaseA()
	releaseB()
	require.Empty(t, s.slots, "nothing is kept for people with no call")
}
