package googleplay

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

const reviewPageSize = 100

type playReview struct {
	Comments []struct {
		UserComment *struct {
			Text         string `json:"text"`
			LastModified struct {
				Seconds string `json:"seconds"`
			} `json:"lastModified"`
			StarRating       int    `json:"starRating"`
			ReviewerLanguage string `json:"reviewerLanguage"`
			AppVersionName   string `json:"appVersionName"`
		} `json:"userComment"`
	} `json:"comments"`
}

func (c *Client) Reviews(ctx context.Context, packageName string, limit int) ([]domain.StoreReview, bool, error) {
	base := fmt.Sprintf("/androidpublisher/v3/applications/%s/reviews?maxResults=%d", url.PathEscape(packageName), min(limit, reviewPageSize))
	var out []domain.StoreReview
	path := base
	for path != "" && len(out) < limit {
		var page struct {
			Reviews         []playReview `json:"reviews"`
			TokenPagination struct {
				NextPageToken string `json:"nextPageToken"`
			} `json:"tokenPagination"`
		}
		if err := c.do(ctx, http.MethodGet, path, nil, &page); err != nil {
			var apiErr *apiError
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden {
				return nil, false, port.ErrStoreReviewsForbidden
			}
			return nil, false, err
		}
		for _, r := range page.Reviews {
			for _, comment := range r.Comments {
				u := comment.UserComment
				if u == nil {
					continue
				}
				seconds, err := strconv.ParseInt(u.LastModified.Seconds, 10, 64)
				if err != nil {
					return nil, false, fmt.Errorf("googleplay: a review's timestamp: %w", err)
				}
				// Play joins a separately written title and body with a tab.
				title, body, ok := strings.Cut(u.Text, "\t")
				if !ok {
					title, body = "", u.Text
				}
				out = append(out, domain.StoreReview{
					Rating: u.StarRating, Title: strings.TrimSpace(title), Body: strings.TrimSpace(body),
					Date: time.Unix(seconds, 0).UTC(), Language: u.ReviewerLanguage, Version: u.AppVersionName,
				})
			}
		}
		path = ""
		if token := page.TokenPagination.NextPageToken; token != "" && len(page.Reviews) > 0 {
			path = base + "&token=" + url.QueryEscape(token)
		}
	}
	more := path != "" || len(out) > limit
	return out[:min(limit, len(out))], more, nil
}
