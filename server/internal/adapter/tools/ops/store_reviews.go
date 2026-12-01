package ops

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/application/prompt"
	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

const (
	storeReviewsToolName = "list_store_reviews"

	defaultStoreReviews = 50
	maxStoreReviews     = 100
	maxReviewTitleBytes = 200
	maxReviewBodyBytes  = 1200
	// maxStoreReviewBytes bounds one store's reviews in the answer.
	maxStoreReviewBytes = 24 << 10
)

// StoreReviews is application/storeops.Service.
type StoreReviews interface {
	RepositoryID(ctx context.Context, ref string) (uuid.UUID, error)
	Reviews(ctx context.Context, repositoryID uuid.UUID, limit int) ([]domain.StoreReviewSource, error)
}

type storeReviewsCoverageInput struct {
	Store    string
	Status   string
	Returned int
	More     bool
	Trimmed  bool
}

var (
	storeReviewsNoticeKey   = prompt.Define[struct{}]("guard.store_reviews_notice", struct{}{})
	storeReviewsCoverageKey = prompt.Define("guard.store_reviews_coverage", storeReviewsCoverageInput{
		Store: domain.StoreCredentialGooglePlay, Status: domain.StoreReviewsOK, Returned: 12, More: true, Trimmed: true,
	})
)

// NewStoreReviewExecutors is apart from NewExecutors for the reason
// NewLocalDeployExecutors is: the store service is wired after the ops kit.
func NewStoreReviewExecutors(reviews StoreReviews) []port.ToolExecutor {
	if reviews == nil {
		return nil
	}
	return []port.ToolExecutor{&storeReviewsTool{reviews: reviews}}
}

type storeReviewsTool struct{ reviews StoreReviews }

func (t *storeReviewsTool) Name() string { return storeReviewsToolName }

func (t *storeReviewsTool) Definition() domain.ToolDefinition {
	return fn(storeReviewsToolName, "", map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"repository": map[string]any{"type": "string"},
			"limit":      map[string]any{"type": "integer"},
		},
	})
}

type storeReviewView struct {
	Rating    int    `json:"rating"`
	Title     string `json:"title,omitempty"`
	Body      string `json:"body"`
	Date      string `json:"date"`
	Territory string `json:"territory,omitempty"`
	Language  string `json:"language,omitempty"`
	Version   string `json:"version,omitempty"`
}

type storeReviewSourceView struct {
	Store    string            `json:"store"`
	Status   string            `json:"status"`
	Coverage string            `json:"coverage"`
	Detail   string            `json:"detail,omitempty"`
	Reviews  []storeReviewView `json:"reviews"`
}

func (t *storeReviewsTool) Execute(ctx context.Context, arguments string) domain.ToolResult {
	var args struct {
		Repository string `json:"repository"`
		Limit      int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(arguments), &args); err != nil {
		return errResult(storeReviewsToolName, fmt.Sprintf("invalid arguments: %v", err))
	}
	repoID := registry.RepositoryIDFromContext(ctx)
	if ref := strings.TrimSpace(args.Repository); ref != "" {
		id, err := t.reviews.RepositoryID(ctx, ref)
		if err != nil {
			return errResult(storeReviewsToolName, err.Error())
		}
		repoID = id
	}
	if repoID == uuid.Nil {
		return errResult(storeReviewsToolName, "repository is required")
	}
	limit := args.Limit
	if limit <= 0 {
		limit = defaultStoreReviews
	}
	sources, err := t.reviews.Reviews(ctx, repoID, min(limit, maxStoreReviews))
	if err != nil {
		return errResult(storeReviewsToolName, err.Error())
	}
	views := make([]storeReviewSourceView, 0, len(sources))
	for _, src := range sources {
		views = append(views, storeReviewSource(src))
	}
	return jsonResult(storeReviewsToolName, map[string]any{
		"notice":  prompt.Text(storeReviewsNoticeKey),
		"sources": views,
	})
}

func storeReviewSource(src domain.StoreReviewSource) storeReviewSourceView {
	view := storeReviewSourceView{Store: src.Store, Status: src.Status, Detail: src.Detail, Reviews: []storeReviewView{}}
	trimmed := false
	size := 0
	for _, r := range src.Reviews {
		v := storeReviewView{
			Rating:    r.Rating,
			Title:     domain.TruncateHead(r.Title, maxReviewTitleBytes),
			Body:      domain.TruncateHead(r.Body, maxReviewBodyBytes),
			Date:      r.Date.UTC().Format(time.DateOnly),
			Territory: r.Territory,
			Language:  r.Language,
			Version:   domain.TruncateHead(r.Version, maxReviewTitleBytes),
		}
		raw, err := json.Marshal(v)
		if err != nil || size+len(raw) > maxStoreReviewBytes {
			src.More = true
			break
		}
		size += len(raw)
		trimmed = trimmed || v.Title != r.Title || v.Body != r.Body
		view.Reviews = append(view.Reviews, v)
	}
	view.Coverage = storeReviewsCoverageKey.Render(storeReviewsCoverageInput{
		Store: src.Store, Status: src.Status, Returned: len(view.Reviews), More: src.More, Trimmed: trimmed,
	})
	return view
}
