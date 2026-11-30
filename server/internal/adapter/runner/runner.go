// Package runner is how this process calls the runner beside it on this
// computer (desktop/runner): the checkouts, the agent CLIs and the checks of a
// board run the cloud offered.
//
// # The runner speaks ordinary HTTP
//
// The method IS the path: `claude.run`, `opencode.run`, `cursor.run`,
// `workspace.prepare`, `toolchain.detect` and `preflight.report` are routes
// rather than values of an envelope field, and an unknown one comes back as
// 404/`unsupported_method` from the runner itself. The runner listens on
// nothing, so the calls are carried by Loopback, which it asks for them.
//
// Two response shapes, told apart by Content-Type:
//
//   - application/x-ndjson — one event object per line, ending in exactly one
//     `done`. This is claude.run/opencode.run/cursor.run.
//   - anything else — the body is the result.
//
// A call with no params is a GET; a call with params is a POST.
//
// # Cancellation is a second call, not a dropped stream
//
// A stop must actually kill the child process group, and a runner with durable
// runs (durable.go) keeps the run of a dropped stream going on purpose. So the
// cancel is sent explicitly — POST .../cancel naming the call — and the body
// is closed afterwards as the backstop.
//
// # A dropped stream is attached to again
//
// A stream that ends with no done frame is not the end of the call: every
// frame carries a seq, and this side attaches again from the last one it read
// (durable.go).
//
// The hosted server reaches its members' runners through this same client with
// another transport; that half is not here.
package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// ForwardPrefix is the control-plane route that carries one call to a Mac.
// Everything after it is the runner's own method name.
const ForwardPrefix = "/internal/runner/forward/"

// MethodCancel stops a call that is already streaming.
const MethodCancel = "cancel"

// The runner's error codes are a CLOSED set — see desktop/runner/CLAUDE.md.
const (
	CodeBadRequest        = "bad_request"
	CodeUnsupportedMethod = "unsupported_method"
	CodeNotReady          = "not_ready"
	CodeCancelled         = "cancelled"
	CodeUpstream          = "upstream"
	CodeInternal          = "internal"
)

// codeRunnerNotAttached is the control plane's own code for "this needs a
// Mac and there is not one". It arrives as 409 with deliberately no
// Retry-After, so this package never retries it and turns it into a board
// park instead.
const codeRunnerNotAttached = "runner_not_attached"

// statusCancelled is nginx's 499, which the runner uses for a call the
// caller gave up on.
const statusCancelled = 499

var (
	// ErrNotConfigured is a build with no control plane in front of it — the
	// local/OSS edition. Callers treat it as "there is no computer to reach",
	// never as a failure.
	ErrNotConfigured = errors.New("runner: no control plane configured")
	// ErrNoMember is a call with nobody to address.
	ErrNoMember = errors.New("runner: no member to address")
	// ErrIncomplete is the stream ending without a `done` — a laptop lid
	// closing, home Wi-Fi dropping, the tunnel being reaped.
	ErrIncomplete = fmt.Errorf("runner: %w", domain.ErrRunnerConnectionLost)
)

// Error is one refusal from the far end. Code is from the closed set above,
// or the local executor's own (budget_exhausted, rate_limited, timeout, …)
// for a call the runner forwards to it.
type Error struct {
	Code    string
	Message string
	// Method is the call that failed.
	Method string
	// Status is the HTTP status it arrived as, kept for the log rather than
	// for branching.
	Status int
	// Detail is the error object exactly as the far end sent it, for a method
	// whose failures carry more than a code and a message — agent.run's
	// partial answer, run summary and retry_after_ms.
	Detail json.RawMessage
}

func (e *Error) Error() string {
	return fmt.Sprintf("runner: %s failed (%s): %s", e.Method, e.Code, e.Message)
}

var _ port.RunnerFailure = (*Error)(nil)

func (e *Error) FailureCode() string            { return e.Code }
func (e *Error) FailureMessage() string         { return e.Message }
func (e *Error) FailureDetail() json.RawMessage { return e.Detail }

// ErrorOf reports the runner-side failure behind err, anywhere in its wrap
// chain.
func ErrorOf(err error) (*Error, bool) {
	var e *Error
	if !errors.As(err, &e) || e == nil {
		return nil, false
	}
	return e, true
}

var _ port.RunnerTransport = (*Client)(nil)

// Client reaches Macs belonging to this pod's one tenant. A nil *Client is a
// valid "no control plane" value and every method is nil-safe, so call sites
// do not each repeat the check.
type Client struct {
	baseURL string
	http    *http.Client

	cancelGrace   time.Duration
	cancelTimeout time.Duration
	// cancelSettle is how long CancelCall gives a runner that does not say
	// when a call has ended.
	cancelSettle time.Duration
	hardCap      time.Duration

	reattachWindow time.Duration
	reattachFirst  time.Duration
	reattachMax    time.Duration
	capsTTL        time.Duration

	capsMu sync.Mutex
	caps   map[string]capabilityEntry
	ledger port.RunnerRunLedger

	githubToken func(context.Context) (string, error)
}

