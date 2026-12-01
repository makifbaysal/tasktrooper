package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Board runs on this computer. The cloud offers a run and the executor's board
// engine takes it from there, calling back over the local channel. The run's
// token is a secret this program forwards and then keeps in memory only to
// scrub it out of whatever the executor says.

const (
	boardTokenLabel  = "BOARD_RUN_TOKEN:"
	maxBoardTokens   = 64
	minBoardTokenLen = 16
	maxBoardTokenLen = 8192
	maxMemberUIDLen  = 256
)

var uuidText = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

type boardOffer struct {
	RunID    string `json:"run_id"`
	TenantID string `json:"tenant_id"`
	BaseURL  string `json:"base_url"`
	Token    string `json:"token"`
	// MemberUID names the copy of the company's configuration the run uses.
	MemberUID string `json:"member_uid,omitempty"`
}

type boardStop struct {
	RunID    string `json:"run_id"`
	TenantID string `json:"tenant_id"`
}

func checkBoardIDs(runID, tenantID string) *rpcError {
	if !uuidText.MatchString(runID) {
		return failure(codeBadRequest, "run_id is not a uuid")
	}
	if !uuidText.MatchString(tenantID) {
		return failure(codeBadRequest, "tenant_id is not a uuid")
	}
	return nil
}

// sameOrigin compares scheme, host and port. A run must report to the control
// plane this runner is paired with and to nothing else.
func sameOrigin(raw, own string) bool {
	a, err := url.Parse(raw)
	if err != nil {
		return false
	}
	b, err := url.Parse(own)
	if err != nil {
		return false
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if u.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	return a.User == nil && a.Opaque == "" && a.RawQuery == "" && a.Fragment == "" &&
		(a.Scheme == "http" || a.Scheme == "https") && a.Scheme == b.Scheme &&
		a.Hostname() != "" && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

// handleBoardOffer never quotes the body in a refusal: the token is in it.
func (s *runnerServer) handleBoardOffer(w http.ResponseWriter, r *http.Request) {
	var offer boardOffer
	if !readBoardCall(w, r, &offer) {
		return
	}
	if e := checkBoardIDs(offer.RunID, offer.TenantID); e != nil {
		writeError(w, e)
		return
	}
	if !sameOrigin(offer.BaseURL, s.cfg.runnerURL) {
		writeError(w, failure(codeBadRequest, "base_url is not this runner's own control plane"))
		return
	}
	if len(offer.Token) < minBoardTokenLen || len(offer.Token) > maxBoardTokenLen || providerControl.MatchString(offer.Token) {
		writeError(w, failure(codeBadRequest, "token is not a run token"))
		return
	}
	if len(offer.MemberUID) > maxMemberUIDLen || providerControl.MatchString(offer.MemberUID) {
		writeError(w, failure(codeBadRequest, "member_uid is not a member's id"))
		return
	}
	if ex := s.state.executorSupervisor(); ex != nil {
		ex.board.hold(offer.RunID, offer.Token)
	}
	s.forwardBoard(w, r, "/exec/board.offer", offer)
}

func (s *runnerServer) handleBoardStop(w http.ResponseWriter, r *http.Request) {
	var stop boardStop
	if !readBoardCall(w, r, &stop) {
		return
	}
	if e := checkBoardIDs(stop.RunID, stop.TenantID); e != nil {
		writeError(w, e)
		return
	}
	s.forwardBoard(w, r, "/exec/board.stop", stop)
}

func readBoardCall(w http.ResponseWriter, r *http.Request, into any) bool {
	body, readErr := readBody(r)
	if readErr != nil {
		writeError(w, readErr)
		return false
	}
	if err := json.Unmarshal(body, into); err != nil {
		writeError(w, failure(codeBadRequest, "the request body is not the expected object"))
		return false
	}
	return true
}

// forwardBoard sends what was validated, re-encoded: a body forwarded as it
// came could spell a field twice and be read differently on the other side.
func (s *runnerServer) forwardBoard(w http.ResponseWriter, r *http.Request, path string, doc any) {
	body, err := json.Marshal(doc)
	if err != nil {
		writeError(w, failure(codeInternal, "encoding the executor request: %v", err))
		return
	}
	s.forwardExecutorBytes(w, r, path, body, func(resp *http.Response) bool {
		if resp.StatusCode != http.StatusNotFound {
			return false
		}
		writeError(w, failure(codeUnsupportedMethod, "this machine's local executor does not serve %s", strings.TrimPrefix(path, "/exec/")))
		return true
	})
}

// boardTokens are the tokens of the runs offered lately, newest last.
type boardTokens struct {
	mu     sync.Mutex
	tokens []boardToken
}

type boardToken struct{ runID, token string }

func (b *boardTokens) hold(runID, token string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, t := range b.tokens {
		if t.runID == runID && t.token == token {
			return
		}
	}
	b.tokens = append(b.tokens, boardToken{runID, token})
	if len(b.tokens) > maxBoardTokens {
		b.tokens = append([]boardToken(nil), b.tokens[len(b.tokens)-maxBoardTokens:]...)
	}
}

// into adds the tokens to a set of held secrets. A run offered
// twice with two tokens has both scrubbed.
func (b *boardTokens) into(held map[string]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, t := range b.tokens {
		label := boardTokenLabel + t.runID
		if _, taken := held[label]; taken {
			label += ":" + strconv.Itoa(i)
		}
		held[label] = t.token
	}
}

// redactor scrubs what a call holds, and the tokens of the board runs this
// computer has been offered.
func (s *runnerServer) redactor(held map[string]string) func([]byte) []byte {
	if ex := s.state.executorSupervisor(); ex != nil {
		ex.board.into(held)
	}
	return heldSecretRedactor(s.cfg.policy, held)
}

// scrubOutput scrubs the executor's own log lines.
func (e *executorSupervisor) scrubOutput(line []byte) []byte {
	if e.scrub != nil {
		line = e.scrub(line)
	}
	held := map[string]string{}
	e.board.into(held)
	if redact := newSecretRedactor(held); redact != nil {
		line = redact(line)
	}
	return line
}
