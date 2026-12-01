package appstore

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// reviewPageSize stays far under ASC's 200 so a page of long reviews fits the
// client's 1 MiB response cap.
const reviewPageSize = 50

type ascReview struct {
	Attributes struct {
		Rating      int    `json:"rating"`
		Title       string `json:"title"`
		Body        string `json:"body"`
		CreatedDate string `json:"createdDate"`
		Territory   string `json:"territory"`
	} `json:"attributes"`
}

func (c *Client) Reviews(ctx context.Context, appID string, limit int) ([]domain.StoreReview, bool, error) {
	path := fmt.Sprintf("/v1/apps/%s/customerReviews?sort=-createdDate&limit=%d&fields[customerReviews]=rating,title,body,createdDate,territory",
		url.PathEscape(appID), min(limit, reviewPageSize))
	var out []domain.StoreReview
	for path != "" && len(out) < limit {
		var page jsonAPIPage[ascReview]
		if err := c.do(ctx, http.MethodGet, path, nil, &page); err != nil {
			var apiErr *apiError
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden {
				return nil, false, port.ErrStoreReviewsForbidden
			}
			return nil, false, err
		}
		for _, r := range page.Data {
			created, err := parseASCTime(r.Attributes.CreatedDate)
			if err != nil {
				return nil, false, err
			}
			out = append(out, domain.StoreReview{
				Rating: r.Attributes.Rating, Title: r.Attributes.Title, Body: r.Attributes.Body,
				Date: created, Territory: r.Attributes.Territory,
			})
		}
		next, err := nextPagePath(page.Links.Next)
		if err != nil {
			return nil, false, err
		}
		if len(page.Data) == 0 {
			next = ""
		}
		path = next
	}
	more := path != "" || len(out) > limit
	return out[:min(limit, len(out))], more, nil
}
