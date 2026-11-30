package github

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAnUnchangedAnswerComesFromMemory(t *testing.T) {
	body, etag, conditional, big := "one", `"1"`, 0, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if big {
			w.Header().Set("ETag", `"big"`)
			_, _ = w.Write(bytes.Repeat([]byte("x"), conditionalMaxBody+10))
			return
		}
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			conditional++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := NewConditionalClient()
	get := func(accept string) string {
		req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
		require.NoError(t, err)
		req.Header.Set("Accept", accept)
		resp, err := c.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return string(raw)
	}
	require.Equal(t, "one", get("a"))
	require.Equal(t, "one", get("a"))
	require.Equal(t, 1, conditional)
	require.Equal(t, "one", get("b"))
	require.Equal(t, 1, conditional, "another representation is another answer")
	body, etag = "two", `"2"`
	require.Equal(t, "two", get("a"))
	big = true
	require.Len(t, get("a"), conditionalMaxBody+10, "what is not kept arrives whole")
	big = false
	require.Equal(t, "two", get("a"))
}

func TestKeptAnswersAreBounded(t *testing.T) {
	tr := &conditionalTransport{kept: map[string]keptAnswer{}}
	for i := range 20 {
		tr.keep(string(rune('a'+i)), keptAnswer{body: make([]byte, conditionalMaxBody)})
	}
	require.LessOrEqual(t, tr.size, conditionalMaxTotal)
	require.LessOrEqual(t, len(tr.kept), conditionalMaxTotal/conditionalMaxBody)
}

func TestChecksStateFollowsTheChecks(t *testing.T) {
	conclusion := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/o/r/commits/sha/status" {
			_, _ = w.Write([]byte(`{"statuses":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"check_runs":[{"id":1,"status":"x","conclusion":"` + conclusion + `"}]}`))
	}))
	defer srv.Close()
	api := NewPRAPI()
	api.SetBaseURL(srv.URL)
	state := func() string {
		out, err := api.ChecksState(WithClient(context.Background(), NewConditionalClient()), "t", "o", "r", "sha")
		require.NoError(t, err)
		return out
	}
	before := state()
	require.Equal(t, before, state())
	conclusion = "success"
	require.NotEqual(t, before, state())
}
