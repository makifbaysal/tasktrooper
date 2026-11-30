package boardruns

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
)

func TestTheMembersLimitBoundsRuns(t *testing.T) {
	s, err := New(Config{DataDir: t.TempDir()})
	require.NoError(t, err)
	full := func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		release, err := s.room(ctx)
		if err == nil {
			release()
		}
		return err != nil
	}
	first, err := s.room(context.Background())
	require.NoError(t, err)
	require.True(t, full(), "one until the limit is known")
	s.setLimit(localrun.Claim{MaxAgents: 3, MaxTasks: 2})
	second, err := s.room(context.Background())
	require.NoError(t, err)
	require.True(t, full(), "the smaller limit counts")
	s.setLimit(localrun.Claim{})
	require.False(t, full(), "0 is no limit")
	first()
	first()
	second()
	require.Zero(t, s.going)
}

func TestOfferAddresses(t *testing.T) {
	good := localrun.Offer{RunID: "0b7a1f9e-5f0b-4c39-8f60-111111111111", TenantID: "0b7a1f9e-5f0b-4c39-8f60-222222222222", Token: "t", BaseURL: "https://app.example.com/x"}
	require.NoError(t, validOffer(good))
	for _, u := range []string{"http://app.example.com", "https://u:p@example.com", "https://example.com?a=b", "ftp://127.0.0.1", "", "http://127.0.0.1.example.com"} {
		bad := good
		bad.BaseURL = u
		require.Error(t, validOffer(bad), u)
	}
	local := good
	local.BaseURL = "http://127.0.0.1:8080"
	require.NoError(t, validOffer(local))
	local.RunID = "../../etc/passwd"
	require.Error(t, validOffer(local))
}

func TestRunsAreThePairedServersAlone(t *testing.T) {
	s, f, run := cloudService(t, func(string, string, int) (string, any) { return "ok", struct{}{} })
	foreign := run("t").held
	foreign.Offer.BaseURL = "https://app.example.com"
	require.ErrorContains(t, s.Offer(foreign.Offer), "paired")
	require.NoError(t, s.held.save(foreign))
	s.Start()
	require.Empty(t, s.runs)
	require.Len(t, s.held.load(), 1, "it is there again with its server")
	require.NoError(t, s.cloud.post(context.Background(), foreign.Offer, "finish", nil, nil))
	require.Equal(t, 1, f.count("finish"), "no call leaves the paired server")
	none, err := New(Config{DataDir: t.TempDir()})
	require.NoError(t, err)
	require.Error(t, none.Offer(run("t").held.Offer))
	for a, b := range map[string]string{"https://App.example.com/x": "https://app.example.com:443", "http://127.0.0.1": "http://127.0.0.1:80/"} {
		require.Equal(t, originOf(a), originOf(b))
	}
}

func TestReadsAreKeyedByMeaning(t *testing.T) {
	canon := func(name, args string) string { return localrun.Canonical(name, args, "task-id", "T-1", "repo-id") }
	for _, args := range []string{`{}`, `{"task_id":"task-id"}`, `{"task_id":"t-1"}`, `{"task_id":""}`, `{"task_id":null}`} {
		require.Equal(t, "{}", canon("list_task_documents", args), args)
	}
	require.Equal(t, `{"a":1,"b":2}`, canon("list_x", `{ "b": 2, "a": 1 }`))
	require.NotEqual(t, "{}", canon("list_task_documents", `{"task_id":"T-2"}`))
	require.NotEqual(t, "{}", canon("list_board_tasks", `{"task_id":"T-1"}`), "a filter is not a default")
	require.Equal(t, "{}", canon("get_project_brief", `{"repository_id":"repo-id"}`))
}

func TestHeldCommentsAreCutAsTheToolCutsThem(t *testing.T) {
	var all []string
	for i := range 30 {
		all = append(all, fmt.Sprint(i))
	}
	content := `{"comments":[` + strings.Join(all, ",") + `],"count":30,"task_id":"x"}`
	out, ok := lastComments(content, 0)
	require.True(t, ok)
	require.JSONEq(t, `{"comments":[`+strings.Join(all[10:], ",")+`],"count":20,"task_id":"x"}`, out)
	out, ok = lastComments(content, 500)
	require.True(t, ok)
	require.Equal(t, content, out)
}
