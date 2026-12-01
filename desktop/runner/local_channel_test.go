package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The local channel against an executor this test serves itself, so a reply
// can be watched chunk by chunk and a poll answered when the test says so.

const fakeExecToken = "exec-bearer-0123456789abcdef"

type localExec struct {
	t     *testing.T
	srv   *httptest.Server
	proc  *executorProcess
	queue chan string // one /exec/local.next answer each

	mu       sync.Mutex
	polls    int
	pollBody string
	status   int // a fixed answer to local.next, when not 0
	refuse   bool
	replies  map[string]*localAnswer
	bodies   map[string]string
	cancels  []string
	release  chan struct{}
}

type localAnswer struct {
	status, ctype, auth string
	chunked             bool
	head                chan struct{}
	chunks              chan string
	// broken is set when the post ended without its last chunk.
	broken bool
}

func newLocalExec(t *testing.T) *localExec {
	t.Helper()
	f := &localExec{
		t: t, queue: make(chan string, 1024), release: make(chan struct{}),
		replies: map[string]*localAnswer{}, bodies: map[string]string{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /exec/local.next", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.polls++
		f.pollBody = string(raw)
		status := f.status
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+fakeExecToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		select {
		case call := <-f.queue:
			_, _ = io.WriteString(w, call)
		case <-time.After(150 * time.Millisecond):
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("POST /exec/local.reply/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		refuse := f.refuse
		f.mu.Unlock()
		if refuse {
			w.WriteHeader(http.StatusGone)
			return
		}
		a := f.answer(r.PathValue("id"))
		a.status, a.ctype, a.auth = r.Header.Get(localRunnerStatus), r.Header.Get("Content-Type"), r.Header.Get("Authorization")
		a.chunked = len(r.TransferEncoding) == 1 && r.TransferEncoding[0] == "chunked"
		close(a.head)
		buf := make([]byte, 64*1024)
		for {
			n, err := r.Body.Read(buf)
			if n > 0 {
				a.chunks <- string(buf[:n])
			}
			if err != nil {
				a.broken = err != io.EOF
				close(a.chunks)
				return
			}
		}
	})
	stream := func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var head struct {
			ID    string `json:"id"`
			RunID string `json:"run_id"`
		}
		_ = json.Unmarshal(raw, &head)
		f.mu.Lock()
		f.bodies[r.URL.Path] = string(raw)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-ndjson")
		send := func(s string) {
			_, _ = io.WriteString(w, s+"\n")
			w.(http.Flusher).Flush()
		}
		send(`{"v":1,"id":"` + head.ID + `","event":"started"}`)
		send(`{"v":1,"id":"` + head.ID + `","event":"event","payload":{"text":"` + fakeProviderKey + `"}}`)
		select {
		case <-f.release:
		case <-r.Context().Done():
			return
		}
		send(`{"v":1,"id":"` + head.ID + `","event":"done","ok":true,"result":{}}`)
	}
	mux.HandleFunc("POST /exec/verify", stream)
	mux.HandleFunc("POST /exec/agent.run", stream)
	mux.HandleFunc("POST /exec/llm.complete", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-f.release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, `{"text":"`+fakeProviderKey+`"}`)
	})
	mux.HandleFunc("POST /exec/cancel", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.cancels = append(f.cancels, string(raw))
		f.mu.Unlock()
	})
	board := func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.bodies[r.URL.Path] = string(raw)
		f.mu.Unlock()
		var o boardOffer
		_ = json.Unmarshal(raw, &o)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "offer") {
			w.WriteHeader(http.StatusAccepted)
		}
		_, _ = fmt.Fprintf(w, `{"v":1,"accepted":true,"echo":%q}`, o.Token)
	}
	mux.HandleFunc("POST /exec/board.offer", board)
	mux.HandleFunc("POST /exec/board.stop", board)
	mux.HandleFunc("POST /exec/audience.offer", board)
	mux.HandleFunc("POST /exec/audience.stop", board)
	mux.HandleFunc("POST /exec/audience.page", board)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	t.Cleanup(f.srv.CloseClientConnections)
	f.proc = &executorProcess{base: f.srv.URL, token: fakeExecToken, exited: make(chan struct{})}
	return f
}

func (f *localExec) answer(id string) *localAnswer {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.replies[id] == nil {
		f.replies[id] = &localAnswer{head: make(chan struct{}), chunks: make(chan string, 4096)}
	}
	return f.replies[id]
}