// SetGitHubTokenSource lets workspace.prepare hand the company's GitHub
// connection to the member's Mac for a github.com clone or fetch, so a
// repository the Mac's own git login cannot reach still lands there. The
// same source the pod's own git client reads (gitadapter SetTokenSource).
// Nil-safe on a nil Client.
func (c *Client) SetGitHubTokenSource(fn func(context.Context) (string, error)) {
	if c == nil {
		return
	}
	c.githubToken = fn
}

const (
	DefaultCancelGrace = 30 * time.Second
	// DefaultCancelTimeout is longer than a runner waits for a call to end: 5 s
	// between SIGTERM and SIGKILL and 20 s until it is reaped.
	DefaultCancelTimeout = 30 * time.Second
	DefaultHardCap       = 2 * time.Hour
)

// Configured reports whether there is a control plane to reach a Mac
// through.
func (c *Client) Configured() bool { return c != nil }

type frame struct {
	ID      string          `json:"id"`
	Event   string          `json:"event"`
	Stream  string          `json:"stream"`
	Data    string          `json:"data"`
	Payload json.RawMessage `json:"payload"`
	OK      bool            `json:"ok"`
	Result  json.RawMessage `json:"result"`
	Error   *errorBody      `json:"error"`
	Seq     int64           `json:"seq"`
	FromSeq int64           `json:"from_seq"`
	ToSeq   int64           `json:"to_seq"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	raw     json.RawMessage
}

func (e *errorBody) UnmarshalJSON(raw []byte) error {
	type plain errorBody
	var p plain
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	*e = errorBody(p)
	e.raw = append(json.RawMessage(nil), raw...)
	return nil
}

func (e *errorBody) detail() json.RawMessage {
	if e == nil {
		return nil
	}
	return e.raw
}

func (e *errorBody) text() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Message)
}

// refusal reads BOTH shapes a failure arrives in on this path, because two
// different programs write them and neither is wrong:
//
//	{"v":1,"error":{"code":"…","message":"…"}}   the runner
//	{"error":"…","code":"…"}                     the control plane
type refusal struct {
	Nested *errorBody `json:"error"`
	Code   string     `json:"code"`
}

func (r *refusal) UnmarshalJSON(raw []byte) error {
	var probe struct {
		Error json.RawMessage `json:"error"`
		Code  string          `json:"code"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return err
	}
	r.Code = probe.Code
	trimmed := bytes.TrimSpace(probe.Error)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '"' {
		var message string
		if err := json.Unmarshal(trimmed, &message); err != nil {
			return err
		}
		r.Nested = &errorBody{Message: message}
		return nil
	}
	var nested errorBody
	if err := json.Unmarshal(trimmed, &nested); err != nil {
		return err
	}
	r.Nested = &nested
	return nil
}

func (r refusal) code() string {
	if r.Nested != nil && strings.TrimSpace(r.Nested.Code) != "" {
		return strings.TrimSpace(r.Nested.Code)
	}
	return strings.TrimSpace(r.Code)
}

func (r refusal) text() string { return r.Nested.text() }

const frameLineMax = 8 << 20

const errorBodyMax = 8 << 10

// Do runs one call on memberUID's Mac and returns its result.
func (c *Client) Do(ctx context.Context, memberUID string, call port.RunnerCall) (json.RawMessage, error) {
	if c == nil {
		return nil, ErrNotConfigured
	}
	memberUID = strings.TrimSpace(memberUID)
	if memberUID == "" {
		return nil, ErrNoMember
	}
	call.Method = strings.TrimSpace(call.Method)
	if call.Method == "" {
		return nil, fmt.Errorf("runner: a call with no method names nothing to run")
	}

	if raw, err, resumed := c.resume(ctx, memberUID, call); resumed {
		return raw, err
	}

	id := nextID()
	spliceID := id
	if call.ParamsOwnID {
		spliceID = ""
	}
	params, err := marshalParams(call.Params, spliceID)
	if err != nil {
		return nil, err
	}

	c.remember(ctx, call, memberUID, id, 0)
	raw, err := c.start(ctx, memberUID, id, params, call)
	c.settle(ctx, call, memberUID, id, err)
	if err == nil && call.Method == MethodPreflight {
		c.noteCapabilities(memberUID, raw)
	}
	return raw, err
}

