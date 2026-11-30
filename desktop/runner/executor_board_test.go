package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	boardRunID  = "0b0f6a52-8a5e-4c39-9a4e-0c5a54b6d001"
	boardTenant = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	boardToken1 = "board-run-token-0123456789"
)

func offerBody(base, token string) string {
	return fmt.Sprintf(`{"run_id":%q,"tenant_id":%q,"base_url":%q,"token":%q}`, boardRunID, boardTenant, base, token)
}

func TestABoardOfferIsForwardedAndItsTokenScrubbed(t *testing.T) {
	logs := captureLogs(t)
	cfg, st := localConfig(t)
	f := newLocalExec(t)
	st.executor.publish(f.proc)

	res := request(t, cfg, st, http.MethodPost, "/board.offer", offerBody("https://APP.example.com:443/api", boardToken1))
	if res.status != http.StatusAccepted || !strings.Contains(res.body, `"accepted":true`) {
		t.Fatalf("offer = %d %s, want the executor's own status and body", res.status, res.body)
	}
	if strings.Contains(res.body, boardToken1) || !strings.Contains(res.body, "redacted") {
		t.Fatalf("body = %s, want the token scrubbed", res.body)
	}
	var sent boardOffer
	if err := json.Unmarshal([]byte(f.bodies["/exec/board.offer"]), &sent); err != nil ||
		sent != (boardOffer{boardRunID, boardTenant, "https://APP.example.com:443/api", boardToken1, ""}) {
		t.Fatalf("the executor got %s", f.bodies["/exec/board.offer"])
	}

	withMember := strings.Replace(offerBody("https://app.example.com/api", boardToken1), "}", `,"member_uid":"uid-1"}`, 1)
	res = request(t, cfg, st, http.MethodPost, "/board.offer", withMember)
	if res.status != http.StatusAccepted || !strings.Contains(f.bodies["/exec/board.offer"], `"member_uid":"uid-1"`) {
		t.Fatalf("offer = %d %s, the executor got %s", res.status, res.body, f.bodies["/exec/board.offer"])
	}

	res = request(t, cfg, st, http.MethodPost, "/board.stop", fmt.Sprintf(`{"run_id":%q,"tenant_id":%q}`, boardRunID, boardTenant))
	if res.status != http.StatusOK {
		t.Fatalf("stop = %d %s", res.status, res.body)
	}
	if got := f.bodies["/exec/board.stop"]; got != fmt.Sprintf(`{"run_id":%q,"tenant_id":%q}`, boardRunID, boardTenant) {
		t.Fatalf("the executor got %s", got)
	}

	// Held from here on: whatever the executor says later, in a forwarded
	// answer, a CLI run's frames or its own log, is scrubbed of it.
	s := newRunnerServer(cfg, st)
	line := []byte(`{"x":"` + boardToken1 + `"}`)
	for name, redact := range map[string]func([]byte) []byte{
		"executor": s.executorRedactor(""),
		"checkout": s.checkoutRedactor(""),
		"cli":      s.redactor(cliSurface{}.held()),
		"output":   st.executor.scrubOutput,
	} {
		if strings.Contains(string(redact(line)), boardToken1) {
			t.Errorf("%s leaves the token in", name)
		}
	}
	out := newExecutorOutput(st.executor.scrubOutput)
	_, _ = out.Write([]byte("starting with " + boardToken1 + "\n"))
	if strings.Contains(out.suffix(), boardToken1) || strings.Contains(logs.String(), boardToken1) {
		t.Fatal("the token reached a log")
	}
}

