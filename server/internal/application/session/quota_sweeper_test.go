package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

type stubSessionQuotaTaker struct {
	pending []domain.PendingSessionTurn
	calls   int
	asked   []time.Time
	err     error
}

func (s *stubSessionQuotaTaker) TakePendingSessionTurn(_ context.Context, now time.Time) (domain.PendingSessionTurn, bool, error) {
	s.calls++
	s.asked = append(s.asked, now)
	if s.err != nil {
		return domain.PendingSessionTurn{}, false, s.err
	}
	if len(s.pending) == 0 {
		return domain.PendingSessionTurn{}, false, nil
	}
	next := s.pending[0]
	s.pending = s.pending[1:]
	return next, true, nil
}

type erroringSessionStore struct {
	port.SessionStore
}

func (erroringSessionStore) Get(context.Context, uuid.UUID) (domain.Session, error) {
	return domain.Session{}, errors.New("session store unavailable")
}

func pendingTurn() domain.PendingSessionTurn {
	return domain.PendingSessionTurn{SessionID: uuid.New(), Request: domain.SessionMessageRequest{Role: domain.RoleUser, Content: "go on"}}
}

func TestSessionQuotaSweepDoesNothingWhenNothingIsDue(t *testing.T) {
	taker := &stubSessionQuotaTaker{}
	s := NewSessionQuotaSweeper(taker, &Service{store: erroringSessionStore{}})

	s.sweep(context.Background())

	assert.Equal(t, 1, taker.calls, "the store is asked once per pass")
}

func TestSessionQuotaSweepDrainsEveryDueTurnInOnePass(t *testing.T) {
	taker := &stubSessionQuotaTaker{pending: []domain.PendingSessionTurn{pendingTurn(), pendingTurn(), pendingTurn()}}
	s := NewSessionQuotaSweeper(taker, &Service{store: erroringSessionStore{}})

	s.sweep(context.Background())

	assert.Empty(t, taker.pending, "no due turn may be left waiting a whole interval behind another")
	assert.Equal(t, 4, taker.calls, "three claims plus the empty one that ends the pass")
}

func TestSessionQuotaSweepStopsAtTheBatchCap(t *testing.T) {
	pending := make([]domain.PendingSessionTurn, quotaSweepBatchCap+5)
	for i := range pending {
		pending[i] = pendingTurn()
	}
	taker := &stubSessionQuotaTaker{pending: pending}
	s := NewSessionQuotaSweeper(taker, &Service{store: erroringSessionStore{}})

	s.sweep(context.Background())

	assert.Len(t, taker.pending, 5, "the cap leaves the remainder for the next pass, not the whole backlog")
	assert.Equal(t, quotaSweepBatchCap, taker.calls)
}

func TestSessionQuotaSweepStopsThePassOnAClaimError(t *testing.T) {
	taker := &stubSessionQuotaTaker{err: errors.New("db down")}
	s := NewSessionQuotaSweeper(taker, &Service{store: erroringSessionStore{}})

	s.sweep(context.Background())

	assert.Equal(t, 1, taker.calls, "a broken claim ends the pass rather than spinning on the same error")
}

// noHistoryStore stops a resumed turn at its first read, after the actor is
// decided, and records which actor that read and the notice ran as.
type noHistoryStore struct {
	port.SessionStore
	readAs, noticedAs string
	notice            string
}

func (s *noHistoryStore) Get(_ context.Context, id uuid.UUID) (domain.Session, error) {
	return domain.Session{ID: id}, nil
}

func (s *noHistoryStore) ListMessages(ctx context.Context, _ uuid.UUID) ([]domain.SessionMessage, error) {
	s.readAs = registry.ActorUserIDFromContext(ctx)
	return nil, errors.New("computer is off")
}

func (s *noHistoryStore) AppendMessage(ctx context.Context, _ uuid.UUID, _ domain.Role, content string, _, _ []byte) (domain.SessionMessage, error) {
	s.noticedAs, s.notice = registry.ActorUserIDFromContext(ctx), content
	return domain.SessionMessage{}, nil
}

func TestAResumedTurnRunsAsTheMemberWhoSentItAndNobodyElse(t *testing.T) {
	for _, member := range []string{"member-1", ""} {
		store := &noHistoryStore{}
		pending := pendingTurn()
		pending.MemberUID = member
		passOfSomeoneElse := registry.ContextWithActorUserID(context.Background(), "member-2")

		err := (&Service{store: store}).resumeParkedTurn(passOfSomeoneElse, pending)

		assert.Error(t, err)
		assert.Equal(t, member, store.readAs)
		assert.Equal(t, member, store.noticedAs)
		assert.Contains(t, store.notice, "computer is off", "a queued turn that cannot start says so in the transcript")
	}
}
