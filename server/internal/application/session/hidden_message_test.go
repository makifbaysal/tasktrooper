package session

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

type transcriptStore struct {
	port.SessionStore
	msgs []domain.SessionMessage
}

func (s *transcriptStore) Get(context.Context, uuid.UUID) (domain.Session, error) {
	return domain.Session{}, nil
}

func (s *transcriptStore) ListMessages(context.Context, uuid.UUID) ([]domain.SessionMessage, error) {
	return append([]domain.SessionMessage(nil), s.msgs...), nil
}

func TestHiddenMessageReachesTheModelButNotTheClient(t *testing.T) {
	update := wakeUpdateKey.Render(wakeUpdateInput{Items: []wakeItem{{Label: "study_start", Status: "ready"}}})
	svc := &Service{store: &transcriptStore{msgs: []domain.SessionMessage{
		{ID: uuid.New(), Role: domain.RoleUser, Content: "run the study"},
		{ID: uuid.New(), Role: domain.RoleUser, Content: update, Hidden: true},
		{ID: uuid.New(), Role: domain.RoleAssistant, Content: "the study says yes"},
		{ID: uuid.New(), Role: domain.RoleUser, Content: update},
	}}}

	_, shown, err := svc.Get(context.Background(), uuid.New())
	require.NoError(t, err)
	var contents []string
	for _, m := range shown {
		contents = append(contents, m.Content)
	}
	assert.Equal(t, []string{"run the study", "the study says yes", update}, contents,
		"only the marker hides a message; a person may paste the same text")

	history, err := svc.buildMessageHistory(context.Background(), uuid.New())
	require.NoError(t, err)
	require.Len(t, history, 4)
	assert.Equal(t, update, history[1].Content)
}
