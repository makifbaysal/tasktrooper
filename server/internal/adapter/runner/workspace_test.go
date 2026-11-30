package runner

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func prepareCapture(t *testing.T) (*Client, *string) {
	t.Helper()
	var body string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"path":"/x/repos/a/default","rel":"repos/a/default","branch":"main","head":"abc","cloned":true}`))
	})
	return c, &body
}

func TestPrepareSendsTheGitHubConnectionForAGitHubRemote(t *testing.T) {
	c, body := prepareCapture(t)
	c.SetGitHubTokenSource(func(context.Context) (string, error) { return "ghs_secret", nil })

	_, err := NewWorkspaces(c).Prepare(context.Background(), "member-1", "https://github.com/acme/a.git", "a/default", "")
	require.NoError(t, err)
	require.Contains(t, *body, `"github_token":"ghs_secret"`)
}

func TestPrepareNeverSendsTheGitHubConnectionElsewhere(t *testing.T) {
	c, body := prepareCapture(t)
	c.SetGitHubTokenSource(func(context.Context) (string, error) { return "ghs_secret", nil })

	for _, remote := range []string{
		"https://gitlab.com/acme/a.git",
		"git@github.com:acme/a.git",
		"https://github.com.evil.example/acme/a.git",
	} {
		_, err := NewWorkspaces(c).Prepare(context.Background(), "member-1", remote, "a/default", "")
		require.NoError(t, err)
		require.NotContains(t, *body, "ghs_secret", remote)
	}
}

func TestPrepareWithoutAConnectionSendsNoToken(t *testing.T) {
	c, body := prepareCapture(t)

	_, err := NewWorkspaces(c).Prepare(context.Background(), "member-1", "https://github.com/acme/a.git", "a/default", "")
	require.NoError(t, err)
	require.NotContains(t, *body, "github_token")
}
