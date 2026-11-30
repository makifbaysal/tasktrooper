package domain

import (
	"context"
	"sync/atomic"
)

// ShutdownSignal is set by a process that is going away, just before it
// cancels the context its runs were started with. A transport that sees its
// context end while the signal is set may leave a durable remote run going
// instead of stopping it.
type ShutdownSignal struct{ set atomic.Bool }

func (s *ShutdownSignal) Set() {
	if s != nil {
		s.set.Store(true)
	}
}

type shutdownSignalKey struct{}

func WithShutdownSignal(ctx context.Context, s *ShutdownSignal) context.Context {
	return context.WithValue(ctx, shutdownSignalKey{}, s)
}

// ProcessShuttingDown reports whether ctx was cancelled because its process is
// stopping, as against a person stopping the run.
func ProcessShuttingDown(ctx context.Context) bool {
	s, _ := ctx.Value(shutdownSignalKey{}).(*ShutdownSignal)
	return s != nil && s.set.Load()
}