func (c *Client) start(ctx context.Context, memberUID, id string, params json.RawMessage, call port.RunnerCall) (json.RawMessage, error) {
	// The HTTP request deliberately OUTLIVES ctx — see the package doc on
	// cancellation.
	capAt := time.Now().Add(c.capFor(ctx))
	httpCtx, abort := context.WithDeadline(context.WithoutCancel(ctx), capAt)
	defer abort()

	req, err := c.requestFor(httpCtx, memberUID, call.Method, params)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.transportError(ctx, call.Method, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, c.statusError(resp, memberUID, call.Method)
	}
	if !isNDJSON(resp.Header.Get("Content-Type")) {
		return readJSONResult(ctx, resp.Body, call.Method)
	}
	return c.readStream(ctx, capAt, resp, memberUID, id, call)
}

func (c *Client) request(ctx context.Context, method string, params json.RawMessage) (*http.Request, error) {
	verb, body := http.MethodGet, io.Reader(nil)
	if len(params) > 0 {
		verb, body = http.MethodPost, bytes.NewReader(params)
	}
	req, err := http.NewRequestWithContext(ctx, verb, c.baseURL+ForwardPrefix+method, body)
	if err != nil {
		return nil, fmt.Errorf("runner: building the %s request: %w", method, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/x-ndjson, application/json")
	return req, nil
}

// requestFor is request plus the member header, split out only because
// request is reused by cancel (which needs a fresh id but the same member).
func (c *Client) requestFor(ctx context.Context, memberUID, method string, params json.RawMessage) (*http.Request, error) {
	req, err := c.request(ctx, method, params)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Runner-Member", memberUID)
	return req, nil
}

func (c *Client) readStream(
	ctx context.Context,
	capAt time.Time,
	resp *http.Response,
	memberUID, id string,
	call port.RunnerCall,
) (json.RawMessage, error) {
	watch := c.watchCall(ctx, memberUID, call, id, resp.Body)
	defer watch.finish()

	cur := &streamCursor{}
	raw, err := c.readFrames(ctx, resp.Body, id, call, cur)
	var cut *streamCut
	if !errors.As(err, &cut) {
		return raw, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, c.ifDetached(ctx, watch, cur, ctxErr)
	}
	if call.ParamsOwnID {
		return nil, c.lost(cur, cut.err, false)
	}
	log.Info().Str("call", id).Str("method", call.Method).Str("member", memberUID).
		Int64("last_seq", cur.lastSeq).Err(cut.err).Msg("the stream from the member's computer dropped; attaching to the run again")
	raw, err = c.reattach(ctx, capAt, memberUID, id, call, cur, watch, cut.err, c.reattachFirst)
	return raw, c.ifDetached(ctx, watch, cur, err)
}

// readFrames reads one stream of a call until its done frame. A frame whose
// seq this call has already read is dropped, so a replay after an attach
// hands the caller nothing twice. It ends with *streamCut when the stream
// does.
func (c *Client) readFrames(ctx context.Context, body io.Reader, id string, call port.RunnerCall, cur *streamCursor) (json.RawMessage, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64<<10), frameLineMax)
	for scanner.Scan() {
		raw := bytes.TrimSpace(scanner.Bytes())
		if len(raw) == 0 {
			continue
		}
		var f frame
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("runner: %s answered with a line that is not a frame (%s): %w",
				call.Method, domain.TruncateHead(string(raw), 200), err)
		}
		if f.ID != "" && f.ID != id {
			return nil, fmt.Errorf("runner: %s answered for call %q on call %q's stream", call.Method, f.ID, id)
		}
		if f.Seq > 0 {
			if f.Seq <= cur.lastSeq {
				continue
			}
			cur.lastSeq = f.Seq
		}
		switch f.Event {
		case "output":
			cur.events++
			if call.OnOutput != nil {
				call.OnOutput(f.Stream, f.Data)
			}
		case "event":
			cur.events++
			if call.OnEvent != nil && len(f.Payload) > 0 {
				call.OnEvent(f.Payload)
			}
		case "done":
			if !f.OK {
				return nil, c.doneError(ctx, f, call.Method)
			}
			return f.Result, nil
		case "gap":
			cur.gaps++
			if f.ToSeq > cur.lastSeq {
				cur.lastSeq = f.ToSeq
			}
			log.Warn().Str("call", id).Str("method", call.Method).Int64("from_seq", f.FromSeq).Int64("to_seq", f.ToSeq).
				Msg("the member's computer no longer holds some of the run's frames; reading on from the ones it has")
		default:
			log.Debug().Str("call", id).Str("event", f.Event).Msg("ignoring a non-terminal runner event")
		}
	}
	return nil, &streamCut{err: scanner.Err()}
}