func (f *localExec) call(id, method, params string) {
	if params == "" {
		params = "null"
	}
	f.queue <- fmt.Sprintf(`{"call_id":%q,"method":%q,"params":%s}`, id, method, params)
}

func (f *localExec) pollCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.polls
}

func (a *localAnswer) waitHead(t *testing.T) {
	t.Helper()
	select {
	case <-a.head:
	case <-time.After(10 * time.Second):
		t.Fatal("the answer never started")
	}
}

func (a *localAnswer) next(t *testing.T) string {
	t.Helper()
	select {
	case c, ok := <-a.chunks:
		if !ok {
			t.Fatal("the answer ended early")
		}
		return c
	case <-time.After(10 * time.Second):
		t.Fatal("no more of the answer arrived")
	}
	return ""
}

func (a *localAnswer) rest(t *testing.T) string {
	t.Helper()
	a.waitHead(t)
	var b strings.Builder
	for {
		select {
		case c, ok := <-a.chunks:
			if !ok {
				return b.String()
			}
			b.WriteString(c)
		case <-time.After(10 * time.Second):
			t.Fatalf("the answer never ended; so far %q", b.String())
		}
	}
}

// until reads chunks until want has gone past.
func (a *localAnswer) until(t *testing.T, want string) string {
	t.Helper()
	got := ""
	for !strings.Contains(got, want) {
		got += a.next(t)
	}
	return got
}

var fastLocalTimings = localTimings{
	pollWait:   time.Second,
	pollSlack:  time.Second,
	minBackoff: 20 * time.Millisecond,
	maxBackoff: 80 * time.Millisecond,
	minGap:     20 * time.Millisecond,
	replyGrace: 200 * time.Millisecond,
}

type localHarness struct {
	cfg  config
	st   *state
	exec *localExec
	ch   *localChannel
}

func localConfig(t *testing.T) (config, *state) {
	t.Helper()
	cfg := config{
		runnerURL:       "https://app.example.com/internal/runner/",
		workspaceDir:    t.TempDir(),
		executorBin:     "/nonexistent/executor",
		executorDataDir: filepath.Join(t.TempDir(), "executor"),
		providers:       []providerConfig{{ID: "openai-main", Type: "openai", APIKey: fakeProviderKey}},
	}
	if err := os.Mkdir(filepath.Join(cfg.workspaceDir, "ws"), 0o700); err != nil {
		t.Fatal(err)
	}
	st := newState()
	tm := fastExecutorTimings
	tm.readyWait = 100 * time.Millisecond
	st.executor = newExecutorSupervisor(cfg, func() string { return "" }, tm)
	t.Cleanup(st.runs.close)
	return cfg, st
}

func startLocal(t *testing.T) *localHarness {
	t.Helper()
	cfg, st := localConfig(t)
	f := newLocalExec(t)
	st.executor.publish(f.proc)
	ch := startLocalChannel(context.Background(), cfg, st, fastLocalTimings)
	t.Cleanup(ch.close)
	return &localHarness{cfg: cfg, st: st, exec: f, ch: ch}
}

func TestALocalCallIsServedAndAnswered(t *testing.T) {
	h := startLocal(t)
	h.st.setPreflight(json.RawMessage(`{"os":"test"}`))

	h.exec.call("c-1", "preflight.report", "")
	a := h.exec.answer("c-1")
	if body := a.rest(t); !strings.Contains(body, `"os":"test"`) {
		t.Fatalf("body = %s", body)
	}
	if a.status != "200" || a.ctype != "application/json" || a.auth != "Bearer "+fakeExecToken || !a.chunked {
		t.Fatalf("answer = %+v, want 200 JSON, the bearer, chunked", a)
	}
	h.exec.mu.Lock()
	body := h.exec.pollBody
	h.exec.mu.Unlock()
	if body != `{"max_wait_ms":1000}` {
		t.Errorf("poll body = %s", body)
	}

	// An absent params is a GET too; an object is a POST with it as the body.
	h.exec.queue <- `{"call_id":"c-2","method":"preflight.report"}`
	if a := h.exec.answer("c-2"); !strings.Contains(a.rest(t), `"os"`) || a.status != "200" {
		t.Fatalf("absent params answered %s", a.status)
	}
	h.exec.call("c-3", "run.status", `{"id":"nothing"}`)
	if body := h.exec.answer("c-3").rest(t); !strings.Contains(body, `"state":"unknown"`) {
		t.Fatalf("run.status = %s", body)
	}
	h.exec.call("c-4", "run.status", "")
	if a := h.exec.answer("c-4"); !strings.Contains(a.rest(t), codeUnsupportedMethod) || a.status != "404" {
		t.Fatalf("GET on a POST method answered %s", a.status)
	}
}

