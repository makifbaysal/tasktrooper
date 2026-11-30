package boardruns

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/board"
	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// fakeCloud answers each call with the code the test gives; "" is a 504 from
// something in between, "ok" the answer, "status:N" a plain one and
// "gateway:code" the gateway's.
type fakeCloud struct {
	mu    sync.Mutex
	calls []string
	next  func(op, token string, n int) (code string, body any)
	keys  []string
	body  func(op string, raw []byte)
}

func (f *fakeCloud) count(op string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == op {
			n++
		}
	}
	return n
}

func (f *fakeCloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	op := filepath.Base(r.URL.Path)
	var req struct {
		Key string `json:"key"`
	}
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &req)
	if f.body != nil {
		f.body(op, raw)
	}
	f.mu.Lock()
	f.calls = append(f.calls, op)
	f.keys = append(f.keys, req.Key)
	n := len(f.calls)
	f.mu.Unlock()
	code, body := f.next(op, r.Header.Get("Authorization"), n)
	if status, ok := strings.CutPrefix(code, "status:"); ok {
		n, _ := strconv.Atoi(status)
		w.WriteHeader(n)
		return
	}
	if gateway, ok := strings.CutPrefix(code, "gateway:"); ok {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "unknown tenant", "code": gateway})
		return
	}
	switch code {
	case "ok":
		_ = json.NewEncoder(w).Encode(body)
	case "":
		w.WriteHeader(http.StatusGatewayTimeout)
	default:
		var e localrun.ErrorBody
		e.Error.Code, e.Error.Message = code, code
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(e)
	}
}

func cloudService(t *testing.T, next func(op, token string, n int) (string, any)) (*Service, *fakeCloud, func(token string) *localRun) {
	t.Helper()
	f := &fakeCloud{next: next}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	s, err := New(Config{DataDir: t.TempDir(), CloudURL: srv.URL})
	require.NoError(t, err)
	s.cloud.wait = func(ctx context.Context, _ time.Duration) error { return sleep(ctx, time.Millisecond) }
	return s, f, func(token string) *localRun {
		return &localRun{held: heldRun{Offer: localrun.Offer{RunID: uuid.NewString(), TenantID: uuid.NewString(), Token: token, BaseURL: srv.URL}},
			token: token, cancel: func() {}, done: make(chan struct{})}
	}
}

func TestARunThatCannotBeTakenKeepsNoOtherFromGoingOn(t *testing.T) {
	for _, code := range []string{localrun.CodeBusy, localrun.CodeStale, localrun.CodePending, ""} {
		s, f, run := cloudService(t, func(_, token string, _ int) (string, any) {
			if token == "Bearer bad" {
				return code, nil
			}
			return "ok", localrun.Claim{}
		})
		ctx, stop := context.WithCancel(context.Background())
		ended := make(chan struct{})
		go func() { defer close(ended); _, _, _ = s.claim(ctx, run("bad")) }()
		require.Eventually(t, func() bool { return f.count("claim") > 2 }, 5*time.Second, time.Millisecond)
		_, release, err := s.claim(context.Background(), run("good"))
		require.NoError(t, err, code)
		release()
		stop()
		<-ended
		require.Zero(t, s.going)
	}
}

func TestARunThatIsBusyWaitsBeforeItAsksAgain(t *testing.T) {
	s, f, run := cloudService(t, func(string, string, int) (string, any) { return localrun.CodeBusy, nil })
	s.cloud.wait = sleep
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, _, err := s.claim(ctx, run("t"))
	require.Error(t, err)
	require.Equal(t, 1, f.count("claim"))
}

func TestAClaimTheServerKeepsFailingIsGivenBack(t *testing.T) {
	s, f, run := cloudService(t, func(op, _ string, _ int) (string, any) {
		if op == "release" {
			return "ok", struct{}{}
		}
		return localrun.CodeRetry, nil
	})
	_, _, err := s.claim(context.Background(), run("t"))
	require.Error(t, err)
	require.Equal(t, maxClaims, f.count("claim"))
	require.Equal(t, 1, f.count("release"))
	require.Zero(t, s.going)
}

func TestAWriteGoesOnUntilItIsAnsweredUnderOneKey(t *testing.T) {
	codes := []string{"", "", localrun.CodeRetry, localrun.CodePending, localrun.CodeStale, "", "", "", "ok"}
	s, f, run := cloudService(t, func(_, _ string, n int) (string, any) { return codes[n-1], localrun.CallResponse{} })
	ses := newSession(s, run("t"), localrun.Claim{})
	_, err := ses.write(context.Background(), board.LocalWrite{Kind: board.LocalWriteMove})
	require.NoError(t, err)
	require.Len(t, f.keys, len(codes))
	for _, k := range f.keys {
		require.Equal(t, f.keys[0], k)
	}
	require.NoError(t, ses.unmade)
}

