package audiencejobs_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/audience"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/platform/executor/audiencejobs"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

type cli struct {
	port.TaskExecutor
	mu   sync.Mutex
	runs []domain.TaskExecution
}

func (*cli) Supports(domain.LLMProviderType) bool { return true }

func (c *cli) Execute(_ context.Context, req domain.TaskExecution) (domain.AgentResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.runs = append(c.runs, req)
	return domain.AgentResponse{Message: domain.Message{Content: `{"personas":[{"name":"Ayse"},{"name":"Bora"}]}`}}, nil
}

// A build on Claude Code: a session that reaches nothing of the computer, and
// nothing but this job's token sent to the paired server.
func TestABuildRunsAsAnAnswerOnlySession(t *testing.T) {
	id, tenant := uuid.NewString(), uuid.NewString()
	finished := make(chan audience.JobFinishRequest, 1)
	stops := map[string]int{}
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer the-token" || r.URL.Query().Get("t") != tenant {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if stops[r.URL.Path]++; stops[r.URL.Path] == 1 {
			w.WriteHeader(http.StatusBadGateway) // a deploy
			return
		}
		switch r.URL.Path {
		case "/api/local-runs/audience-claim":
			_ = json.NewEncoder(w).Encode(audience.JobSnapshot{
				Job:      audience.Job{Kind: audience.JobBuild, RefID: uuid.New(), Provider: domain.LLMProviderClaudeCode, Model: "m"},
				Audience: domain.Audience{Name: "a", PersonaTarget: 2, Brief: domain.AudienceBrief{Product: "p"}},
			})
		case "/api/local-runs/audience-finish":
			var req audience.JobFinishRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_, _ = w.Write([]byte(`{"ok":true}`))
			finished <- req
		}
	}))
	defer cloud.Close()
	dir, c := t.TempDir(), &cli{}
	svc, err := audiencejobs.New(audiencejobs.Config{DataDir: dir, CloudURL: cloud.URL, Executor: c, Retry: time.Millisecond})
	require.NoError(t, err)
	defer svc.Shutdown(context.Background())
	require.NoError(t, svc.Offer(audience.JobOffer{JobID: id, TenantID: tenant, BaseURL: cloud.URL, Token: "the-token", MemberUID: "uid-1"}))
	info, err := os.Stat(filepath.Join(dir, "audience-jobs", id+".json"))
	if err == nil {
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	select {
	case req := <-finished:
		require.Empty(t, req.Result.Error)
		require.Len(t, req.Result.Personas, 2)
	case <-time.After(10 * time.Second):
		t.Fatal("the job did not end")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	require.NotEmpty(t, c.runs)
	require.Equal(t, domain.FilesNone, c.runs[0].Files)
	require.Equal(t, "uid-1", c.runs[0].MemberUID)
	require.Empty(t, c.runs[0].WorkDir)
	require.Eventually(t, func() bool {
		left, _ := os.ReadDir(filepath.Join(dir, "audience-jobs"))
		return len(left) == 0
	}, 5*time.Second, 10*time.Millisecond)
}

func TestAServerThatIsDoneWithAJobIsNotAskedAgain(t *testing.T) {
	for _, status := range []int{http.StatusGone, http.StatusUpgradeRequired} {
		cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if filepath.Base(r.URL.Path) == "audience-finish" {
				_, _ = w.Write([]byte(`{}`))
				return
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"code":"x","message":"over"}}`))
		}))
		dir := t.TempDir()
		svc, err := audiencejobs.New(audiencejobs.Config{DataDir: dir, CloudURL: cloud.URL, Executor: &cli{}, Retry: time.Millisecond})
		require.NoError(t, err)
		require.NoError(t, svc.Offer(audience.JobOffer{JobID: uuid.NewString(), TenantID: uuid.NewString(), BaseURL: cloud.URL, Token: "t", MemberUID: "u"}))
		require.Eventually(t, func() bool {
			left, _ := os.ReadDir(filepath.Join(dir, "audience-jobs"))
			return len(left) == 0
		}, 5*time.Second, 10*time.Millisecond)
		svc.Shutdown(context.Background())
		cloud.Close()
	}
}
