package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// The local channel: the executor runs board work on this computer and calls
// this runner's own methods without going through the cloud. This program
// binds nothing, so it asks: a poll to /exec/local.next for the next call, and
// one streamed post to /exec/local.reply/{call_id} for each answer. The call
// itself is served in-process by the same handler a tunnel call reaches.
//
// It belongs to the process, not to a tunnel session: a reconnect, or a cloud
// nobody has spoken to all day, stops nothing here.

const (
	localNextPath  = "/exec/local.next"
	localReplyPath = "/exec/local.reply/"
	localPollWait  = 25 * time.Second

	// localCallLimit bounds one answer to the poll: a body this runner would
	// take, plus the envelope; a body just over the limit still
	// arrives, so readBody can refuse it by name.
	localCallLimit = requestReadLimit + 1<<20

	// maxLocalCalls bounds calls in flight, far above the session slots runs
	// queue on. A call over it is refused rather than left unread, so the poll
	// never stops and a cancel always gets through.
	maxLocalCalls = 128

	// localRunnerStatus carries the method's own status: the post's status
	// line belongs to the executor.
	localRunnerStatus = "X-Runner-Status"
)

// localMethod keeps a method one plain path segment.
var localMethod = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}(\.[a-z][a-z0-9_]{0,63})?$`)

type localTimings struct {
	pollWait   time.Duration
	pollSlack  time.Duration
	minBackoff time.Duration
	maxBackoff time.Duration
	// minGap keeps an executor that answers an empty poll at once from
	// turning the poll into a spin.
	minGap time.Duration
	// replyGrace is how long an answer may still be written once the
	// executor or this runner is going away.
	replyGrace time.Duration
}

var defaultLocalTimings = localTimings{
	pollWait:   localPollWait,
	pollSlack:  10 * time.Second,
	minBackoff: 500 * time.Millisecond,
	maxBackoff: 15 * time.Second,
	minGap:     100 * time.Millisecond,
	replyGrace: endedSessionGrace,
}

type localChannel struct {
	ex      *executorSupervisor
	server  *runnerServer
	handler http.Handler
	client  *http.Client
	t       localTimings
	slots   chan struct{}

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	calls  sync.WaitGroup

	mu       sync.Mutex
	inFlight map[string]bool
}

// startLocalChannel returns nil when this machine has no executor.
func startLocalChannel(ctx context.Context, cfg config, st *state, t localTimings) *localChannel {
	ex := st.executorSupervisor()
	if ex == nil {
		return nil
	}
	server := newRunnerServer(cfg, st)
	l := &localChannel{
		ex:       ex,
		server:   server,
		handler:  server.handler(),
		client:   replyClient(),
		t:        t,
		slots:    make(chan struct{}, maxLocalCalls),
		done:     make(chan struct{}),
		inFlight: map[string]bool{},
	}
	l.ctx, l.cancel = context.WithCancel(ctx)
	go l.loop()
	return l
}

// replyClient sends answers. Expect: 100-continue is what puts the head on the
// wire before the body's first byte, and a reused connection the executor has
// just closed would lose an answer that cannot be sent twice.
func replyClient() *http.Client {
	c := loopbackClient()
	c.Transport = &http.Transport{Proxy: nil, DisableKeepAlives: true, ExpectContinueTimeout: time.Second}
	return c
}

// close stops the poll, cancels every call and waits for them, so a child a
// call spawned is reaped before this process goes. Bounded like the drain.
func (l *localChannel) close() {
	if l == nil {
		return
	}
	l.cancel()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-l.done
		l.server.drain()
		l.calls.Wait()
	}()
	select {
	case <-stopped:
	case <-time.After(drainBudget):
		log.Warn().Dur("budget", drainBudget).Msg("local calls were still stopping when the runner closed")
	}
}

func (l *localChannel) loop() {
	defer close(l.done)
	var inst *executorProcess
	for {
		if inst = l.ex.await(l.ctx, inst); inst == nil {
			return
		}
		l.serve(inst)
	}
}

// await is the next executor that is up and is not prev; nil once ctx ends.
func (e *executorSupervisor) await(ctx context.Context, prev *executorProcess) *executorProcess {
	for {
		e.mu.Lock()
		cur, changed := e.cur, e.changed
		e.mu.Unlock()
		if ctx.Err() != nil {
			return nil
		}
		if cur != nil && cur != prev {
			return cur
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil
		}
	}
}

// serve polls one executor process until it exits. Its calls end with it:
// whoever asked is gone. Runs already started are durable and are not.
func (l *localChannel) serve(inst *executorProcess) {
	ctx, cancel := context.WithCancel(l.ctx)
	defer cancel()
	go func() {
		select {
		case <-inst.exited:
			cancel()
		case <-ctx.Done():
		}
	}()

	backoff := l.t.minBackoff
	for ctx.Err() == nil {
		asked := time.Now()
		call, err := l.next(ctx, inst)
		wait := time.Duration(0)
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, errNoLocalChannel):
			log.Debug().Msg("this executor has no local channel")
			select {
			case <-inst.exited:
			case <-ctx.Done():
			}
			return
		case err != nil:
			log.Debug().Err(err).Dur("retry_in", backoff).Msg("asking the executor for a local call failed")
			wait = backoff
			backoff = min(backoff*2, l.t.maxBackoff)
		default:
			backoff = l.t.minBackoff
			if call == nil {
				wait = l.t.minGap - time.Since(asked)
			} else {
				l.dispatch(ctx, inst, *call)
			}
		}
		if wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
			}
		}
	}
}

var errNoLocalChannel = errors.New("this executor does not serve " + localNextPath)

type localCall struct {
	CallID string          `json:"call_id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// next asks for one call; nil is an executor that has none.
