package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// Durable runs (desktop/runner/CLAUDE.md, "Durable runs"). A runner that
// reports them keeps claude.run, opencode.run, cursor.run, agent.run and
// verify going when the stream that started them drops: the load balancer's
// hour on the tunnel's WebSocket, a control-plane restart, a lid closed for a
// minute. Every frame carries a seq, so this side attaches again from the
// last one it saw and the caller gets every frame exactly once.
const (
	MethodPreflight = "preflight.report"
	MethodRunAttach = "run.attach"
	MethodRunStatus = "run.status"

	capabilityRunAttach = "run.attach"
	capabilityRunStatus = "run.status"

	codeUnknownRun = "unknown_run"

	runStateRunning = "running"
	runStateDone    = "done"
)

const (
	// DefaultReattachWindow is how long a dropped stream is attached to again
	// before the run is left to a later dispatch: the board parks it, and the
	// sweeper's re-dispatch finds it through run.status.
	DefaultReattachWindow = 10 * time.Minute
	reattachFirstWait     = time.Second
	reattachMaxWait       = 30 * time.Second
	capabilitiesTTL       = 5 * time.Minute
	shortCallTimeout      = 30 * time.Second
	ledgerTimeout         = 5 * time.Second
	cancelRetries         = 3
)

// errUnreachable marks a call that never had an answer from the control
// plane, so whether the run started on the computer is not known.
var errUnreachable = errors.New("runner: the control plane could not be reached")

type streamCursor struct {
	lastSeq int64
	events  int
	gaps    int
}

// detachedRun is a run left going on the computer, and how far it was read.
type detachedRun struct {
	lastSeq int64
	err     error
}

func (d *detachedRun) Error() string { return d.err.Error() }
func (d *detachedRun) Unwrap() error { return d.err }

// streamCut is a stream that ended with no done frame.
type streamCut struct{ err error }

func (s *streamCut) Error() string { return "runner: the stream ended without a done frame" }

func (c *Client) lost(cur *streamCursor, cause error, detached bool) error {
	where := fmt.Sprintf("%d events in", cur.events)
	if cur.lastSeq > 0 {
		where += fmt.Sprintf(", last seq %d", cur.lastSeq)
	}
	switch {
	case detached && cause != nil:
		return &detachedRun{lastSeq: cur.lastSeq, err: fmt.Errorf("%w: %w (%s): %v", ErrIncomplete, domain.ErrRunDetached, where, cause)}
	case detached:
		return &detachedRun{lastSeq: cur.lastSeq, err: fmt.Errorf("%w: %w (%s)", ErrIncomplete, domain.ErrRunDetached, where)}
	case cause != nil:
		return fmt.Errorf("%w (%s): %v", ErrIncomplete, where, cause)
	default:
		return fmt.Errorf("%w (%s)", ErrIncomplete, where)
	}
}

// reattach follows a run whose stream went away: wait, make sure the runner
// keeps runs, attach from the last seq, read on. Any frame read starts the
// window again; a window with none ends it, and the run is left detached.
func (c *Client) reattach(
	ctx context.Context,
	capAt time.Time,
	memberUID, id string,
	call port.RunnerCall,
	cur *streamCursor,
	watch *callWatch,
	cause error,
	wait time.Duration,
) (json.RawMessage, error) {
	giveUpAt := time.Now().Add(c.reattachWindow)
	detached := true
	for attempt := 1; ; attempt++ {
		left := time.Until(giveUpAt)
		if left <= 0 {
			log.Warn().Str("call", id).Str("method", call.Method).Str("member", memberUID).
				Int64("last_seq", cur.lastSeq).Dur("window", c.reattachWindow).Err(cause).
				Msg("the member's computer stayed away; the run is left to its next dispatch")
			return nil, c.lost(cur, cause, detached)
		}
		if err := sleepCtx(ctx, min(wait, left)); err != nil {
			return nil, err
		}
		wait = min(max(wait*2, c.reattachFirst), c.reattachMax)

		caps, err := c.Capabilities(ctx, memberUID)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			cause = err
			continue
		}
		if !caps.DurableRuns {
			return nil, c.lost(cur, cause, false)
		}
		resp, err := c.openAttach(ctx, capAt, memberUID, id, cur.lastSeq)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if e, ok := ErrorOf(err); ok && (e.Code == codeUnknownRun || e.Code == CodeUnsupportedMethod) {
				log.Warn().Str("call", id).Str("method", call.Method).Str("member", memberUID).Str("code", e.Code).
					Msg("the member's computer no longer holds the run; it ended with its stream")
				detached = false
				return nil, c.lost(cur, err, detached)
			}
			cause = err
			continue
		}
		log.Info().Str("call", id).Str("method", call.Method).Str("member", memberUID).
			Int64("after_seq", cur.lastSeq).Int("attempt", attempt).Msg("attached to the run on the member's computer again")
		watch.use(resp.Body)
		before := cur.lastSeq
		raw, err := c.readFrames(ctx, resp.Body, id, call, cur)
		_ = resp.Body.Close()
		var cut *streamCut
		if !errors.As(err, &cut) {
			return raw, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		cause = cut.err
		if cur.lastSeq > before {
			giveUpAt = time.Now().Add(c.reattachWindow)
			wait = c.reattachFirst
			attempt = 0
		}
	}
}

