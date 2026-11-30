package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

func TestOpenAIRequestsCarryTheParametersTheModelTakes(t *testing.T) {
	for model, want := range map[string]struct {
		field  string
		effort any
	}{
		"gpt-6-luna":        {"max_completion_tokens", "none"},
		"gpt-6.2-sol":       {"max_completion_tokens", nil},
		"gpt-5-mini":        {"max_completion_tokens", nil},
		"o3":                {"max_completion_tokens", nil},
		"gpt-4o":            {"max_tokens", nil},
		"gpt-oss-120b":      {"max_tokens", nil},
		"openai/gpt-6-luna": {"max_tokens", nil},
		"local-model":       {"max_tokens", nil},
	} {
		t.Run(model, func(t *testing.T) {
			var bodies []map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				bodies = append(bodies, body)
				if body["stream"] == true {
					_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")
					return
				}
				_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
			}))
			defer srv.Close()
			client := NewOpenAICompatClient(srv.URL, model, "", 5*time.Second)
			req := domain.AgentRequest{
				Messages:  []domain.Message{{Role: domain.RoleUser, Content: "hi"}},
				MaxTokens: 64,
			}
			_, err := client.Chat(context.Background(), req)
			require.NoError(t, err)
			_, err = client.ChatStream(context.Background(), req, func(string) {})
			require.NoError(t, err)

			require.Len(t, bodies, 2)
			other := map[string]string{"max_tokens": "max_completion_tokens", "max_completion_tokens": "max_tokens"}[want.field]
			for _, body := range bodies {
				require.EqualValues(t, 64, body[want.field])
				require.NotContains(t, body, other)
				require.Equal(t, want.effort, body["reasoning_effort"])
			}
		})
	}
}
