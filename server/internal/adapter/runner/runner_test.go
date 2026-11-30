package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

func newTestClient(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c := NewLocal(http.DefaultTransport)
	c.baseURL = srv.URL
	c.ledger = newMemoryLedger()
	c.cancelGrace = 50 * time.Millisecond
	c.cancelTimeout = time.Second
	c.reattachWindow = 2 * time.Second
	c.reattachFirst = 10 * time.Millisecond
	c.reattachMax = 50 * time.Millisecond
	return c, srv
}

func TestAClientIsConfiguredAndNoneIsNot(t *testing.T) {
	require.True(t, NewLocal(NewLoopback()).Configured())
	require.False(t, (*Client)(nil).Configured())
}

func TestDo_PicksVerbByParams(t *testing.T) {
	var gotMethod, gotMember string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotMember = r.Header.Get("X-Runner-Member")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	raw, err := c.Do(context.Background(), "member-1", port.RunnerCall{Method: "preflight.report"})
	require.NoError(t, err)
	require.JSONEq(t, `{"ok":true}`, string(raw))
	require.Equal(t, http.MethodGet, gotMethod, "a paramless call is a GET")
	require.Equal(t, "member-1", gotMember)
}

func TestDo_POSTWithParams(t *testing.T) {
	var gotMethod, gotBody string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		body := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(body)
		gotBody = string(body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"rel":"repo/task-1"}`))
	})
	_, err := c.Do(context.Background(), "member-1", port.RunnerCall{
		Method: "workspace.prepare",
		Params: map[string]string{"repo_url": "git@example.com:a/b.git", "dir": "b/task-1"},
	})
	require.NoError(t, err)
	require.Equal(t, http.MethodPost, gotMethod)
	require.Contains(t, gotBody, "repo_url")
	require.Contains(t, gotBody, `"id"`, "the transport splices its own call id in")
}

func writeNDJSON(w http.ResponseWriter, lines ...string) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	for _, line := range lines {
		_, _ = fmt.Fprintln(w, line)
		if flusher != nil {
			flusher.Flush()
		}
	}
}

func TestDo_NDJSONStream_StartedOutputDone(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		writeNDJSON(w,
			fmt.Sprintf(`{"v":1,"id":%q,"event":"started"}`, body.ID),
			fmt.Sprintf(`{"v":1,"id":%q,"event":"output","stream":"stdout","data":"hi"}`, body.ID),
			fmt.Sprintf(`{"v":1,"id":%q,"event":"done","ok":true,"result":{"exit_code":0}}`, body.ID),
		)
	})

	var got []string
	raw, err := c.Do(context.Background(), "member-1", port.RunnerCall{
		Method: "claude.run",
		Params: map[string]string{"workspace": "repo/task-1", "prompt": "go"},
		OnOutput: func(stream, data string) {
			got = append(got, stream+":"+data)
		},
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"exit_code":0}`, string(raw))
	require.Equal(t, []string{"stdout:hi"}, got)
}

func TestDo_NDJSON_IDMismatch(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeNDJSON(w, `{"v":1,"id":"someone-elses-call","event":"done","ok":true,"result":{}}`)
	})
	_, err := c.Do(context.Background(), "member-1", port.RunnerCall{Method: "claude.run", Params: map[string]string{"a": "b"}})
	require.Error(t, err)
	require.Contains(t, err.Error(), "on call")
}

func TestDo_NDJSON_EOFWithoutDone(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeNDJSON(w, `{"v":1,"event":"started"}`)
	})
	_, err := c.Do(context.Background(), "member-1", port.RunnerCall{Method: "claude.run", Params: map[string]string{"a": "b"}})
	require.ErrorIs(t, err, ErrIncomplete)
	require.ErrorIs(t, err, domain.ErrRunnerConnectionLost, "the board runner recognises a dropped tunnel by the domain sentinel")
	_, isBlock := domain.RunnerBlockOf(err)
	require.False(t, isBlock, "a chat still sees a plain failure, not a 409 about an absent computer")
	_, parks := domain.RunnerParkOf(err)
	require.True(t, parks, "a board run parks on it")
}

func TestDo_Cancel_SendsPostToCancelPath(t *testing.T) {
	// cancelled is closed by the /cancel handler, so the streaming handler's
	// `done` write is ordered strictly AFTER the cancel round-trip actually
	// reached the server — otherwise the two are two independent concurrent
	// network calls and the test would race.
	cancelled := make(chan struct{})
	var cancelHits int
	var mu sync.Mutex

	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			mu.Lock()
			cancelHits++
			mu.Unlock()
			close(cancelled)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"v":1,"cancelled":true}`))
			return
		}
		var body struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		_, _ = fmt.Fprintf(w, `{"v":1,"id":%q,"event":"started"}%s`, body.ID, "\n")
		flusher.Flush()
		<-cancelled
		_, _ = fmt.Fprintf(w, `{"v":1,"id":%q,"event":"done","ok":false,"error":{"code":"cancelled","message":"stopped"}}%s`, body.ID, "\n")
		flusher.Flush()
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := c.Do(ctx, "member-1", port.RunnerCall{Method: "claude.run", Params: map[string]string{"a": "b"}})
		done <- err
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()

	err := <-done
	require.Error(t, err)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 1, cancelHits)
}

func TestDo_RunnerNotAttached_409(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"no mac","code":"runner_not_attached"}`))
	})
	_, err := c.Do(context.Background(), "member-1", port.RunnerCall{Method: "claude.run", Params: map[string]string{"a": "b"}})
	block, ok := domain.RunnerBlockOf(err)
	require.True(t, ok)
	require.False(t, block.NotReady)
	require.Equal(t, "member-1", block.MemberUID)
}

func TestDo_NotReady_409(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"v":1,"error":{"code":"not_ready","message":"starting up"}}`))
	})
	_, err := c.Do(context.Background(), "member-1", port.RunnerCall{Method: "preflight.report"})
	block, ok := domain.RunnerBlockOf(err)
	require.True(t, ok)
	require.True(t, block.NotReady)
}

func TestDo_BareConflictWithNoCode_TreatedAsNotReady(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
	})
	_, err := c.Do(context.Background(), "member-1", port.RunnerCall{Method: "preflight.report"})
	block, ok := domain.RunnerBlockOf(err)
	require.True(t, ok)
	require.True(t, block.NotReady)
}

// memoryLedger is the ledger a server keeps in its database.
type memoryLedger struct {
	mu   sync.Mutex
	refs map[string]port.RunnerRunRef
}

func newMemoryLedger() *memoryLedger { return &memoryLedger{refs: map[string]port.RunnerRunRef{}} }

func (m *memoryLedger) Remember(_ context.Context, key string, ref port.RunnerRunRef) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refs[key] = ref
	return nil
}

func (m *memoryLedger) Lookup(_ context.Context, key string) (port.RunnerRunRef, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ref, ok := m.refs[key]
	return ref, ok, nil
}

func (m *memoryLedger) Forget(_ context.Context, key, callID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ref, ok := m.refs[key]; ok && ref.CallID == callID {
		delete(m.refs, key)
	}
	return nil
}
