package github

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
)

type clientKey struct{}

// WithClient makes the calls on ctx go through c instead of the package's own
// client.
func WithClient(ctx context.Context, c *http.Client) context.Context {
	return context.WithValue(ctx, clientKey{}, c)
}

func clientFrom(ctx context.Context) *http.Client {
	if c, _ := ctx.Value(clientKey{}).(*http.Client); c != nil {
		return c
	}
	return httpClient
}

const (
	conditionalMaxBody  = 1 << 20
	conditionalMaxTotal = 8 << 20
)

// NewConditionalClient answers a GET that GitHub says has not changed from
// memory. Such an answer costs nothing of the rate limit. One per credential:
// what it keeps is answered to whoever holds it.
func NewConditionalClient() *http.Client {
	return &http.Client{
		Timeout:   httpClient.Timeout,
		Transport: &conditionalTransport{base: http.DefaultTransport, kept: map[string]keptAnswer{}},
	}
}

type keptAnswer struct {
	etag, contentType string
	body              []byte
}

type conditionalTransport struct {
	base http.RoundTripper

	mu   sync.Mutex
	kept map[string]keptAnswer
	size int
}

func (t *conditionalTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet {
		return t.base.RoundTrip(req)
	}
	key := req.Header.Get("Accept") + "\x00" + req.URL.String()
	t.mu.Lock()
	kept, known := t.kept[key]
	t.mu.Unlock()
	if known {
		req = req.Clone(req.Context())
		req.Header.Set("If-None-Match", kept.etag)
	}
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	switch {
	case known && resp.StatusCode == http.StatusNotModified:
		_ = resp.Body.Close()
		resp.StatusCode, resp.Status = http.StatusOK, "200 OK"
		resp.Header.Set("Content-Type", kept.contentType)
		resp.Body, resp.ContentLength = io.NopCloser(bytes.NewReader(kept.body)), int64(len(kept.body))
	case resp.StatusCode == http.StatusOK && resp.Header.Get("ETag") != "":
		head, err := io.ReadAll(io.LimitReader(resp.Body, conditionalMaxBody+1))
		if err != nil {
			_ = resp.Body.Close()
			return nil, err
		}
		if len(head) <= conditionalMaxBody {
			t.keep(key, keptAnswer{etag: resp.Header.Get("ETag"), contentType: resp.Header.Get("Content-Type"), body: head})
		}
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(head), resp.Body), resp.Body}
	}
	return resp, nil
}

func (t *conditionalTransport) keep(key string, a keptAnswer) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.size += len(a.body) - len(t.kept[key].body)
	t.kept[key] = a
	if t.size > conditionalMaxTotal {
		t.kept, t.size = map[string]keptAnswer{}, 0
	}
}

// ChecksState names the state of every check and commit status of ref. It
// changes when any of them does, and says nothing else.
func (a *PRAPI) ChecksState(ctx context.Context, token, owner, repo, ref string) (string, error) {
	var states []string
	err := a.eachPage(ctx, repoPath(owner, repo)+"/commits/"+url.PathEscape(ref)+"/check-runs", func(page string) (int, error) {
		var out struct {
			CheckRuns []struct {
				ID         int64  `json:"id"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
			} `json:"check_runs"`
		}
		if err := doJSONAt(ctx, a.baseURL, token, http.MethodGet, page, nil, &out); err != nil {
			return 0, err
		}
		for _, r := range out.CheckRuns {
			states = append(states, fmt.Sprint(r.ID, r.Status, r.Conclusion))
		}
		return len(out.CheckRuns), nil
	})
	if err != nil {
		return "", err
	}
	status, err := getCombinedStatusAt(ctx, a.baseURL, token, owner, repo, ref)
	if err != nil {
		return "", err
	}
	for _, s := range status.Statuses {
		states = append(states, s.Context+" "+s.State)
	}
	slices.Sort(states)
	sum := sha256.Sum256([]byte(ref + "\n" + strings.Join(states, "\n")))
	return hex.EncodeToString(sum[:]), nil
}
