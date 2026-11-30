package boardruns

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/runner"
	"github.com/makifbaysal/tasktrooper/server/internal/application/board"
	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// order writes down what happened in which order.
type order struct {
	mu  sync.Mutex
	all []string
}

func (o *order) add(v string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.all = append(o.all, v)
	n := 0
	for _, x := range o.all {
		if x == v {
			n++
		}
	}
	return n
}

// C

func TestASessionIsStoppedBeforeARunIsAskedForOrGivenBack(t *testing.T) {
	var o order
	var released localrun.ReleaseRequest
	s, f, run := cloudService(t, func(op, _ string, _ int) (string, any) {
		o.add(op)
		if op == "release" {
			return "ok", struct{}{}
		}
		return localrun.CodeRetry, nil
	})
	f.body = func(op string, raw []byte) {
		if op == "release" {
			_ = json.Unmarshal(raw, &released)
		}
	}
	s.cfg.Runner = runner.NewLocal(roundTrip(func(*http.Request) (*http.Response, error) {
		// The runner answers neither the first two nor, before the release, the next.
		if n := o.add("cancel"); n < 3 || n == 4 {
			return nil, errors.New("the runner is away")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	}))
	r := run("t")
	r.held.CallID, r.held.Session, r.held.Member = "call", "session-1", "m"
	_, _, err := s.claim(context.Background(), r)
	require.Error(t, err)
	want := append([]string{"cancel", "cancel", "cancel"}, strings.Split(strings.Repeat("claim ", maxClaims-1)+"claim", " ")...)
	require.Equal(t, append(want, "cancel", "cancel", "release"), o.all)
	require.Equal(t, "session-1", released.Session)
}

func TestARunWhoseSessionCannotBeStoppedIsNotGivenBack(t *testing.T) {
	s, f, run := cloudService(t, func(string, string, int) (string, any) { return localrun.CodeRetry, nil })
	s.cfg.Runner = runner.NewLocal(roundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("away") }))
	r := run("t")
	r.held.CallID = "call"
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, _, err := s.claim(ctx, r)
	require.Error(t, err)
	require.Zero(t, len(f.calls))
}

// D

func TestARunOfACompanyThatIsGoneEnds(t *testing.T) {
	s, f, run := cloudService(t, func(string, string, int) (string, any) { return "gateway:" + codeUnroutable, nil })
	ses := newSession(s, run("t"), localrun.Claim{})
	_, err := ses.write(context.Background(), board.LocalWrite{Kind: board.LocalWriteMove})
	require.Error(t, err)
	require.True(t, ses.run.stopped())
	require.Len(t, f.calls, 1)
	ses.run.place.give()
	r := run("t")
	r.held.Result = &localrun.FinishRequest{}
	require.False(t, s.finish(context.Background(), r))
	_, _, err = s.claim(context.Background(), run("t"))
	require.Error(t, err)
	require.Len(t, f.calls, 3)
}

func TestAPlainRefusalIsFinalAfterAWhile(t *testing.T) {
	s, f, run := cloudService(t, func(string, string, int) (string, any) { return "status:400", nil })
	ses := newSession(s, run("t"), localrun.Claim{})
	_, err := ses.write(context.Background(), board.LocalWrite{Kind: board.LocalWriteMove})
	require.Equal(t, codeRefused, refusalCode(err))
	require.Len(t, f.calls, maxRefusals)
	require.Error(t, ses.unmade)
	ses.run.place.give()
	_, _, err = s.claim(context.Background(), run("t"))
	require.Equal(t, codeRefused, refusalCode(err))
	require.Len(t, f.calls, 2*maxRefusals)
}

// A 404 is also what a server before this one answers, during a rollback.
func TestWhatAnotherServerMayAnswerIsWaitedFor(t *testing.T) {
	for _, status := range []string{"404", "401", "408", "425", "429", "500", "503"} {
		s, f, run := cloudService(t, func(_, _ string, n int) (string, any) {
			if n <= 3*maxRefusals {
				return "status:" + status, nil
			}
			return "ok", localrun.CallResponse{}
		})
		ses := newSession(s, run("t"), localrun.Claim{})
		_, err := ses.write(context.Background(), board.LocalWrite{Kind: board.LocalWriteMove})
		require.NoError(t, err, status)
		require.Len(t, f.calls, 3*maxRefusals+1, status)
	}
}

func TestARunThatWaitsLongHoldsNoPlaceUntilItGoesOn(t *testing.T) {
	s, _, run := cloudService(t, nil)
	other := make(chan struct{})
	leave := make(chan struct{})
	f := func(_, _ string, n int) (string, any) {
		if n < 8 {
			return "", nil
		}
		if n == 8 {
			release, err := s.room(context.Background())
			require.NoError(t, err)
			close(other)
			go func() { <-leave; release() }()
		}
		return "ok", localrun.CallResponse{}
	}
	s2, _, run2 := cloudService(t, f)
	s.limit, s2.limit = 1, 1
	_ = run
	r := run2("t")
	release, err := s.room(context.Background())
	require.NoError(t, err)
	r.place.set(release)
	ses := newSession(s2, r, localrun.Claim{})
	ses.svc = s
	s.cloud = s2.cloud
	done := make(chan error, 1)
	go func() {
		_, err := ses.write(context.Background(), board.LocalWrite{Kind: board.LocalWriteMove})
		done <- err
	}()
	<-other
	select {
	case <-done:
		t.Fatal("it went on without a place")
	case <-time.After(100 * time.Millisecond):
	}
	close(leave)
	require.NoError(t, <-done)
	require.Equal(t, 1, s.going)
	r.place.give()
	r.place.give()
	require.Zero(t, s.going)
}

