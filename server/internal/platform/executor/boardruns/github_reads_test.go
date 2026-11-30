package boardruns

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// The server's own suite has the rest; this is what can be seen without it.
func TestTheRunsPullRequestIsReadHere(t *testing.T) {
	var mu sync.Mutex
	auth, fail := map[string]bool{}, ""
	task := domain.BoardTask{ID: uuid.New(), RepositoryID: uuid.New(), PRURL: "https://github.com/acme/demo/pull/7", PRNumber: 7}
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auth[r.Header.Get("Authorization")] = true
		path := strings.TrimPrefix(r.URL.Path, "/repos/acme/demo")
		switch {
		case path == fail:
			w.WriteHeader(http.StatusNotFound)
		case path == "/pulls/7":
			_, _ = w.Write([]byte(`{"number":7,"state":"open","head":{"ref":"` + domain.TaskBranchName(task) + `","sha":"abc123"}}`))
		case path == "/pulls/7/files", path == "/pulls/7/comments", path == "/issues/7/comments":
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer hub.Close()

	s, f, run := cloudService(t, func(string, string, int) (string, any) {
		return "ok", localrun.ToolResponse{Content: "the cloud's"}
	})
	s.cfg.GitHubAPI = hub.URL
	ses := newSession(s, run("t"), localrun.Claim{GitHubToken: "ghs_run"})
	ses.snap.Task, ses.claimedAt = task, time.Now()
	ses.b.Repository.RemoteURL = "https://github.com/acme/demo.git"
	ses.token, ses.tokenAt = "ghs_run", time.Now()
	ses.hub = newGitHub(ses)
	look := func(args string) string {
		ses.forget()
		return ses.callTool(context.Background(), pullRequestTool, args).Content
	}

	require.Contains(t, look(`{"include_diff":false}`), "abc123")
	require.Zero(t, f.count("tool"))
	url, ok := ses.hub.open(context.Background())
	require.True(t, ok)
	require.Equal(t, task.PRURL, url)
	mu.Lock()
	require.Equal(t, map[string]bool{"Bearer ghs_run": true}, auth)
	fail = "/pulls/7/files"
	mu.Unlock()

	require.Equal(t, "the cloud's", look(`{"include_diff":false}`), "a part could not be read")
	require.Equal(t, "the cloud's", look(`{"task_id":"`+uuid.NewString()+`","include_diff":false}`), "another task")
	require.Equal(t, 2, f.count("tool"))
}