func TestLocalCallsAreValidated(t *testing.T) {
	h := startLocal(t)
	refused := []struct{ method, code string }{
		{"../claude.run", codeBadRequest},
		{"claude.run/../x", codeBadRequest},
		{"mobile.appium/session", codeBadRequest},
		{"", codeBadRequest},
		{"no.such", codeUnsupportedMethod},
		{"board.offer", codeUnsupportedMethod},
		{"board.stop", codeUnsupportedMethod},
		{"board.other", codeUnsupportedMethod},
	}
	for i, tc := range refused {
		id := fmt.Sprintf("bad-%d", i)
		h.exec.call(id, tc.method, `{"run_id":"x"}`)
		a := h.exec.answer(id)
		if body := a.rest(t); !strings.Contains(body, `"code":"`+tc.code+`"`) {
			t.Errorf("%q answered %s %s, want %s", tc.method, a.status, body, tc.code)
		}
	}
	// No usable id: nobody to answer, and the poll goes on.
	for _, raw := range []string{`{"call_id":"../x","method":"cancel"}`, `{"method":"cancel"}`, `not json`, `[]`} {
		h.exec.queue <- raw
	}
	h.exec.call("after", "run.status", `{"id":"n"}`)
	h.exec.answer("after").rest(t)
}

func TestAnAnswerStreamsAndRedactsAndIsDurable(t *testing.T) {
	h := startLocal(t)
	h.exec.call("c-v", "verify", `{"id":"v-1","workspace":"ws"}`)
	a := h.exec.answer("c-v")
	// Both frames arrive while the run is still going.
	got := a.until(t, `"seq":2`)
	if !strings.Contains(got, `"seq":1`) || strings.Contains(got, fakeProviderKey) || !strings.Contains(got, "redacted") {
		t.Fatalf("frames = %s, want seq'd and scrubbed", got)
	}
	if a.ctype != "application/x-ndjson" || a.status != "200" {
		t.Fatalf("answer = %s %s", a.status, a.ctype)
	}

	// Attach over the same channel, from the cursor. Nothing is buffered yet
	// after 2, so the head must arrive on its own.
	h.exec.call("c-a", "run.attach", `{"id":"v-1","after_seq":2}`)
	attach := h.exec.answer("c-a")
	attach.waitHead(t)
	h.exec.call("c-s", "run.status", `{"id":"v-1"}`)
	if body := h.exec.answer("c-s").rest(t); !strings.Contains(body, `"state":"running","last_seq":2`) {
		t.Fatalf("run.status = %s", body)
	}

	close(h.exec.release)
	for _, x := range []*localAnswer{a, attach} {
		if rest := x.rest(t); !strings.Contains(rest, `"event":"done"`) || !strings.Contains(rest, `"seq":3`) || strings.Contains(rest, `"seq":2`) {
			t.Fatalf("rest = %s, want the done as seq 3 and nothing again", rest)
		}
		if x.broken {
			t.Fatal("the answer was not ended properly")
		}
	}
}

