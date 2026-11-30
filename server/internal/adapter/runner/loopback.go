package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// ErrNoSuchCall is a reply to a call nobody waits for any more.
var ErrNoSuchCall = errors.New("runner: no such call")

// LocalCall is one call handed to the runner on this computer.
type LocalCall struct {
	CallID string          `json:"call_id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Loopback carries calls to the runner on this very computer, which asks for
// them (local.next) and streams each answer back (local.reply): the runner
// listens on nothing, so it is the one that dials.
type Loopback struct {
	queue  chan *localExchange
	closed chan struct{}
	once   sync.Once

	mu      sync.Mutex
	waiting map[string]*localExchange
}

type localExchange struct {
	call LocalCall
	ctx  context.Context
	resp chan *http.Response
}

var _ http.RoundTripper = (*Loopback)(nil)

func NewLoopback() *Loopback {
	return &Loopback{queue: make(chan *localExchange), closed: make(chan struct{}), waiting: map[string]*localExchange{}}
}

// NewLocal is a Client whose member is this computer.
func NewLocal(tr http.RoundTripper) *Client {
	c := &Client{
		baseURL:     "http://runner.local",
		http:        &http.Client{Transport: tr},
		cancelGrace: DefaultCancelGrace, cancelTimeout: DefaultCancelTimeout, cancelSettle: cancelSettle, hardCap: DefaultHardCap,
		reattachWindow: DefaultReattachWindow, reattachFirst: reattachFirstWait, reattachMax: reattachMaxWait,
		capsTTL: capabilitiesTTL, caps: map[string]capabilityEntry{},
	}
	return c
}

// CancelCall stops a call and answers nil once its processes have ended. A
// runner from before it said so answers when it was asked; that one is given
// the time it takes itself at most.
func (c *Client) CancelCall(ctx context.Context, memberUID, callID string) error {
	res, err := c.cancelled(ctx, memberUID, callID, c.cancelTimeout)
	if err != nil || !res.Cancelled && !res.Stopping {
		return err
	}
	if res.Stopping {
		return ErrStillStopping
	}
	if res.Ended {
		return nil
	}
	timer := time.NewTimer(c.cancelSettle)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ErrStillStopping: the call was told to stop and has not ended yet.
var ErrStillStopping = errors.New("runner: the call is still stopping")

const (
	// cancelSettle is how long a session gets between SIGTERM and SIGKILL, and
	// one second.
	cancelSettle = 6 * time.Second
)

// Close ends every wait for a call to hand out; calls fail from then on.
func (l *Loopback) Close() { l.once.Do(func() { close(l.closed) }) }

func (l *Loopback) RoundTrip(req *http.Request) (*http.Response, error) {
	defer func() {
		if req.Body != nil {
			_ = req.Body.Close()
		}
	}()
	call := LocalCall{CallID: uuid.NewString(), Method: strings.TrimPrefix(req.URL.Path, ForwardPrefix)}
	if req.Body != nil {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			call.Params = raw
		}
	}
	ex := &localExchange{call: call, ctx: req.Context(), resp: make(chan *http.Response, 1)}
	l.mu.Lock()
	l.waiting[call.CallID] = ex
	l.mu.Unlock()
	defer l.forget(call.CallID)
	// A call can be lost between here and the runner, which says nothing until
	// it answers. It is handed out again under the same id, which a runner that
	// is already serving it ignores.
	again := time.NewTimer(0)
	defer again.Stop()
	queue := chan<- *localExchange(nil)
	for {
		select {
		case <-again.C:
			queue = l.queue
		case queue <- ex:
			queue = nil
			again.Reset(redeliverAfter)
		case resp := <-ex.resp:
			resp.Request = req
			return resp, nil
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-l.closed:
			return nil, ErrIncomplete
		}
	}
}

const redeliverAfter = 30 * time.Second

func (l *Loopback) forget(id string) {
	l.mu.Lock()
	delete(l.waiting, id)
	l.mu.Unlock()
}

// Next is the next call for the runner; ok is false when none came within
// maxWait.
func (l *Loopback) Next(ctx context.Context, maxWait time.Duration) (LocalCall, bool) {
	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	for {
		select {
		case ex := <-l.queue:
			if ex.ctx.Err() != nil {
				continue
			}
			return ex.call, true
		case <-ctx.Done():
		case <-timer.C:
		case <-l.closed:
		}
		return LocalCall{}, false
	}
}

// Reply is the runner's answer to one call. It returns when the answer has
// been read to its end.
func (l *Loopback) Reply(id string, status int, contentType string, body io.Reader) error {
	l.mu.Lock()
	ex, ok := l.waiting[id]
	delete(l.waiting, id)
	l.mu.Unlock()
	if !ok {
		return ErrNoSuchCall
	}
	pr, pw := io.Pipe()
	stop := context.AfterFunc(ex.ctx, func() { _ = pr.CloseWithError(ex.ctx.Err()) })
	defer stop()
	ex.resp <- &http.Response{
		StatusCode: status, Status: http.StatusText(status), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": {contentType}}, Body: pr, ContentLength: -1,
	}
	_, err := io.Copy(pw, body)
	_ = pw.CloseWithError(err)
	if err != nil && ex.ctx.Err() == nil && !errors.Is(err, io.ErrClosedPipe) {
		return err
	}
	return nil
}

var _ port.RunnerTransport = (*Client)(nil)