func (c *Client) cancel(ctx context.Context, memberUID, id string) error {
	_, err := c.cancelled(context.WithoutCancel(ctx), memberUID, id, c.cancelTimeout)
	return err
}

type cancelAnswer struct {
	Cancelled bool `json:"cancelled"`
	Ended     bool `json:"ended"`
	Stopping  bool `json:"stopping"`
}

func (c *Client) cancelled(ctx context.Context, memberUID, id string, within time.Duration) (out cancelAnswer, err error) {
	params, err := marshalParams(struct{}{}, id)
	if err != nil { // unreachable: one string field
		return out, err
	}
	cctx, done := context.WithTimeout(ctx, within)
	defer done()

	req, err := c.requestFor(cctx, memberUID, MethodCancel, params)
	if err != nil {
		return out, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return out, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, errorBodyMax))
	if resp.StatusCode == http.StatusOK {
		_ = json.Unmarshal(raw, &out)
		return out, nil
	}
	return out, fmt.Errorf("runner: the cancel for call %s was refused with %d", id, resp.StatusCode)
}

func readJSONResult(ctx context.Context, body io.Reader, method string) (json.RawMessage, error) {
	raw, err := io.ReadAll(body)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("runner: reading the %s result: %w", method, err)
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, fmt.Errorf("runner: %s answered 200 with an empty body", method)
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("runner: %s answered with something that is not JSON (%s)",
			method, domain.TruncateHead(string(raw), 200))
	}
	return json.RawMessage(raw), nil
}

func (c *Client) doneError(ctx context.Context, f frame, method string) error {
	code, message := CodeInternal, "the runner reported a failure with no detail"
	if text := f.Error.text(); text != "" {
		message = text
	}
	if f.Error != nil && strings.TrimSpace(f.Error.Code) != "" {
		code = strings.TrimSpace(f.Error.Code)
	}
	if code == CodeNotReady {
		return &domain.RunnerBlock{Detail: message, NotReady: true}
	}
	if code == CodeCancelled {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
	}
	return &Error{Code: code, Message: message, Method: method, Detail: f.Error.detail()}
}

func (c *Client) statusError(resp *http.Response, memberUID, method string) error {
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, errorBodyMax))
	var payload refusal
	_ = json.Unmarshal(bytes.TrimSpace(snippet), &payload)

	code := payload.code()
	detail := payload.text()
	if detail == "" {
		detail = domain.TruncateHead(strings.TrimSpace(string(snippet)), 300)
	}

	if code == codeRunnerNotAttached {
		if detail == "" {
			detail = "no computer is attached for this member"
		}
		return &domain.RunnerBlock{MemberUID: memberUID, Detail: detail}
	}
	if code == CodeNotReady || (code == "" && resp.StatusCode == http.StatusConflict) {
		return &domain.RunnerBlock{MemberUID: memberUID, Detail: detail, NotReady: true}
	}
	if code == "" {
		code = codeForStatus(resp.StatusCode)
	}
	return &Error{Code: code, Message: detail, Method: method, Status: resp.StatusCode, Detail: payload.Nested.detail()}
}

func codeForStatus(status int) string {
	switch status {
	case http.StatusBadRequest:
		return CodeBadRequest
	case http.StatusNotFound:
		return CodeUnsupportedMethod
	case http.StatusConflict:
		return CodeNotReady
	case statusCancelled, http.StatusRequestTimeout:
		return CodeCancelled
	case http.StatusBadGateway:
		return CodeUpstream
	default:
		return CodeInternal
	}
}

func (c *Client) transportError(ctx context.Context, method string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return fmt.Errorf("%w for %s: %w", errUnreachable, method, err)
}

func (c *Client) capFor(ctx context.Context) time.Duration {
	if deadline, ok := ctx.Deadline(); ok {
		if left := time.Until(deadline) + c.cancelGrace; left > 0 {
			return left
		}
		return c.cancelGrace
	}
	return c.hardCap
}

func isNDJSON(contentType string) bool {
	media, _, _ := strings.Cut(contentType, ";")
	switch strings.ToLower(strings.TrimSpace(media)) {
	case "application/x-ndjson", "application/ndjson":
		return true
	default:
		return false
	}
}

func marshalParams(params any, id string) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("runner: encoding call params: %w", err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return raw, nil
	}
	if object == nil {
		object = map[string]json.RawMessage{}
	}
	if id != "" {
		object["id"], _ = json.Marshal(id)
	}
	spliced, err := json.Marshal(object)
	if err != nil {
		return nil, fmt.Errorf("runner: encoding call params: %w", err)
	}
	return spliced, nil
}

func nextID() string {
	return "c-" + uuid.NewString()[:8] + "-" + strconv.FormatUint(callSeq.Add(1), 10)
}

var callSeq atomic.Uint64
