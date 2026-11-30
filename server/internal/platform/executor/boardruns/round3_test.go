package boardruns

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/runner"
)

// 3

func TestWhatARunWaitsForIsAskedForAgainWhenTheBoardSpeaksOfIt(t *testing.T) {
	_, f, run := cloudService(t, func(_, _ string, n int) (string, any) {
		if n < 3 {
			return "", nil
		}
		return "ok", struct{}{}
	})
	s, err := New(Config{DataDir: t.TempDir(), CloudURL: run("t").held.Offer.BaseURL})
	require.NoError(t, err)
	r := run("t")
	r.heard = make(chan struct{}, 1)
	s.runs[r.held.Offer.RunID] = r
	done := make(chan error, 1)
	go func() {
		done <- s.cloud.settle(context.Background(), r.held.Offer, "finish", nil, nil, nil, r.heard)
	}()
	for n := 1; n < 3; n++ {
		require.Eventually(t, func() bool { return f.count("finish") == n }, 2*time.Second, time.Millisecond)
		require.NoError(t, s.Offer(r.held.Offer))
	}
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("it waited its time out")
	}
}

// 6

func TestARunWhoseSessionNeverEndsSaysSo(t *testing.T) {
	defer func(d time.Duration) { stopWithin = d }(stopWithin)
	stopWithin = 5 * time.Second
	s, f, run := cloudService(t, func(string, string, int) (string, any) { return "ok", struct{}{} })
	s.cfg.Runner = runner.NewLocal(roundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("away") }))
	r := run("t")
	r.held.CallID, r.held.Session = "call", "session-1"
	require.False(t, s.carryOut(context.Background(), r))
	require.Equal(t, 1, f.count("finish"))
	require.Zero(t, f.count("claim"))
	require.NotNil(t, r.held.Result)
	require.Contains(t, r.held.Result.Result.Summary, "could not be stopped")
	require.Equal(t, "session-1", r.held.Result.Result.CLISessionID)
}
