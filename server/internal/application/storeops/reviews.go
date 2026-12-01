package storeops

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

var ErrUnknownRepository = errors.New("storeops: no repository with this id or name")

// RepositoryID turns a repository's id or name into its id.
func (s *Service) RepositoryID(ctx context.Context, ref string) (uuid.UUID, error) {
	repos, err := s.repos.List(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("storeops: listing repositories: %w", err)
	}
	for _, r := range repos {
		if strings.EqualFold(r.ID.String(), ref) || strings.EqualFold(r.Name, ref) {
			return r.ID, nil
		}
	}
	return uuid.Nil, fmt.Errorf("%w: %q", ErrUnknownRepository, ref)
}

// Reviews reads what people wrote about the repository's app in each store.
// Both stores are optional: one that cannot be read answers with its status
// and never takes the other down.
func (s *Service) Reviews(ctx context.Context, repositoryID uuid.UUID, limit int) ([]domain.StoreReviewSource, error) {
	apps, err := s.AppsByRepository(ctx, repositoryID)
	if err != nil {
		return nil, err
	}
	var storeAppID, packageName string
	for _, app := range apps {
		switch app.Platform {
		case domain.MobileStorePlatformIOS:
			storeAppID = app.StoreAppID
		case domain.MobileStorePlatformAndroid:
			packageName = app.Identifier
		}
	}

	ios := domain.StoreReviewSource{Store: domain.StoreCredentialASC}
	asc, err := s.asc(ctx)
	if err == nil && storeAppID != "" {
		ios.Reviews, ios.More, err = asc.Reviews(ctx, storeAppID, limit)
	}
	android := domain.StoreReviewSource{Store: domain.StoreCredentialGooglePlay}
	play, playErr := s.play(ctx)
	if playErr == nil && packageName != "" {
		android.Reviews, android.More, playErr = play.Reviews(ctx, packageName, limit)
	}
	return []domain.StoreReviewSource{
		withReviewStatus(ios, storeAppID, err),
		withReviewStatus(android, packageName, playErr),
	}, nil
}

func withReviewStatus(src domain.StoreReviewSource, appRef string, err error) domain.StoreReviewSource {
	switch {
	case errors.Is(err, port.ErrNotFound):
		src.Status = domain.StoreReviewsNotConnected
	case errors.Is(err, port.ErrStoreReviewsForbidden):
		src.Status = domain.StoreReviewsForbidden
	case err != nil:
		src.Status, src.Detail = domain.StoreReviewsFailed, domain.TruncateHead(err.Error(), 300)
	case appRef == "":
		src.Status = domain.StoreReviewsNoApp
	default:
		src.Status = domain.StoreReviewsOK
	}
	return src
}