// follow attaches to a run this server started earlier, for a dispatch that
// found it still on the computer.
func (c *Client) follow(ctx context.Context, memberUID string, ref port.RunnerRunRef, call port.RunnerCall) (json.RawMessage, error) {
	capAt := time.Now().Add(c.capFor(ctx))
	watch := c.watchCall(ctx, memberUID, call, ref.CallID, nil)
	defer watch.finish()
	cur := &streamCursor{}
	if call.ResumeAfterRead {
		cur.lastSeq = ref.LastSeq
	}
	raw, err := c.reattach(ctx, capAt, memberUID, ref.CallID, call, cur, watch, nil, 0)
	return raw, c.ifDetached(ctx, watch, cur, err)
}

type runRef struct {
	ID       string `json:"id"`
	AfterSeq int64  `json:"after_seq,omitempty"`
}

func (c *Client) openAttach(ctx context.Context, capAt time.Time, memberUID, id string, afterSeq int64) (*http.Response, error) {
	params, err := json.Marshal(runRef{ID: id, AfterSeq: afterSeq})
	if err != nil {
		return nil, err
	}
	httpCtx, abort := context.WithDeadline(context.WithoutCancel(ctx), capAt)
	req, err := c.requestFor(httpCtx, memberUID, MethodRunAttach, params)
	if err != nil {
		abort()
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		abort()
		return nil, c.transportError(ctx, MethodRunAttach, err)
	}
	if resp.StatusCode != http.StatusOK {
		defer abort()
		defer func() { _ = resp.Body.Close() }()
		return nil, c.statusError(resp, memberUID, MethodRunAttach)
	}
	if !isNDJSON(resp.Header.Get("Content-Type")) {
		_ = resp.Body.Close()
		abort()
		return nil, fmt.Errorf("runner: %s answered with %q, not a stream", MethodRunAttach, resp.Header.Get("Content-Type"))
	}
	resp.Body = &abortOnClose{ReadCloser: resp.Body, abort: abort}
	return resp, nil
}

type abortOnClose struct {
	io.ReadCloser
	abort context.CancelFunc
}

func (a *abortOnClose) Close() error {
	err := a.ReadCloser.Close()
	a.abort()
	return err
}

type runStatus struct {
	State   string `json:"state"`
	LastSeq int64  `json:"last_seq"`
}

func (c *Client) runStatus(ctx context.Context, memberUID, id string) (runStatus, error) {
	params, err := json.Marshal(runRef{ID: id})
	if err != nil {
		return runStatus{}, err
	}
	raw, err := c.fetchDocument(ctx, memberUID, MethodRunStatus, params)
	if err != nil {
		return runStatus{}, err
	}
	var st runStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return runStatus{}, fmt.Errorf("runner: reading %s: %w", MethodRunStatus, err)
	}
	return st, nil
}

// fetchDocument is a short call whose answer is one JSON document, read
// whatever its Content-Type says, and never attached to again.
func (c *Client) fetchDocument(ctx context.Context, memberUID, method string, params json.RawMessage) (json.RawMessage, error) {
	httpCtx, abort := context.WithTimeout(ctx, shortCallTimeout)
	defer abort()
	req, err := c.requestFor(httpCtx, memberUID, method, params)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.transportError(ctx, method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, c.statusError(resp, memberUID, method)
	}
	return readJSONResult(ctx, io.LimitReader(resp.Body, frameLineMax), method)
}

type capabilityEntry struct {
	caps port.RunnerCapabilities
	at   time.Time
}

var _ port.RunnerCapabilityReader = (*Client)(nil)

// Capabilities reads what the member's runner reports in its
// preflight.report, kept for a few minutes. An older runner reports neither
// field and gets the behaviour from before them.
func (c *Client) Capabilities(ctx context.Context, memberUID string) (port.RunnerCapabilities, error) {
	if c == nil {
		return port.RunnerCapabilities{}, ErrNotConfigured
	}
	memberUID = strings.TrimSpace(memberUID)
	if memberUID == "" {
		return port.RunnerCapabilities{}, ErrNoMember
	}
	c.capsMu.Lock()
	entry, ok := c.caps[memberUID]
	c.capsMu.Unlock()
	if ok && time.Since(entry.at) < c.capsTTL {
		return entry.caps, nil
	}
	raw, err := c.fetchDocument(ctx, memberUID, MethodPreflight, nil)
	if err != nil {
		return port.RunnerCapabilities{}, err
	}
	return c.noteCapabilities(memberUID, raw), nil
}