func TestAnUnansweredHandOffIsNoCompletedRun(t *testing.T) {
	s, _, run := cloudService(t, func(string, string, int) (string, any) { return localrun.CodeBad, nil })
	ses := newSession(s, run("t"), localrun.Claim{})
	_, err := ses.write(context.Background(), board.LocalWrite{Kind: board.LocalWriteComment})
	require.Error(t, err)
	require.NoError(t, ses.unmade)
	for _, kind := range []string{board.LocalWriteMove, board.LocalWriteBlock, board.LocalWritePark, board.LocalWriteAsk, board.LocalWritePR} {
		ses.unmade = nil
		_, err = ses.write(context.Background(), board.LocalWrite{Kind: kind})
		require.Error(t, err)
		require.Error(t, ses.unmade, kind)
	}
	ses.result = &domain.TaskAgentRun{Status: domain.TaskAgentRunStatusCompleted, Summary: "done"}
	require.Equal(t, domain.TaskAgentRunStatusFailed, ses.ended().Result.Status)
	require.Contains(t, ses.ended().Result.Summary, "done")
	s.end()
	require.Nil(t, ses.ended(), "a closing app makes it again")
}

func TestARefusalKeepsItsKind(t *testing.T) {
	for _, refused := range []bool{true, false} {
		s, _, run := cloudService(t, func(string, string, int) (string, any) {
			return "ok", localrun.CallResponse{Refused: "the gate says no", MoveRefused: refused}
		})
		ses := newSession(s, run("t"), localrun.Claim{})
		_, err := ses.write(context.Background(), board.LocalWrite{Kind: board.LocalWriteMove})
		require.EqualError(t, err, "the gate says no")
		require.Equal(t, refused, domain.IsMoveRefusal(err))
		require.NoError(t, ses.unmade, "a refusal is an answer")
	}
}

func TestAResultTheBoardCannotStoreEndsFailed(t *testing.T) {
	s, f, run := cloudService(t, func(_, _ string, n int) (string, any) {
		if n == 1 {
			return localrun.CodeBad, nil
		}
		return "ok", nil
	})
	r := run("t")
	r.held.Result = &localrun.FinishRequest{Result: port.LocalRunResult{Status: domain.TaskAgentRunStatusCompleted}, Usage: make([]domain.LLMUsageRecord, 3)}
	require.False(t, s.finish(context.Background(), r))
	require.Equal(t, 2, f.count("finish"))
	require.Equal(t, domain.TaskAgentRunStatusFailed, r.held.Result.Result.Status)
	require.Empty(t, r.held.Result.Usage)
}

func TestTwoRunsOfATaskAreNeverAtOnce(t *testing.T) {
	s, _, run := cloudService(t, func(string, string, int) (string, any) { return "ok", nil })
	task := uuid.New()
	first, second := run("1"), run("2")
	require.NoError(t, s.alone(context.Background(), first, task))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	require.Error(t, s.alone(ctx, second, task), "the older one still goes on")
	require.True(t, first.stopped())
	s.leave(second, task)
	s.byTask[task] = first
	close(first.done)
	require.NoError(t, s.alone(context.Background(), second, task))
	require.False(t, second.stopped())
}

type countedPushes struct {
	port.RemoteCheckouts
	n int
}

func (c *countedPushes) CommitPush(context.Context, string, port.RemoteCommitPush) (port.CheckoutPushResult, error) {
	c.n++
	return port.CheckoutPushResult{}, nil
}

func TestNothingIsPushedForARunThatIsGone(t *testing.T) {
	code := "ok"
	s, f, run := cloudService(t, func(string, string, int) (string, any) { return code, localrun.CallResponse{} })
	ses := newSession(s, run("t"), localrun.Claim{})
	pushes := &countedPushes{}
	push := func() error {
		_, err := checkouts{pushes, ses}.CommitPush(context.Background(), "m", port.RemoteCommitPush{})
		return err
	}
	require.NoError(t, push())
	require.NoError(t, push())
	require.Equal(t, 1, f.count("call"), "one look is enough for both")
	code, ses.snapAt = localrun.CodeGone, time.Time{}
	require.Error(t, push())
	require.Equal(t, 2, pushes.n)
	require.True(t, ses.run.stopped())
}
