package domain

import "time"

// StoreReview is one person's review in a store. It has no author on purpose:
// the name is dropped at the store client and goes nowhere.
type StoreReview struct {
	Rating    int
	Title     string
	Body      string
	Date      time.Time
	Territory string // App Store only
	Language  string // Google Play only
	Version   string // Google Play only
}

const (
	StoreReviewsOK           = "ok"
	StoreReviewsNotConnected = "not_connected"
	StoreReviewsNoApp        = "no_app_linked"
	StoreReviewsForbidden    = "forbidden"
	StoreReviewsFailed       = "failed"
)

// StoreReviewSource is what one store answered for a repository's app.
type StoreReviewSource struct {
	Store   string
	Status  string
	Reviews []StoreReview
	More    bool
	Detail  string
}
