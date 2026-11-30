package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

func TestNewCheckoutsWithoutATransportIsNil(t *testing.T) {
	require.Nil(t, NewCheckouts(nil))
	require.False(t, NewCheckouts(nil).Available())
	var unconfigured *Client
	require.Nil(t, NewCheckouts(unconfigured))
}

func TestVerifyStreamsEventsAndReadsTheVerdict(t *testing.T) {
	var path string
	var body map[string]any
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		id := body["id"].(string)
		writeNDJSON(w,
			fmt.Sprintf(`{"v":1,"id":%q,"event":"started"}`, id),
			fmt.Sprintf(`{"v":1,"id":%q,"event":"event","payload":{"kind":"verify_stage","phase":"finished","name":"go","outcome":"failed"}}`, id),
			fmt.Sprintf(`{"v":1,"id":%q,"event":"done","ok":true,"result":{"passed":false,"report":"$ go test\nFAIL","duration_ms":12}}`, id),
		)
	})

	var events []string
	res, err := NewCheckouts(c).Verify(context.Background(), "member-1", port.RemoteVerify{
		Workspace:     "/demo/task-1/",
		Commands:      []domain.LocalCommand{{Dir: "api", Argv: []string{"go", "test", "./..."}}, {}},
		VerifyCommand: "make check",
		Coverage:      port.RemoteQualityGate{Enabled: true, Threshold: 80},
		Env:           map[string]string{"GOTOOLCHAIN": "go1.24.3"},
	}, func(p json.RawMessage) { events = append(events, string(p)) })
	require.NoError(t, err)
	require.Equal(t, ForwardPrefix+MethodVerify, path)
	require.False(t, res.Passed)
	require.Equal(t, "$ go test\nFAIL", res.Report)
	require.Len(t, events, 1)
	require.Contains(t, events[0], "verify_stage")

	require.Equal(t, "demo/task-1", body["workspace"])
	require.Equal(t, "make check", body["verify_command"])
	require.Len(t, body["commands"], 1, "an empty command is not sent")
	require.NotEmpty(t, body["id"], "the runner registers the pass under the transport's call id")
	quality := body["quality"].(map[string]any)
	require.Equal(t, true, quality["coverage"].(map[string]any)["enabled"])
	require.Equal(t, 80.0, quality["coverage"].(map[string]any)["threshold"])
	require.Positive(t, body["timeout_ms"])
}

func TestStatusAndDiffAreDocuments(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case ForwardPrefix + MethodGitStatus:
			_, _ = w.Write([]byte(`{"branch":"feature/tt-1","head":"abc","clean":false,"files":[{"path":"a.go","index":".","worktree":"M"}]}`))
		case ForwardPrefix + MethodGitDiff:
			raw, _ := io.ReadAll(r.Body)
			if strings.Contains(string(raw), `"name_only":true`) {
				_, _ = w.Write([]byte(`{"base":"b","files":["a.go"]}`))
				return
			}
			_, _ = w.Write([]byte(`{"base":"b","files":["a.go"],"stat":" a.go | 1 +","patch":"+x"}`))
		default:
			http.NotFound(w, r)
		}
	})
	co := NewCheckouts(c)

	status, err := co.Status(context.Background(), "member-1", "demo/task-1")
	require.NoError(t, err)
	require.Equal(t, "feature/tt-1", status.Branch)
	require.Len(t, status.Files, 1)

	diff, err := co.Diff(context.Background(), "member-1", "demo/task-1", port.CheckoutDiffQuery{})
	require.NoError(t, err)
	require.Equal(t, "+x", diff.Patch)

	names, err := co.Diff(context.Background(), "member-1", "demo/task-1", port.CheckoutDiffQuery{NameOnly: true})
	require.NoError(t, err)
	require.Equal(t, []string{"a.go"}, names.Files)
	require.Empty(t, names.Patch)
}

func TestAnOldRunnerAnswersUnsupportedMethod(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"v":1,"error":{"code":"unsupported_method","message":"no such method"}}`))
	})
	_, err := NewCheckouts(c).Status(context.Background(), "member-1", "demo/task-1")
	e, ok := ErrorOf(err)
	require.True(t, ok)
	require.Equal(t, CodeUnsupportedMethod, e.Code)
}

func TestCommitPushSendsTheGitHubConnectionOnlyForGitHub(t *testing.T) {
	var bodies []string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"branch":"feature/tt-1","branch_created":true,"head":"def","committed":true,"subject":"feat: x","files":["a.go"]}`))
	})
	c.SetGitHubTokenSource(func(context.Context) (string, error) { return "ghs_secret", nil })
	co := NewCheckouts(c)

	res, err := co.CommitPush(context.Background(), "member-1", port.RemoteCommitPush{
		Workspace: "demo/task-1", Message: "feat: x", Branch: "feature/tt-1", RepoURL: "https://github.com/acme/demo.git",
	})
	require.NoError(t, err)
	require.True(t, res.Committed)
	require.Equal(t, "feat: x", res.Subject)
	require.Contains(t, bodies[0], `"github_token":"ghs_secret"`)
	require.Contains(t, bodies[0], `"branch":"feature/tt-1"`)

	_, err = co.CommitPush(context.Background(), "member-1", port.RemoteCommitPush{
		Workspace: "demo/task-1", Message: "feat: x", Branch: "feature/tt-1", RepoURL: "https://gitlab.com/acme/demo.git",
	})
	require.NoError(t, err)
	require.NotContains(t, bodies[1], "ghs_secret")

	_, err = co.CommitPush(context.Background(), "member-1", port.RemoteCommitPush{Workspace: "demo/task-1", Message: "x"})
	require.Error(t, err, "a commit onto no branch is refused before it is sent")
	require.Len(t, bodies, 2)
}

func TestCommitPushWorkflowScopeRefusalIsTheDomainError(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"v":1,"error":{"code":"upstream","reason":"workflow_scope","message":"refusing to allow an OAuth App to create or update workflow"}}`))
	})
	_, err := NewCheckouts(c).CommitPush(context.Background(), "member-1", port.RemoteCommitPush{
		Workspace: "demo/task-1", Message: "ci: x", Branch: "feature/tt-1",
	})
	require.ErrorIs(t, err, domain.ErrGitHubWorkflowScope)
}

func TestCommitPushOtherUpstreamFailureStaysARunnerError(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"v":1,"error":{"code":"upstream","message":"remote rejected"}}`))
	})
	_, err := NewCheckouts(c).CommitPush(context.Background(), "member-1", port.RemoteCommitPush{
		Workspace: "demo/task-1", Message: "x", Branch: "feature/tt-1",
	})
	require.False(t, errors.Is(err, domain.ErrGitHubWorkflowScope))
	e, ok := ErrorOf(err)
	require.True(t, ok)
	require.Equal(t, CodeUpstream, e.Code)
}
