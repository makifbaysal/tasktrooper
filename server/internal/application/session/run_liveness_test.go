package session

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// livenessStore is contractActivityStore with port.RunLiveness; stale is what
// the database's clock would say about a running row.
type livenessStore struct {
	*contractActivityStore
	stale map[uuid.UUID]bool
	beats map[uuid.UUID]int
	// settles counts FailStaleRuns calls, so a healthy read can be shown to
	// cost no write.
	settles int
}

func newLivenessStore() *livenessStore {
	return &livenessStore{contractActivityStore: newContractActivityStore(), stale: map[uuid.UUID]bool{}, beats: map[uuid.UUID]int{}}
}

func (s *livenessStore) HeartbeatRun(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.beats[id]++
	return nil
}

func (s *livenessStore) beatsOf(id uuid.UUID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.beats[id]
}

func (s *livenessStore) ListRunsBySession(ctx context.Context, sessionID uuid.UUID, limit int) ([]domain.SessionRun, error) {
	runs, err := s.contractActivityStore.ListRunsBySession(ctx, sessionID, limit)
	for i := range runs {
		runs[i].Stale = runs[i].Status == domain.SessionRunStatusRunning && s.stale[runs[i].ID]
	}
	return runs, err
}

func (s *livenessStore) FailStaleRuns(_ context.Context, sessionID uuid.UUID, live []uuid.UUID) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settles++
	n := 0
	for _, id := range s.bySession[sessionID] {
		mine := false
		for _, l := range live {
			mine = mine || l == id
		}
		if s.stale[id] && !mine && s.status[id] == domain.SessionRunStatusRunning {
			s.status[id] = domain.SessionRunStatusFailed
			n++
		}
	}
	return n, nil
}

func TestReadingASessionFailsOnlyTheRunsNoProcessIsExecuting(t *testing.T) {
	ctx, sessionID := context.Background(), uuid.New()
	store := newLivenessStore()
	svc := &Service{activityStore: store}
	newRun := func(stale bool) uuid.UUID {
		run, err := store.CreateRun(ctx, &sessionID, "", "")
		require.NoError(t, err)
		store.stale[run.ID] = stale
		return run.ID
	}
	elsewhere := newRun(false)
	dead := newRun(true)
	mine := newRun(true) // this process slept: its own beat is late, the run is not dead
	_, deregister := svc.registerRun(sessionID, mine, func() {})
	defer deregister()

	runs, err := svc.ListRuns(ctx, sessionID, 50)

	require.NoError(t, err)
	got := map[uuid.UUID]string{}
	for _, run := range runs {
		got[run.ID] = run.Status
	}
	assert.Equal(t, map[uuid.UUID]string{
		elsewhere: domain.SessionRunStatusRunning,
		dead:      domain.SessionRunStatusFailed,
		mine:      domain.SessionRunStatusRunning,
	}, got)

	_, err = svc.ListRuns(ctx, sessionID, 50)
	require.NoError(t, err)
	assert.Equal(t, 1, store.settles, "a read that finds no dead run writes nothing")
}

func TestARunBeatsWhileItIsExecutedAndStopsWithIt(t *testing.T) {
	store := newLivenessStore()
	svc := &Service{activityStore: store, cancelPoll: 2 * time.Millisecond, heartbeatEvery: 5 * time.Millisecond}
	runID := uuid.New()

	_, deregister := svc.registerRun(uuid.New(), runID, func() {})
	require.Eventually(t, func() bool { return store.beatsOf(runID) >= 3 }, 5*time.Second, time.Millisecond)

	deregister()
	time.Sleep(20 * time.Millisecond)
	after := store.beatsOf(runID)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, after, store.beatsOf(runID))
}
