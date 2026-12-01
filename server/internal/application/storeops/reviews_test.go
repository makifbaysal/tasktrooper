package storeops_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/application/storeops"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/domain/secrets"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

func reviewsFixture(t *testing.T) (*storeops.Service, *fakeASC, *fakePlay, *fakeCredentialStore, *fakeMobileStoreAppStore, uuid.UUID) {
	t.Helper()
	cipher, err := secrets.NewCipher([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	creds, apps, asc, play := newFakeCredentialStore(), newFakeMobileStoreAppStore(), &fakeASC{}, &fakePlay{}
	svc := storeops.NewService(storeops.Deps{Credentials: creds, Apps: apps, Cipher: cipher,
		NewASC: newFakeASCFactory(asc, nil), NewPlay: newFakePlayFactory(play, nil)})
	repo := uuid.New()
	for platform, id := range map[string]string{domain.MobileStorePlatformIOS: "A1", domain.MobileStorePlatformAndroid: ""} {
		if _, err := apps.Upsert(context.Background(), domain.MobileStoreApp{RepositoryID: repo, Platform: platform, Identifier: "com.acme", StoreAppID: id}); err != nil {
			t.Fatal(err)
		}
	}
	return svc, asc, play, creds, apps, repo
}

func TestReviewsEveryStoreIsOptional(t *testing.T) {
	ctx := context.Background()
	svc, asc, play, _, _, repo := reviewsFixture(t)

	got, err := svc.Reviews(ctx, repo, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != domain.StoreReviewsNotConnected || got[1].Status != domain.StoreReviewsNotConnected {
		t.Fatalf("nothing connected: %+v", got)
	}

	for _, p := range []string{domain.StoreCredentialASC, domain.StoreCredentialGooglePlay} {
		if err := svc.SaveCredential(ctx, p, map[string]string{"k": "v"}); err != nil {
			t.Fatal(err)
		}
	}
	asc.ReviewsResult, asc.ReviewsMore = []domain.StoreReview{{Rating: 2, Body: "slow"}}, true
	play.ReviewsErr = fmt.Errorf("wrapped: %w", port.ErrStoreReviewsForbidden)
	got, err = svc.Reviews(ctx, repo, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != domain.StoreReviewsOK || len(got[0].Reviews) != 1 || !got[0].More || asc.ReviewsCalls[0] != "A1" {
		t.Errorf("app store = %+v", got[0])
	}
	if got[1].Status != domain.StoreReviewsForbidden || play.ReviewsCalls[0] != "com.acme" {
		t.Errorf("play = %+v", got[1])
	}

	play.ReviewsErr = errors.New("503")
	if got, _ = svc.Reviews(ctx, repo, 5); got[1].Status != domain.StoreReviewsFailed || got[1].Detail == "" {
		t.Errorf("play = %+v", got[1])
	}
	if got, _ = svc.Reviews(ctx, uuid.New(), 5); got[0].Status != domain.StoreReviewsNoApp || got[1].Status != domain.StoreReviewsNoApp {
		t.Errorf("no app linked = %+v", got)
	}
}