func TestCancelGetsThroughASaturatedChannel(t *testing.T) {
	h := startLocal(t)
	for i := 0; i < maxLocalCalls; i++ {
		h.exec.call(fmt.Sprintf("busy-%d", i), "agent.run", fmt.Sprintf(`{"id":"r-%d","run_id":"r-%d","prompt":"x"}`, i, i))
	}
	deadline := time.Now().Add(20 * time.Second)
	for len(h.ch.slots) < maxLocalCalls {
		if time.Now().After(deadline) {
			t.Fatalf("%d calls in flight, want %d", len(h.ch.slots), maxLocalCalls)
		}
		time.Sleep(10 * time.Millisecond)
	}

	h.exec.call("over", "run.status", `{"id":"x"}`)
	if a := h.exec.answer("over"); !strings.Contains(a.rest(t), codeNotReady) || a.status != "409" {
		t.Fatalf("a call over the limit answered %s, want 409 not_ready", a.status)
	}
	// Every slot is full and some of these are still queued for a session:
	// each of them can be cancelled.
	for i := 0; i < maxLocalCalls; i++ {
		id := fmt.Sprintf("cancel-%d", i)
		h.exec.call(id, "cancel", fmt.Sprintf(`{"id":"r-%d"}`, i))
		if body := h.exec.answer(id).rest(t); !strings.Contains(body, `"cancelled":true`) {
			t.Fatalf("cancel %d = %s", i, body)
		}
		if body := h.exec.answer(fmt.Sprintf("busy-%d", i)).rest(t); !strings.Contains(body, codeCancelled) {
			t.Fatalf("call %d = %s, want cancelled", i, body)
		}
	}
	deadline = time.Now().Add(10 * time.Second)
	for len(h.ch.slots) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d slots never came back", len(h.ch.slots))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestARefusedReplyStopsTheReaderNotTheRun(t *testing.T) {
	h := startLocal(t)
	h.exec.mu.Lock()
	h.exec.refuse = true
	h.exec.mu.Unlock()
	h.exec.call("c-v", "verify", `{"id":"v-1","workspace":"ws"}`)
	deadline := time.Now().Add(10 * time.Second)
	for h.st.runs.status("v-1").LastSeq < 2 || len(h.ch.slots) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the run is %+v with %d slots held", h.st.runs.status("v-1"), len(h.ch.slots))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := h.st.runs.status("v-1").State; got != "running" {
		t.Fatalf("state = %s, want the run still going", got)
	}
	h.exec.mu.Lock()
	h.exec.refuse = false
	h.exec.mu.Unlock()
	h.exec.call("c-a", "run.attach", `{"id":"v-1","after_seq":0}`)
	close(h.exec.release)
	if body := h.exec.answer("c-a").rest(t); !strings.Contains(body, `"seq":1`) || !strings.Contains(body, `"event":"done"`) {
		t.Fatalf("attach = %s, want the whole run", body)
	}
}

func TestARepeatedCallIsServedOnce(t *testing.T) {
	h := startLocal(t)
	h.exec.call("same", "llm.complete", `{}`)
	h.exec.call("same", "llm.complete", `{}`)
	h.exec.call("probe", "run.status", `{"id":"n"}`)
	h.exec.answer("probe").rest(t)
	deadline := time.Now().Add(10 * time.Second)
	for len(h.ch.slots) != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("%d calls in flight, want the repeat dropped", len(h.ch.slots))
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(h.exec.release)
	if body := h.exec.answer("same").rest(t); strings.Contains(body, fakeProviderKey) {
		t.Fatalf("body = %s, want it scrubbed", body)
	}
}

func TestA404StopsThePollUntilTheExecutorRestarts(t *testing.T) {
	cfg, st := localConfig(t)
	old := newLocalExec(t)
	old.status = http.StatusNotFound
	st.executor.publish(old.proc)
	ch := startLocalChannel(context.Background(), cfg, st, fastLocalTimings)
	t.Cleanup(ch.close)

	time.Sleep(500 * time.Millisecond)
	if n := old.pollCount(); n != 1 {
		t.Fatalf("%d polls after a 404, want 1", n)
	}
	st.executor.unpublish(old.proc)
	close(old.proc.exited)
	next := newLocalExec(t)
	st.executor.publish(next.proc)
	next.call("c-1", "run.status", `{"id":"n"}`)
	next.answer("c-1").rest(t)
	if n := old.pollCount(); n != 1 {
		t.Fatalf("the old executor was polled %d times", n)
	}
}

func TestAnExecutorThatExitsEndsItsCallsAndTheNextIsPolled(t *testing.T) {
	h := startLocal(t)
	h.exec.call("c-l", "llm.complete", `{}`)
	h.exec.call("c-v", "verify", `{"id":"v-1","workspace":"ws"}`)
	h.exec.answer("c-v").until(t, `"seq":2`)

	h.st.executor.unpublish(h.exec.proc)
	close(h.exec.proc.exited)
	next := newLocalExec(t)
	h.st.executor.publish(next.proc)

	next.call("c-s", "run.status", `{"id":"v-1"}`)
	if body := next.answer("c-s").rest(t); !strings.Contains(body, `"running"`) {
		t.Fatalf("run.status = %s, want the durable run kept", body)
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(h.ch.slots) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("a call of an executor that is gone is still held")
		}
		time.Sleep(10 * time.Millisecond)
	}
	polls := h.exec.pollCount()
	time.Sleep(300 * time.Millisecond)
	if n := h.exec.pollCount(); n > polls {
		t.Fatalf("the old executor is still polled (%d then %d)", polls, n)
	}
}

