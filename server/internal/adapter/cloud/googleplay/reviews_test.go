package googleplay

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

func TestReviewsFollowsTheTokenAndDropsAuthorsAndReplies(t *testing.T) {
	var tokens []string
	c, _ := newTestClient(t, tokenHandlerOK(t), func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/androidpublisher/v3/applications/com.acme/reviews" {
			t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
		}
		tokens = append(tokens, r.URL.Query().Get("token"))
		if len(tokens) == 1 {
			_, _ = w.Write([]byte(`{"reviews":[{"authorName":"secretname","comments":[
				{"userComment":{"text":"Nice\tbut slow","starRating":3,"lastModified":{"seconds":"1764547200"},"reviewerLanguage":"tr","appVersionName":"1.2"}},
				{"developerComment":{"text":"our reply"}}]}],"tokenPagination":{"nextPageToken":"n&1"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"reviews":[{"comments":[{"userComment":{"text":"plain","starRating":5,"lastModified":{"seconds":"1764547201"}}}]}]}`))
	})

	got, more, err := c.Reviews(context.Background(), "com.acme", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || more || len(tokens) != 2 || tokens[1] != "n&1" {
		t.Fatalf("got %+v, more %v, tokens %v", got, more, tokens)
	}
	if got[0].Title != "Nice" || got[0].Body != "but slow" || got[0].Rating != 3 || got[0].Language != "tr" || got[0].Version != "1.2" || got[0].Date.Unix() != 1764547200 {
		t.Errorf("review = %+v", got[0])
	}
	if got[1].Title != "" || got[1].Body != "plain" {
		t.Errorf("review = %+v", got[1])
	}
	if s := fmt.Sprint(got); strings.Contains(s, "secretname") || strings.Contains(s, "our reply") {
		t.Errorf("author or reply kept: %s", s)
	}

	tokens = nil
	if got, more, err = c.Reviews(context.Background(), "com.acme", 1); err != nil || len(got) != 1 || !more {
		t.Fatalf("at the limit: %v %v %v", got, more, err)
	}
}

func TestReviewsForbidden(t *testing.T) {
	c, _ := newTestClient(t, tokenHandlerOK(t), func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	if _, _, err := c.Reviews(context.Background(), "com.acme", 5); !errors.Is(err, port.ErrStoreReviewsForbidden) {
		t.Fatalf("err = %v", err)
	}
}
