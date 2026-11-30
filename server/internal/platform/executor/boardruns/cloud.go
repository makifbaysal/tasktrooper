package boardruns

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
)

const (
	callTimeout  = 2 * time.Minute
	maxAnswer    = 32 << 20
	callAttempts = 6
	settleFirst  = 5 * time.Second
	settleMax    = 2 * time.Hour
	// maxRefusals is how often the same plain refusal is asked for again.
	maxRefusals = 8
	// roomKept is how long a run that waits for the cloud keeps its place.
	roomKept = time.Minute
	// maxPending is how long a tool call waits for one the cloud still makes.
	maxPending = time.Hour
)

// codeUnroutable is the gateway's: there is no such company (any more).
const codeUnroutable = "unroutable_mcp_request"

// codeRefused is this side's own: a plain refusal that stayed.
const codeRefused = "refused"

// refusal is the cloud's own answer that a call will not be served.
type refusal struct {
	status        int
	code, message string
	removed       bool
}

func (r *refusal) Error() string { return r.message }

func refusalCode(err error) string {
	var r *refusal
	if errors.As(err, &r) {
		return r.code
	}
	return ""
}

// cloud speaks to the one place a run was offered from, with that run's token.
type cloud struct {
	// base is the paired server's origin: every call goes there, whatever an
	// offer says.
	base string
	http *http.Client
	wait func(ctx context.Context, d time.Duration) error
}

func newCloud(address string) *cloud {
	return &cloud{
		base: originOf(address),
		http: &http.Client{
			Timeout: callTimeout,
			// The token goes where the offer said and nowhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		wait: sleep,
	}
}

// waitOr is wait, cut short by either wake; a nil one never does.
func (c *cloud) waitOr(ctx context.Context, d time.Duration, wake, heard <-chan struct{}) error {
	waited, done := context.WithCancel(ctx)
	defer done()
	go func() {
		select {
		case <-wake:
			done()
		case <-heard:
			done()
		case <-waited.Done():
		}
	}()
	_ = c.wait(waited, d)
	return ctx.Err()
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// originOf is an address's scheme, host and port; "" when it is none.
func originOf(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"https": "443", "http": "80"}[u.Scheme]
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// offered reports whether an offer is the paired server's.
func (c *cloud) offered(o localrun.Offer) bool { return c.base != "" && originOf(o.BaseURL) == c.base }

// validOffer accepts an offer whose address is the cloud's: https, or a
// development server on this computer.
func validOffer(o localrun.Offer) error {
	if _, err := uuid.Parse(o.RunID); err != nil {
		return errors.New("run_id is not an id")
	}
	if _, err := uuid.Parse(o.TenantID); err != nil {
		return errors.New("tenant_id is not an id")
	}
	if strings.TrimSpace(o.Token) == "" || len(o.Token) > 512 {
		return errors.New("token is required")
	}
	if len(o.MemberUID) > 256 {
		return errors.New("member_uid is too long")
	}
	u, err := url.Parse(o.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("base_url is not an address")
	}
	host := u.Hostname()
	loopback := host == "localhost"
	if ip := net.ParseIP(host); ip != nil {
		loopback = ip.IsLoopback()
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !loopback) {
		return errors.New("base_url must be https")
	}
	return nil
}

func (c *cloud) post(ctx context.Context, o localrun.Offer, op string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if len(raw) > localrun.MaxBody {
		return &refusal{status: http.StatusRequestEntityTooLarge, code: localrun.CodeBad, message: "that is more than one call can carry"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.base+"/api/local-runs/"+op+"?t="+url.QueryEscape(o.TenantID), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+o.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusOK {
		if out == nil {
			return nil
		}
		return json.Unmarshal(answer, out)
	}
	var e localrun.ErrorBody
	if json.Unmarshal(answer, &e) != nil {
		// The gateway's own shape.
		var g struct{ Error, Code string }
		_ = json.Unmarshal(answer, &g)
		e.Error.Message = g.Error
		if g.Code == codeUnroutable {
			e.Error.Code, e.Error.Removed = localrun.CodeGone, true
		}
	}
	r := &refusal{status: resp.StatusCode, code: e.Error.Code, message: e.Error.Message, removed: e.Error.Removed}
	if r.message == "" {
		r.message = fmt.Sprintf("the server answered %d", resp.StatusCode)
	}
	return r
}

// write is post, tried again while it may still be answered. Every try carries
// the same key, so the cloud makes the write once.
func (c *cloud) write(ctx context.Context, o localrun.Offer, op string, body, out any) error {
	delay, pending := time.Second, time.Duration(0)
	for attempt := 1; ; attempt++ {
		err := c.post(ctx, o, op, body, out)
		if refusalCode(err) == localrun.CodePending && pending < maxPending {
			// The cloud makes it right now: that is no try of its own.
			attempt--
			wait := min(time.Second+pending/4, 15*time.Second)
			if wErr := c.wait(ctx, wait); wErr != nil {
				return err
			}
			pending += wait
			continue
		}
		if err == nil || attempt == callAttempts || !again(err) {
			return err
		}
		if wErr := c.wait(ctx, delay); wErr != nil {
			return err
		}
		delay *= 3
	}
}

func again(err error) bool {
	var r *refusal
	if !errors.As(err, &r) {
		return true
	}
	return unanswered(err) && (r.code != "" || r.status >= 500)
}

// unanswered is a call that may be served later: no answer, one that is not
// this API's, or one that says so.
func unanswered(err error) bool {
	switch refusalCode(err) {
	case "", localrun.CodeRetry, localrun.CodeStale, localrun.CodePending:
		return err != nil
	}
	return false
}

// plain is a refusal that names no reason of this API's and that waiting does
// not usually change. 404 is not one: a server that knows nothing of local
// runs answers it, and the one before or after it may.
func plain(err error) bool {
	var r *refusal
	if !errors.As(err, &r) || r.code != "" || r.status < 400 || r.status >= 500 {
		return false
	}
	switch r.status {
	case http.StatusUnauthorized, http.StatusNotFound, http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
		return false
	}
	return true
}

// refusals counts a call's plain refusals in a row; enough of them are one
// that is final.
type refusals int

func (n *refusals) count(err error) error {
	if !plain(err) {
		*n = 0
		return err
	}
	if *n++; *n < maxRefusals {
		return err
	}
	return &refusal{code: codeRefused, message: err.Error()}
}

// settle is post until it is answered: for calls that are safe to repeat and
// must arrive. long, if there is one, is called when that takes a while; heard
// cuts a wait short.
func (c *cloud) settle(ctx context.Context, o localrun.Offer, op string, body, out any, long func(), heard <-chan struct{}) error {
	delay, waited := settleFirst, time.Duration(0)
	var refused refusals
	for {
		started := time.Now()
		err := refused.count(c.post(ctx, o, op, body, out))
		if err == nil || ctx.Err() != nil || !unanswered(err) {
			return err
		}
		if waited += time.Since(started) + delay; waited >= roomKept && long != nil {
			long()
		}
		if wErr := c.waitOr(ctx, delay, nil, heard); wErr != nil {
			return wErr
		}
		delay = min(delay*2, settleMax)
	}
}