func TestThePollBacksOffOnErrors(t *testing.T) {
	cfg, st := localConfig(t)
	f := newLocalExec(t)
	f.status = http.StatusInternalServerError
	st.executor.publish(f.proc)
	ch := startLocalChannel(context.Background(), cfg, st, fastLocalTimings)
	t.Cleanup(ch.close)
	time.Sleep(600 * time.Millisecond)
	// 20, 40, 80, 80, … ms: about nine in 600 ms.
	if n := f.pollCount(); n < 3 || n > 12 {
		t.Fatalf("%d polls in 600ms, want a backed-off few", n)
	}
	f.mu.Lock()
	f.status = 0
	f.mu.Unlock()
	f.call("c-1", "run.status", `{"id":"n"}`)
	f.answer("c-1").rest(t)
}

func TestAnEmptyPollAnsweredAtOnceIsNotASpin(t *testing.T) {
	cfg, st := localConfig(t)
	f := newLocalExec(t)
	f.status = http.StatusNoContent
	st.executor.publish(f.proc)
	ch := startLocalChannel(context.Background(), cfg, st, fastLocalTimings)
	t.Cleanup(ch.close)
	time.Sleep(400 * time.Millisecond)
	if n := f.pollCount(); n > 25 {
		t.Fatalf("%d polls in 400ms", n)
	}
}

func TestCloseStopsThePollAndTheCalls(t *testing.T) {
	h := startLocal(t)
	h.exec.call("c-l", "llm.complete", `{}`)
	h.exec.call("c-v", "verify", `{"id":"v-1","workspace":"ws"}`)
	h.exec.answer("c-v").until(t, `"seq":2`)
	began := time.Now()
	h.ch.close()
	if state := h.st.runs.status("v-1").State; state != "running" {
		t.Errorf("state = %s: ending the run is the registry's, which shuts down beside this", state)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("close took %s", took)
	}
	if n := len(h.ch.slots); n != 0 {
		t.Fatalf("%d calls still served after close", n)
	}
	polls := h.exec.pollCount()
	time.Sleep(300 * time.Millisecond)
	if n := h.exec.pollCount(); n != polls {
		t.Fatal("the poll went on after close")
	}
	var none *localChannel
	none.close()
	if startLocalChannel(context.Background(), config{}, newState(), fastLocalTimings) != nil {
		t.Fatal("a machine with no executor started a local channel")
	}
}

// A reader that stops reading must not hold the runner's shutdown.
func TestCloseDoesNotWaitForAnExecutorThatStoppedReading(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 1)
		_, _ = r.Body.Read(buf)
		<-block
	}))
	defer srv.Close()
	defer close(block)
	ctx, cancel := context.WithCancel(context.Background())
	w := &localReply{ctx: ctx, cancel: func() {}, grace: 100 * time.Millisecond, client: replyClient(), url: srv.URL, id: "x", header: http.Header{}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, err := w.Write(make([]byte, 1<<20)); err != nil {
				break
			}
		}
		w.finish()
	}()
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a stuck reader held the answer open")
	}
}

func TestAPanicInALocalCallIsAnAnswer(t *testing.T) {
	h := startLocal(t)
	run := func(id string, fn http.HandlerFunc) *localAnswer {
		h.ch.run(context.Background(), h.exec.proc, localCall{CallID: id, Method: "x"}, fn)
		return h.exec.answer(id)
	}
	a := run("p-1", func(http.ResponseWriter, *http.Request) { panic("boom") })
	if body := a.rest(t); a.status != "500" || !strings.Contains(body, codeInternal) {
		t.Fatalf("answer = %s %s", a.status, body)
	}
	a = run("p-2", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "half")
		panic("boom")
	})
	if a.rest(t); !a.broken {
		t.Fatal("half an answer was ended as if it were whole")
	}
}

// The cloud's connection coming and going is nothing to a board run here.
func TestLocalCallsOutliveTheTunnelSession(t *testing.T) {
	h := startLocal(t)
	cloud := newRunnerServer(h.cfg, h.st)
	h.exec.call("c-v", "verify", `{"id":"v-1","workspace":"ws"}`)
	a := h.exec.answer("c-v")
	a.until(t, `"seq":2`)
	h.exec.call("c-l", "llm.complete", `{}`)
	cloud.drain()
	close(h.exec.release)
	if rest := a.rest(t); !strings.Contains(rest, `"ok":true`) {
		t.Fatalf("rest = %s", rest)
	}
	if body := h.exec.answer("c-l").rest(t); !strings.Contains(body, `"text"`) {
		t.Fatalf("llm.complete = %s", body)
	}
}
