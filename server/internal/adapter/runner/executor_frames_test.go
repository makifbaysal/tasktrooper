package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

func callID(r *http.Request) string {
	var body struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	return body.ID
}

func TestDo_ExecutorEventFramesReachOnEvent(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		id := callID(r)
		writeNDJSON(w,
			fmt.Sprintf(`{"v":1,"id":%q,"event":"started"}`, id),
			fmt.Sprintf(`{"v":1,"id":%q,"event":"event","payload":{"seq":1,"kind":"text","delta":"hel"}}`, id),
			fmt.Sprintf(`{"v":1,"id":%q,"event":"event","payload":{"seq":2,"kind":"text","delta":"lo"}}`, id),
			fmt.Sprintf(`{"v":1,"id":%q,"event":"done","ok":true,"result":{"final_text":"hello"}}`, id),
		)
	})

	var payloads []string
	raw, err := c.Do(context.Background(), "member-1", port.RunnerCall{
		Method:  "agent.run",
		Params:  map[string]string{"run_id": "r-1"},
		OnEvent: func(p json.RawMessage) { payloads = append(payloads, string(p)) },
	})

	require.NoError(t, err)
	require.JSONEq(t, `{"final_text":"hello"}`, string(raw))
	require.Len(t, payloads, 2)
	require.JSONEq(t, `{"seq":1,"kind":"text","delta":"hel"}`, payloads[0])
}

func TestDo_ExecutorFailureKeepsItsDetail(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		id := callID(r)
		writeNDJSON(w,
			fmt.Sprintf(`{"v":1,"id":%q,"event":"done","ok":false,"error":{"code":"budget_exhausted","message":"out of turns","partial":"half done","run":{"tool_usage":["read_file"]}}}`, id),
		)
	})

	_, err := c.Do(context.Background(), "member-1", port.RunnerCall{Method: "agent.run", Params: map[string]string{"run_id": "r-1"}})

	rerr, ok := ErrorOf(err)
	require.True(t, ok, "%v", err)
	require.Equal(t, "budget_exhausted", rerr.Code)
	require.Equal(t, "out of turns", rerr.Message)
	var detail struct {
		Partial string `json:"partial"`
	}
	require.NoError(t, json.Unmarshal(rerr.Detail, &detail))
	require.Equal(t, "half done", detail.Partial)
}

func TestDo_ExecutorRefusalBeforeTheStreamKeepsItsDetail(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"v":1,"error":{"code":"rate_limited","message":"slow down","retry_after_ms":1500}}`))
	})

	_, err := c.Do(context.Background(), "member-1", port.RunnerCall{Method: "llm.complete", Params: map[string]string{"provider_id": "openai"}})

	rerr, ok := ErrorOf(err)
	require.True(t, ok, "%v", err)
	require.Equal(t, "rate_limited", rerr.Code)
	require.Contains(t, string(rerr.Detail), `"retry_after_ms":1500`)
}