// E

func TestHowARunEndedIsKeptBeforeItsHandOff(t *testing.T) {
	s, _, run := cloudService(t, nil)
	r := run("t")
	ses := newSession(s, r, localrun.Claim{})
	ses.usage = []domain.LLMUsageRecord{{Model: "m"}}
	at := time.Now().Add(time.Hour)
	_, err := runStore{s: ses}.Update(context.Background(), domain.TaskAgentRun{Status: domain.TaskAgentRunStatusCompleted, Summary: "limit", QuotaResumeAt: &at})
	require.NoError(t, err)
	path, err := s.held.path(r.held.Offer.RunID)
	require.NoError(t, err)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var h heldRun
	require.NoError(t, json.Unmarshal(raw, &h))
	require.Equal(t, "limit", h.Ended.Result.Summary)
	require.NotNil(t, h.Ended.Result.QuotaResumeAt)
	require.Len(t, h.Ended.Usage, 1)
	require.Nil(t, h.Result, "its hand-offs are still to be made")
}

// A

func TestALostHandOffIsNoCompletedRun(t *testing.T) {
	s, f, run := cloudService(t, func(string, string, int) (string, any) { return localrun.CodeLost, nil })
	ses := newSession(s, run("t"), localrun.Claim{})
	_, err := ses.write(context.Background(), board.LocalWrite{Kind: board.LocalWritePark})
	require.Error(t, err)
	require.Len(t, f.calls, 1)
	ses.result = &domain.TaskAgentRun{Status: domain.TaskAgentRunStatusCompleted}
	require.Equal(t, domain.TaskAgentRunStatusFailed, ses.ended().Result.Status)
}

// G

func TestAReadIsAnsweredFromMemoryOnlyForAWhile(t *testing.T) {
	s, f, run := cloudService(t, func(op, _ string, _ int) (string, any) {
		if op == "call" {
			return "ok", localrun.CallResponse{Reads: []localrun.Read{{Name: "list_task_comments", Arguments: "{}", Content: `{"comments":["STOP"]}`}}}
		}
		return "ok", localrun.ToolResponse{Content: "incidents"}
	})
	ses := newSession(s, run("t"), localrun.Claim{Reads: []localrun.Read{{Name: "list_task_comments", Arguments: "{}", Content: `{"comments":[]}`}}})
	read := func(name string) string {
		return ses.callTool(context.Background(), name, "{}").Content
	}
	require.Equal(t, "incidents", read("list_incidents"))
	require.Equal(t, "incidents", read("list_incidents"))
	require.Equal(t, 1, f.count("tool"))
	for key, hit := range ses.reads {
		hit.until = time.Now().Add(-time.Second)
		ses.reads[key] = hit
	}
	read("list_incidents")
	require.Equal(t, 2, f.count("tool"), "a list gets old too")

	require.Equal(t, `{"comments":[]}`, read("list_task_comments"))
	ses.snapAt, ses.claimedAt = time.Now().Add(-heldTTL), time.Now().Add(-heldTTL)
	require.Contains(t, read("list_task_comments"), "STOP")
	require.Contains(t, read("list_task_comments"), "STOP")
	require.Equal(t, 1, f.count("call"), "one look is enough for both")
}

func TestAnOldReadIsNotAnsweredWhenTheBoardIsAway(t *testing.T) {
	s, _, run := cloudService(t, func(string, string, int) (string, any) { return "", nil })
	ses := newSession(s, run("t"), localrun.Claim{Reads: []localrun.Read{{Name: "list_task_comments", Arguments: "{}", Content: `{}`}}})
	ses.snapAt, ses.claimedAt = time.Time{}, time.Time{}
	res := ses.callTool(context.Background(), "list_task_comments", "{}")
	require.True(t, res.IsError)
}

// H

func TestASlowToolCallIsWaitedForUnderItsKey(t *testing.T) {
	s, f, run := cloudService(t, func(_, _ string, n int) (string, any) {
		switch {
		case n == 1:
			return "", nil
		case n <= 5*callAttempts:
			return localrun.CodePending, nil
		}
		return "ok", localrun.ToolResponse{Content: "made"}
	})
	res := newSession(s, run("t"), localrun.Claim{}).callTool(context.Background(), "add_task_comment", `{}`)
	require.False(t, res.IsError, res.Content)
	require.Equal(t, "made", res.Content)
	for _, k := range f.keys {
		require.Equal(t, f.keys[0], k)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	s.cloud.wait = sleep
	f.next = func(string, string, int) (string, any) { return localrun.CodePending, nil }
	require.Error(t, s.cloud.write(ctx, run("t").held.Offer, "tool", localrun.ToolRequest{}, nil), "until the call is given up")
}
