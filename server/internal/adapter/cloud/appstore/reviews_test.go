package appstore

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

func TestReviewsPagesNewestFirstAndStopsAtTheLimit(t *testing.T) {
	var queries []string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/apps/A1/customerReviews" {
			t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
		}
		queries = append(queries, r.URL.RawQuery)
		n := len(queries)
		_, _ = fmt.Fprintf(w, `{"data":[{"attributes":{"rating":%d,"title":"T","body":"B%d","reviewerNickname":"secretname","createdDate":"2026-11-0%dT10:00:00-07:00","territory":"TUR"}}],
			"links":{"next":"https://appstore.invalid/v1/apps/A1/customerReviews?cursor=%d"}}`, n, n, n, n)
	})

	got, more, err := c.Reviews(context.Background(), "A1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !more || len(queries) != 2 {
		t.Fatalf("got %d reviews, more %v, %d calls", len(got), more, len(queries))
	}
	if got[0].Rating != 1 || got[0].Body != "B1" || got[0].Territory != "TUR" || got[0].Date.Day() != 1 {
		t.Errorf("review = %+v", got[0])
	}
	if !strings.Contains(queries[0], "sort=-createdDate") || strings.Contains(queries[0], "reviewerNickname") {
		t.Errorf("query = %q", queries[0])
	}
	if strings.Contains(fmt.Sprint(got), "secretname") {
		t.Error("the author's name was kept")
	}
}

func TestReviewsForbiddenAndEmpty(t *testing.T) {
	status := http.StatusForbidden
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"data":[],"links":{}}`))
	})
	if _, _, err := c.Reviews(context.Background(), "A1", 5); !errors.Is(err, port.ErrStoreReviewsForbidden) {
		t.Fatalf("err = %v", err)
	}
	status = http.StatusOK
	got, more, err := c.Reviews(context.Background(), "A1", 5)
	if err != nil || more || len(got) != 0 {
		t.Fatalf("got %v %v %v", got, more, err)
	}
}
