package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func audienceBody(base, token string) string {
	return fmt.Sprintf(`{"job_id":%q,"tenant_id":%q,"base_url":%q,"token":%q,"member_uid":"uid-1"}`, boardRunID, boardTenant, base, token)
}

func TestAnAudienceOfferIsForwardedAndItsTokenScrubbed(t *testing.T) {
	cfg, st := localConfig(t)
	f := newLocalExec(t)
	st.executor.publish(f.proc)

	res := request(t, cfg, st, http.MethodPost, "/audience.offer", audienceBody("https://app.example.com/api", boardToken1))
	var sent audienceOffer
	if err := json.Unmarshal([]byte(f.bodies["/exec/audience.offer"]), &sent); err != nil ||
		sent != (audienceOffer{boardRunID, boardTenant, "https://app.example.com/api", boardToken1, "uid-1"}) {
		t.Fatalf("offer = %d %s, the executor got %s", res.status, res.body, f.bodies["/exec/audience.offer"])
	}
	if strings.Contains(res.body, boardToken1) {
		t.Fatalf("body = %s, want the token scrubbed", res.body)
	}
	if got := newRunnerServer(cfg, st).executorRedactor("")([]byte(boardToken1)); strings.Contains(string(got), boardToken1) {
		t.Fatal("the token is left in what the executor says later")
	}

	stop := fmt.Sprintf(`{"job_id":%q,"tenant_id":%q}`, boardRunID, boardTenant)
	request(t, cfg, st, http.MethodPost, "/audience.stop", stop)
	if got := f.bodies["/exec/audience.stop"]; got != stop {
		t.Fatalf("the executor got %s", got)
	}
	request(t, cfg, st, http.MethodPost, "/audience.page", `{"url":"https://example.com/"}`)
	if got := f.bodies["/exec/audience.page"]; got != `{"url":"https://example.com/"}` {
		t.Fatalf("the executor got %s", got)
	}
}

func TestAnAudienceCallIsRefused(t *testing.T) {
	cfg, st := localConfig(t)
	f := newLocalExec(t)
	st.executor.publish(f.proc)
	own := "https://app.example.com"
	for name, c := range map[string][2]string{
		"another host": {"/audience.offer", audienceBody("https://evil.example.com", boardToken1)},
		"short token":  {"/audience.offer", audienceBody(own, "short")},
		"job id":       {"/audience.offer", strings.Replace(audienceBody(own, boardToken1), boardRunID, "x", 1)},
		"tenant id":    {"/audience.offer", strings.Replace(audienceBody(own, boardToken1), boardTenant, "../x", 1)},
		"no member":    {"/audience.offer", strings.Replace(audienceBody(own, boardToken1), "uid-1", "", 1)},
		"stop":         {"/audience.stop", `{"job_id":"x"}`},
		"page scheme":  {"/audience.page", `{"url":"file:///etc/passwd"}`},
		"page missing": {"/audience.page", `{}`},
	} {
		res := request(t, cfg, st, http.MethodPost, c[0], c[1])
		if res.status != http.StatusBadRequest || res.code() != codeBadRequest || strings.Contains(res.body, boardToken1) {
			t.Errorf("%s = %d %s, want 400", name, res.status, res.body)
		}
	}
}