func (c *Client) noteCapabilities(memberUID string, report json.RawMessage) port.RunnerCapabilities {
	var fields struct {
		Capabilities []string `json:"capabilities"`
		LocalTools   []string `json:"local_tools"`
		BoardRuns    bool     `json:"board_runs"`
	}
	_ = json.Unmarshal(bytes.TrimSpace(report), &fields)
	caps := port.RunnerCapabilities{LocalTools: fields.LocalTools, BoardRuns: fields.BoardRuns}
	attach, status := false, false
	for _, name := range fields.Capabilities {
		switch strings.TrimSpace(name) {
		case capabilityRunAttach:
			attach = true
		case capabilityRunStatus:
			status = true
		}
	}
	caps.DurableRuns = attach && status
	c.capsMu.Lock()
	c.caps[memberUID] = capabilityEntry{caps: caps, at: time.Now()}
	c.capsMu.Unlock()
	return caps
}

// resume is a dispatch of work that already started a run on this member's
// computer and lost it: while the computer still runs it, or has just
// finished it, the dispatch attaches to it rather than running the work a
// second time beside it.
func (c *Client) resume(ctx context.Context, memberUID string, call port.RunnerCall) (json.RawMessage, error, bool) {
	if call.ResumeKey == "" || c.ledger == nil || call.ParamsOwnID {
		return nil, nil, false
	}
	lctx, done := ledgerContext(ctx)
	ref, ok, err := c.ledger.Lookup(lctx, call.ResumeKey)
	done()
	if err != nil {
		log.Warn().Err(err).Str("method", call.Method).Msg("could not read the run ledger; starting the run afresh")
		return nil, nil, false
	}
	if !ok {
		return nil, nil, false
	}
	if ref.MemberUID != memberUID || ref.Method != call.Method {
		c.forget(ctx, call.ResumeKey, ref.CallID)
		return nil, nil, false
	}
	caps, err := c.Capabilities(ctx, memberUID)
	if err != nil {
		if _, blocked := domain.RunnerBlockOf(err); blocked {
			return nil, err, true
		}
		log.Warn().Err(err).Str("call", ref.CallID).Str("member", memberUID).
			Msg("could not read the runner's capabilities; starting the run afresh")
		return nil, nil, false
	}
	if !caps.DurableRuns {
		c.forget(ctx, call.ResumeKey, ref.CallID)
		return nil, nil, false
	}
	st, err := c.runStatus(ctx, memberUID, ref.CallID)
	if err != nil {
		if _, blocked := domain.RunnerBlockOf(err); blocked {
			return nil, err, true
		}
		log.Warn().Err(err).Str("call", ref.CallID).Str("member", memberUID).
			Msg("could not ask the member's computer about the earlier run; starting the run afresh")
		return nil, nil, false
	}
	if st.State != runStateRunning && st.State != runStateDone {
		c.forget(ctx, call.ResumeKey, ref.CallID)
		return nil, nil, false
	}
	log.Info().Str("call", ref.CallID).Str("method", call.Method).Str("member", memberUID).
		Str("state", st.State).Int64("last_seq", st.LastSeq).
		Msg("the run this work started is still on the member's computer; attaching to it instead of starting it again")
	raw, err := c.follow(ctx, memberUID, ref, call)
	c.settle(ctx, call, memberUID, ref.CallID, err)
	return raw, err, true
}

func (c *Client) remember(ctx context.Context, call port.RunnerCall, memberUID, id string, lastSeq int64) {
	if call.ResumeKey == "" || c.ledger == nil || call.ParamsOwnID {
		return
	}
	lctx, done := ledgerContext(ctx)
	defer done()
	ref := port.RunnerRunRef{CallID: id, MemberUID: memberUID, Method: call.Method, StartedAt: time.Now(), LastSeq: lastSeq}
	if err := c.ledger.Remember(lctx, call.ResumeKey, ref); err != nil {
		log.Warn().Err(err).Str("call", id).Msg("could not record the run in the run ledger; a later dispatch cannot attach to it")
	}
}

// settle forgets the run unless it may still be going on the computer with
// nothing attached: left detached (with how far it was read), refused before
// it could be told apart from a missing computer, or sent while the control
// plane could not answer.
func (c *Client) settle(ctx context.Context, call port.RunnerCall, memberUID, id string, err error) {
	if call.ResumeKey == "" || c.ledger == nil {
		return
	}
	if err != nil {
		var detached *detachedRun
		if errors.As(err, &detached) {
			c.remember(ctx, call, memberUID, id, detached.lastSeq)
			return
		}
		if errors.Is(err, errUnreachable) {
			return
		}
		if _, blocked := domain.RunnerBlockOf(err); blocked {
			return
		}
	}
	c.forget(ctx, call.ResumeKey, id)
}