func (l *localChannel) next(ctx context.Context, inst *executorProcess) (*localCall, error) {
	ctx, cancel := context.WithTimeout(ctx, l.t.pollWait+l.t.pollSlack)
	defer cancel()
	body := []byte(`{"max_wait_ms":` + strconv.FormatInt(l.t.pollWait.Milliseconds(), 10) + `}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, inst.base+localNextPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+inst.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := l.ex.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNoContent:
		return nil, nil
	case http.StatusNotFound:
		return nil, errNoLocalChannel
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		return nil, fmt.Errorf("%s: HTTP %d", localNextPath, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, localCallLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > localCallLimit {
		return nil, fmt.Errorf("a local call exceeds %d bytes", localCallLimit)
	}
	var call localCall
	if err := json.Unmarshal(raw, &call); err != nil {
		return nil, fmt.Errorf("a local call is not the expected document: %w", err)
	}
	// With no id there is nobody to answer.
	if !agentRunID.MatchString(call.CallID) {
		return nil, errors.New("a local call has no usable call_id")
	}
	return &call, nil
}

// dispatch never blocks: the poll behind it is how a cancel arrives.
func (l *localChannel) dispatch(ctx context.Context, inst *executorProcess, call localCall) {
	l.mu.Lock()
	dup := l.inFlight[call.CallID]
	if !dup {
		l.inFlight[call.CallID] = true
	}
	l.mu.Unlock()
	if dup {
		log.Warn().Str("call", call.CallID).Msg("ignoring a local call whose id is already being served")
		return
	}

	handler := l.handler
	release := func() {}
	switch {
	case !localMethod.MatchString(call.Method):
		handler = refuseLocal(failure(codeBadRequest, "method is not a method name"))
	case strings.HasPrefix(call.Method, "board."), strings.HasPrefix(call.Method, "reflect."):
		handler = refuseLocal(failure(codeUnsupportedMethod, "%s is the cloud's to call, not the executor's", call.Method))
	case call.Method == "cancel":
	default:
		if call.Method == mobileDriveMethod {
			handler = http.HandlerFunc(l.server.driveMobile)
		}
		select {
		case l.slots <- struct{}{}:
			release = func() { <-l.slots }
		default:
			handler = refuseLocal(failure(codeNotReady, "this runner is already serving %d local calls", maxLocalCalls))
		}
	}

	l.calls.Add(1)
	go func() {
		defer l.calls.Done()
		defer func() {
			release()
			l.mu.Lock()
			delete(l.inFlight, call.CallID)
			l.mu.Unlock()
		}()
		l.run(ctx, inst, call, handler)
	}()
}

func refuseLocal(e *rpcError) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeError(w, e) })
}

func (l *localChannel) run(ctx context.Context, inst *executorProcess, call localCall, handler http.Handler) {
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	method := http.MethodPost
	params := []byte(call.Params)
	if len(params) == 0 || string(params) == "null" {
		method, params = http.MethodGet, nil
	}
	path := "/" + call.Method
	if !localMethod.MatchString(call.Method) {
		path = "/"
	}
	req, err := http.NewRequestWithContext(callCtx, method, "http://runner"+path, bytes.NewReader(params))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")

	w := &localReply{
		ctx: ctx, cancel: cancel, grace: l.t.replyGrace, client: l.client,
		url: inst.base + localReplyPath + call.CallID, token: inst.token, id: call.CallID,
		header: http.Header{},
	}
	defer func() {
		if p := recover(); p != nil {
			log.Error().Str("call", call.CallID).Str("method", call.Method).Interface("panic", p).
				Str("stack", string(debug.Stack())).Msg("a local call panicked")
			if !w.started() {
				writeError(w, failure(codeInternal, "the call failed inside this runner"))
			} else {
				w.abort()
			}
		}
		w.finish()
	}()
	handler.ServeHTTP(w, req)
}

// localReply is the http.ResponseWriter a local call is served into: one
// chunked post, opened when the handler commits its status. Every write is
// one read of the pipe, which net/http sends as a chunk and flushes.
type localReply struct {
	ctx    context.Context // the executor's and this runner's life, not the call's
	cancel context.CancelFunc
	grace  time.Duration
	client *http.Client
	url    string
	token  string
	id     string

	header http.Header

	mu   sync.Mutex
	body *io.PipeWriter
	done chan struct{}
}

func (w *localReply) Header() http.Header { return w.header }

func (w *localReply) started() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.body != nil
}

func (w *localReply) WriteHeader(status int) { w.open(status) }

func (w *localReply) open(status int) *io.PipeWriter {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.body != nil {
		return w.body
	}
	pr, pw := io.Pipe()
	w.body, w.done = pw, make(chan struct{})

	// The answer outlives a cancelled call (its done still has to go out),
	// and by a moment the process that asked.
	postCtx, stop := context.WithCancel(context.WithoutCancel(w.ctx))
	stopGrace := context.AfterFunc(w.ctx, func() {
		select {
		case <-time.After(w.grace):
			stop()
		case <-postCtx.Done():
		}
	})
	contentType := w.header.Get("Content-Type")
	go func() {
		defer close(w.done)
		defer stop()
		defer stopGrace()
		err := w.post(postCtx, pr, status, contentType)
		// Whether refused, failed or finished, nobody reads any more: a
		// writer must fail rather than block, and the call must stop.
		_ = pr.CloseWithError(errCallGone)
		w.cancel()
		if err != nil && w.ctx.Err() == nil {
			log.Debug().Err(err).Str("call", w.id).Msg("the executor did not take a local call's answer")
		}
	}()
	return pw
}

func (w *localReply) post(ctx context.Context, body io.Reader, status int, contentType string) error {
	// Wrapped, so net/http cannot know its length: an answer is always chunked.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, io.NopCloser(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+w.token)
	req.Header.Set(localRunnerStatus, strconv.Itoa(status))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Expect", "100-continue")
	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("local.reply: HTTP %d", resp.StatusCode)
	}
	return nil
}

func (w *localReply) Write(p []byte) (int, error) {
	if len(p) == 0 {
		w.open(http.StatusOK)
		return 0, nil
	}
	return w.open(http.StatusOK).Write(p)
}

func (w *localReply) Flush() { w.open(http.StatusOK) }

// abort breaks the post off, so a half-written answer is not read as whole.
func (w *localReply) abort() {
	_ = w.open(http.StatusInternalServerError).CloseWithError(errors.New("the call failed part way"))
}

func (w *localReply) finish() {
	_ = w.open(http.StatusOK).Close()
	<-w.done
}
