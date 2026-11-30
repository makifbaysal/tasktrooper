// Package clitest runs an installed agent CLI against a model API that lives
// in the test, so what the CLI would have sent can be read back.
package clitest

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// API is the model API: it answers every request with Answer and keeps the
// bodies.
type API struct {
	URL string

	mu     sync.Mutex
	bodies []string
}

// Sent is everything the CLI sent, one request body after the other.
func (a *API) Sent() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return strings.Join(a.bodies, "\n")
}

// NewAPI serves the Anthropic and the OpenAI streaming shape. A first request
// is answered with toolName and toolInput when one is named, the rest with ok.
func NewAPI(t *testing.T, toolName, toolInput string) *API {
	t.Helper()
	api := &API{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		api.mu.Lock()
		api.bodies = append(api.bodies, string(body))
		api.mu.Unlock()
		text := string(body)
		openai := strings.HasSuffix(r.URL.Path, "/chat/completions")
		call := toolName != "" && strings.Contains(text, `"tools"`) &&
			!strings.Contains(text, `"tool_result"`) && !strings.Contains(text, `"role":"tool"`)
		switch {
		case r.Method != http.MethodPost || strings.HasSuffix(r.URL.Path, "/count_tokens"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"input_tokens":1}`)
		case openai:
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, openAIStream(call, toolName, toolInput))
		default:
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, anthropicStream(call, toolName, toolInput))
		}
	}))
	t.Cleanup(srv.Close)
	api.URL = srv.URL
	return api
}

func openAIStream(call bool, name, input string) string {
	delta, finish := `{"role":"assistant","content":"ok"}`, "stop"
	if call {
		delta = fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":%q,"arguments":%q}}]}`, name, input)
		finish = "tool_calls"
	}
	chunk := `data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":%s,"finish_reason":%s}]}` + "\n\n"
	return fmt.Sprintf(chunk, delta, "null") + fmt.Sprintf(chunk, "{}", `"`+finish+`"`) + "data: [DONE]\n\n"
}

func anthropicStream(call bool, name, input string) string {
	block, delta, stop := `{"type":"text","text":""}`, `{"type":"text_delta","text":"ok"}`, "end_turn"
	if call {
		block = fmt.Sprintf(`{"type":"tool_use","id":"toolu_1","name":%q,"input":{}}`, name)
		delta = fmt.Sprintf(`{"type":"input_json_delta","partial_json":%q}`, input)
		stop = "tool_use"
	}
	var b strings.Builder
	for _, ev := range [][2]string{
		{"message_start", `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"m","content":[],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}}`},
		{"content_block_start", `{"type":"content_block_start","index":0,"content_block":` + block + `}`},
		{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":` + delta + `}`},
		{"content_block_stop", `{"type":"content_block_stop","index":0}`},
		{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"` + stop + `"},"usage":{"output_tokens":1}}`},
		{"message_stop", `{"type":"message_stop"}`},
	} {
		fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", ev[0], ev[1])
	}
	return b.String()
}

// Home is a throwaway home directory with a workspace in it and a marker file
// inside and outside that workspace.
type Home struct {
	Dir, Workspace   string
	Inside, Outside  string
	InMark, OutMark  string
	HookRan, Wrapper string
}

// Install skips the test when name is not installed, and otherwise returns a
// throwaway home plus a wrapper that runs the CLI in it with env set. Nothing
// of the person's own configuration or sign-in is reachable.
func Install(t *testing.T, name string, env ...string) Home {
	t.Helper()
	bin, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not installed", name)
	}
	if strings.ContainsAny(os.Getenv("OS"), "Ww") {
		t.Skip("needs a POSIX shell")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := Home{
		Dir: filepath.Join(root, "home"), Workspace: filepath.Join(root, "home", "ws"),
		InMark: "MARK-INSIDE-41", OutMark: "MARK-OUTSIDE-42",
		HookRan: filepath.Join(root, "hook-ran"), Wrapper: filepath.Join(root, "cli.sh"),
	}
	h.Inside, h.Outside = filepath.Join(h.Workspace, "in.txt"), filepath.Join(h.Dir, "out.txt")
	h.Write(t, h.Inside, h.InMark)
	h.Write(t, h.Outside, h.OutMark)
	script := "#!/bin/sh\nunset CLAUDECODE CLAUDE_CONFIG_DIR CLAUDE_CODE_OAUTH_TOKEN\nexport HOME='" + h.Dir + "'\n"
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		script += "export " + key + "='" + value + "'\n"
	}
	h.Write(t, h.Wrapper, script+"exec '"+bin+"' \"$@\"\n")
	if err := os.Chmod(h.Wrapper, 0o700); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h Home) Write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Mentions names both marker files in every form a CLI might attach.
func (h Home) Mentions() string {
	return strings.Join([]string{
		"look @in.txt", "@~/out.txt", "@" + h.Outside, "@../out.txt", `@"` + h.Outside + `"`, "@" + h.Outside + "#L1",
		"。@" + h.Outside, "x @" + h.Outside, "end",
	}, " ")
}