func TestABoardOfferIsRefused(t *testing.T) {
	logs := captureLogs(t)
	cfg, st := localConfig(t)
	f := newLocalExec(t)
	st.executor.publish(f.proc)
	own := "https://app.example.com"
	for name, body := range map[string]string{
		"another host":       offerBody("https://evil.example.com", boardToken1),
		"a suffix of it":     offerBody("https://app.example.com.evil.com", boardToken1),
		"another scheme":     offerBody("http://app.example.com", boardToken1),
		"another port":       offerBody("https://app.example.com:8443", boardToken1),
		"credentials":        offerBody("https://app.example.com@evil.example.com", boardToken1),
		"credentials before": offerBody("https://x:y@app.example.com", boardToken1),
		"a query":            offerBody(own+"?x=1", boardToken1),
		"no scheme":          offerBody("//app.example.com", boardToken1),
		"no url":             offerBody("", boardToken1),
		"a bad url":          offerBody("https://app.example.com:bad", boardToken1),
		"no token":           offerBody(own, ""),
		"a short token":      offerBody(own, "short"),
		"a control in it":    offerBody(own, boardToken1+"\n"),
		"run id":             strings.Replace(offerBody(own, boardToken1), boardRunID, "run-1", 1),
		"tenant id":          strings.Replace(offerBody(own, boardToken1), boardTenant, "../x", 1),
		"member uid":         strings.Replace(offerBody(own, boardToken1), "}", `,"member_uid":"a\u0000b"}`, 1),
		"a long member uid":  strings.Replace(offerBody(own, boardToken1), "}", `,"member_uid":"`+strings.Repeat("u", 300)+`"}`, 1),
		"not an object":      `["` + boardToken1 + `"]`,
		"a wrong type":       `{"run_id":"x","token":{"` + boardToken1 + `":1}}`,
		"a duplicate base":   strings.Replace(offerBody(own, boardToken1), `"token"`, `"BASE_URL":"https://evil.example.com","token"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			res := request(t, cfg, st, http.MethodPost, "/board.offer", body)
			if res.status != http.StatusBadRequest || res.code() != codeBadRequest {
				t.Fatalf("offer = %d %s, want 400 bad_request", res.status, res.body)
			}
			if strings.Contains(res.body, boardToken1) {
				t.Fatalf("the refusal quotes the token: %s", res.body)
			}
		})
	}
	for _, body := range []string{`{"run_id":"x","tenant_id":"` + boardTenant + `"}`, `{"run_id":"` + boardRunID + `"}`, `x`} {
		if res := request(t, cfg, st, http.MethodPost, "/board.stop", body); res.status != http.StatusBadRequest {
			t.Errorf("stop %s = %d", body, res.status)
		}
	}
	if res := request(t, cfg, st, http.MethodGet, "/board.offer", ""); res.code() != codeUnsupportedMethod {
		t.Errorf("GET = %s", res.body)
	}
	if len(f.bodies) != 0 {
		t.Fatalf("the executor was sent %v", f.bodies)
	}
	if strings.Contains(logs.String(), boardToken1) {
		t.Fatal("a refused token reached a log")
	}
}

func TestABoardOfferNeedsAnExecutorThatTakesIt(t *testing.T) {
	cfg, st := localConfig(t)
	body := offerBody("https://app.example.com", boardToken1)
	if res := request(t, cfg, st, http.MethodPost, "/board.offer", body); res.status != http.StatusConflict || res.code() != codeNotReady {
		t.Fatalf("with the executor down: %d %s", res.status, res.body)
	}
	cfg.executorBin = ""
	if res := request(t, cfg, newState(), http.MethodPost, "/board.offer", body); res.status != http.StatusConflict || res.code() != codeNotReady {
		t.Fatalf("with none: %d %s", res.status, res.body)
	}
	if res := request(t, cfg, newState(), http.MethodPost, "/board.stop", fmt.Sprintf(`{"run_id":%q,"tenant_id":%q}`, boardRunID, boardTenant)); res.code() != codeNotReady {
		t.Fatalf("stop with none: %s", res.body)
	}

	old := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(old.Close)
	cfg, st = localConfig(t)
	st.executor.publish(&executorProcess{base: old.URL, token: "x", exited: make(chan struct{})})
	if res := request(t, cfg, st, http.MethodPost, "/board.offer", body); res.status != http.StatusNotFound || res.code() != codeUnsupportedMethod {
		t.Fatalf("with an old one: %d %s", res.status, res.body)
	}
}

func TestBoardTokensAreBoundedAndAllScrubbed(t *testing.T) {
	var b boardTokens
	b.hold("run", "token-first-0123456789")
	b.hold("run", "token-first-0123456789")
	b.hold("run", "token-second-0123456789")
	held := map[string]string{}
	if b.into(held); len(held) != 2 {
		t.Fatalf("held = %v, want both tokens of the run", held)
	}
	for i := range 2 * maxBoardTokens {
		b.hold(fmt.Sprintf("run-%d", i), fmt.Sprintf("token-%d-0123456789", i))
	}
	held = map[string]string{}
	if b.into(held); len(held) != maxBoardTokens {
		t.Fatalf("%d held, want %d", len(held), maxBoardTokens)
	}
}

func TestPreflightSaysBoardRunsOnlyWhenTheExecutorDoes(t *testing.T) {
	for mode, want := range map[string]bool{"board": true, "ok": false} {
		t.Run(mode, func(t *testing.T) {
			h := startFakeExecutor(t, mode, fastExecutorTimings)
			h.st.setPreflight(json.RawMessage(`{"os":"test"}`))
			h.awaitReady(t)
			res := request(t, h.cfg, h.st, http.MethodGet, "/preflight.report", "")
			var got map[string]any
			if err := json.Unmarshal([]byte(res.body), &got); err != nil {
				t.Fatalf("report = %s: %v", res.body, err)
			}
			if v, present := got["board_runs"]; present != want || (want && v != true) {
				t.Fatalf("report = %s", res.body)
			}
		})
	}
	st := newState()
	st.setPreflight(json.RawMessage(`{}`))
	if res := request(t, config{}, st, http.MethodGet, "/preflight.report", ""); strings.Contains(res.body, "board_runs") {
		t.Fatalf("a machine with no executor said %s", res.body)
	}
}

// Against a real child process: the runner's channel follows it across a
// restart, and an executor from before board work is left alone.
func TestTheChannelFollowsARealExecutorAcrossARestart(t *testing.T) {
	h := startFakeExecutor(t, "boardexit", fastExecutorTimings)
	ch := startLocalChannel(t.Context(), h.cfg, h.st, fastLocalTimings)
	t.Cleanup(ch.close)
	deadline := time.Now().Add(10 * time.Second)
	for {
		tokens := map[string]bool{}
		for _, l := range h.lines(t, "local-replies") {
			tokens[l] = true
		}
		if len(tokens) >= 2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d executors got an answer, want two", len(tokens))
		}
		time.Sleep(20 * time.Millisecond)
	}
}
