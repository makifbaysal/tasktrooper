package board

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

type recordedRepo struct{ remote string }

func (recordedRepo) ResolveRootPath(context.Context, uuid.UUID) (string, error) { return "", nil }

func (r recordedRepo) ResolveRepository(context.Context, uuid.UUID) (domain.Repository, error) {
	return domain.Repository{RemoteURL: r.remote}, nil
}

type originGit struct{ TaskPRGit }

func (originGit) OriginURL(context.Context, string) string { return "git@github.com:acme/origin.git" }

func TestTheRecordNamesTheRepositoryOnlyWithoutGit(t *testing.T) {
	ctx, repos := context.Background(), recordedRepo{"https://github.com/acme/record.git"}

	owner, repo, err := NewTaskPRService(TaskPRServiceDeps{Repos: repos}).ownerRepo(ctx, uuid.New(), uuid.New())
	require.NoError(t, err)
	require.Equal(t, "acme/record", owner+"/"+repo)

	owner, repo, err = NewTaskPRService(TaskPRServiceDeps{Repos: repos, Git: originGit{}}).ownerRepo(ctx, uuid.New(), uuid.New())
	require.NoError(t, err)
	require.Equal(t, "acme/origin", owner+"/"+repo)

	_, _, err = NewTaskPRService(TaskPRServiceDeps{Repos: recordedRepo{"https://git.example.com/acme/x.git"}}).ownerRepo(ctx, uuid.New(), uuid.New())
	require.Error(t, err)
}