func (c *Client) forget(ctx context.Context, key, id string) {
	lctx, done := ledgerContext(ctx)
	defer done()
	if err := c.ledger.Forget(lctx, key, id); err != nil {
		log.Warn().Err(err).Str("call", id).Msg("could not drop the run from the run ledger")
	}
}

func ledgerContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), ledgerTimeout)
}

// SetRunLedger sets where the runs this client started are remembered; without
// one no run is attached to again. Nil-safe on a nil Client.
func (c *Client) SetRunLedger(ledger port.RunnerRunLedger) {
	if c == nil || ledger == nil {
		return
	}
	c.ledger = ledger
}

// callWatch sends the cancel when the caller's context ends, naming the run,
// across every stream the call reads: a run that outlived its stream is still
// stopped by the person who stopped it.
type callWatch struct {
	finished chan struct{}
	decided  chan struct{}
	left     atomic.Bool
	once     sync.Once
	mu       sync.Mutex
	body     io.Closer
}

func (w *callWatch) use(body io.Closer) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.body = body
}

func (w *callWatch) closeBody() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.body != nil {
		_ = w.body.Close()
	}
}

func (w *callWatch) finish() { w.once.Do(func() { close(w.finished) }) }

func (c *Client) watchCall(ctx context.Context, memberUID string, call port.RunnerCall, id string, body io.Closer) *callWatch {
	w := &callWatch{finished: make(chan struct{}), decided: make(chan struct{}), body: body}
	go c.watchForCancel(ctx, w, memberUID, call, id)
	return w
}

func (c *Client) watchForCancel(ctx context.Context, w *callWatch, memberUID string, call port.RunnerCall, id string) {
	method := call.Method
	select {
	case <-w.finished:
		return
	case <-ctx.Done():
	}

	if c.leaveRunning(ctx, memberUID, call, id) {
		w.left.Store(true)
		close(w.decided)
		w.closeBody()
		return
	}
	close(w.decided)

	if err := c.cancel(ctx, memberUID, id); err != nil {
		log.Debug().Str("call", id).Str("method", method).Err(err).
			Msg("could not deliver the cancel; closing the stream and trying again")
		w.closeBody()
		c.retryCancel(ctx, memberUID, method, id)
		return
	}
	log.Info().Str("call", id).Str("method", method).Msg("cancel sent to the runner")

	select {
	case <-w.finished:
	case <-time.After(c.cancelGrace):
		log.Warn().Str("call", id).Str("method", method).Dur("grace", c.cancelGrace).
			Msg("no terminal frame after the cancel; closing the stream")
		w.closeBody()
	}
}

// retryCancel matters for a runner with durable runs, which a closed stream
// no longer stops; an older runner already stopped the run when it did.
func (c *Client) retryCancel(ctx context.Context, memberUID, method, id string) {
	wait := c.reattachFirst
	for range cancelRetries {
		time.Sleep(wait)
		wait = min(wait*2, c.reattachMax)
		if err := c.cancel(ctx, memberUID, id); err == nil {
			log.Info().Str("call", id).Str("method", method).Msg("cancel sent to the runner")
			return
		}
	}
	log.Warn().Str("call", id).Str("method", method).
		Msg("the cancel never reached the member's computer; the run ends at its own timeout there")
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// leaveRunning decides, once the caller's context has ended, whether the run
// stays going on the member's computer instead of being cancelled: only when
// the process is shutting down (a deploy), the runner keeps durable runs and
// the run is in the ledger for the next process to find.
func (c *Client) leaveRunning(ctx context.Context, memberUID string, call port.RunnerCall, id string) bool {
	if !domain.ProcessShuttingDown(ctx) || call.ResumeKey == "" || call.ParamsOwnID || c.ledger == nil {
		return false
	}
	qctx, done := ledgerContext(ctx)
	defer done()
	caps, err := c.Capabilities(qctx, memberUID)
	if err != nil || !caps.DurableRuns {
		return false
	}
	log.Info().Str("call", id).Str("method", call.Method).Str("member", memberUID).
		Msg("shutting down: the run is left going on the member's computer for the next dispatch to attach to")
	return true
}

// ifDetached turns the end of a call's context into a detached run when the
// watcher left it going.
func (c *Client) ifDetached(ctx context.Context, w *callWatch, cur *streamCursor, err error) error {
	if err == nil || ctx.Err() == nil || !errors.Is(err, ctx.Err()) {
		return err
	}
	select {
	case <-w.decided:
	case <-time.After(shortCallTimeout):
	}
	if !w.left.Load() {
		return err
	}
	return c.lost(cur, ctx.Err(), true)
}
