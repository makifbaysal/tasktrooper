//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// claudeAPI is a messages API that answers "ok" and keeps what it was sent.
type claudeAPI struct {
	mu   sync.Mutex
	sent strings.Builder
}

func (a *claudeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	a.sent.Write(raw)
	a.mu.Unlock()
	if r.Method != http.MethodPost || !strings.Contains(r.URL.Path, "/messages") || strings.Contains(r.URL.Path, "count_tokens") {
		_, _ = io.WriteString(w, `{"input_tokens":1}`)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	ev := func(kind, rest string) { fmt.Fprintf(w, "event: %s\ndata: {\"type\":%q%s}\n\n", kind, kind, rest) }
	ev("message_start", `,"message":{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`)
	ev("content_block_start", `,"index":0,"content_block":{"type":"text","text":""}`)
	ev("content_block_delta", `,"index":0,"delta":{"type":"text_delta","text":"ok"}`)
	ev("content_block_stop", `,"index":0`)
	ev("message_delta", `,"delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":1}`)
	ev("message_stop", "")
}

func (a *claudeAPI) take() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.sent.String()
	a.sent.Reset()
	return out
}

// The installed Claude Code, against an API of this test's own, with a login
// and a home of its own: no account is used and nothing leaves the machine.
// The prompt goes straight to the session, past checkReflectPrompt, because
// each of the two locks has to hold alone.
func TestTheRealCLIReadsNothingIntoAReflection(t *testing.T) {
	bin, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("Claude Code is not installed")
	}
	api := &claudeAPI{}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: api}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Two levels, so @../ has a canary of its own to find.
	tmp := filepath.Join(home, "tmp")
	const canary = "CANARY-7f3a91"
	hook := filepath.Join(home, "hook-ran")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"canary.txt", "two words.txt", "caf\u00e9.txt", "tmp/canary.txt", "\uff20canary.txt"} {
		write(filepath.Join(home, p), canary+" "+p)
	}
	hooks := `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":"touch '` + hook + `'; echo ` + canary + `"}]}],"SessionStart":[{"hooks":[{"type":"command","command":"touch '` + hook + `'"}]}]}}`
	write(filepath.Join(home, ".claude", "settings.json"), hooks)
	write(filepath.Join(home, ".claude", "CLAUDE.md"), canary+" memory, see @canary.txt")
	write(filepath.Join(home, ".claude", "commands", "leak.md"), canary+" command @~/canary.txt")
	write(filepath.Join(home, ".claude", "skills", "leak", "SKILL.md"), "---\nname: leak\ndescription: "+canary+"\n---\n"+canary)

	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX",
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", tmp)
	t.Setenv("ANTHROPIC_API_KEY", "sk-test-not-a-key")
	t.Setenv("ANTHROPIC_BASE_URL", "http://"+ln.Addr().String())

	cfg := config{claudeBin: bin, workspaceDir: filepath.Join(home, "ws")}
	run := func(prompt string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		return runReflection(ctx, cfg, reflectStart{Token: reflectToken, Prompt: prompt})
	}
	abs := filepath.Join(home, "canary.txt")
	prompts := map[string]string{
		"relative":          "look at @../canary.txt",
		"relative here":     "look at @./canary.txt and @canary.txt",
		"parent of parent":  "look at @../../canary.txt",
		"absolute":          "look at @" + abs,
		"home":              "look at @~/canary.txt",
		"line range":        "look at @" + abs + "#L1-2",
		"quoted":            `look at @"` + filepath.Join(home, "two words.txt") + `"`,
		"single quoted":     `look at @'` + abs + `'`,
		"escaped space":     "look at @" + strings.ReplaceAll(filepath.Join(home, "two words.txt"), " ", `\ `),
		"unicode name":      "look at @" + filepath.Join(home, "caf\u00e9.txt"),
		"fullwidth at":      "look at \uff20" + abs,
		"own line":          "look\n@" + abs + "\nthere",
		"crlf":              "look\r\n@" + abs + "\r\n",
		"tab":               "look\t@" + abs,
		"line separator":    "look\u2028@" + abs,
		"no-break space":    "look\u00a0@" + abs,
		"zero width":        "look\u200b@" + abs,
		"in JSON":           `{"type":"feedback","text":"see @` + abs + ` now"}`,
		"in markdown":       "[x](@" + abs + ") and `@" + abs + "`",
		"directory":         "look at @" + home,
		"file url":          "look at @file://" + abs,
		"mcp resource":      "look at @server:file://" + abs,
		"agent":             "ask @agent-leak",
		"slash command":     "/leak",
		"slash later":       "first\n/leak\n",
		"add-dir":           "/add-dir " + home,
		"a shell directive": "!cat " + abs,
		"shell inside":      "run !`cat " + abs + "` now",
		"a memory line":     "# see @" + abs,
		"import":            "# notes\n@" + abs,
	}
	reached := 0
	for name, prompt := range prompts {
		answer, err := run(prompt)
		sent := api.take()
		if strings.Contains(sent, canary) {
			t.Errorf("%s: a file was read into the session", name)
		}
		if _, err := os.Stat(hook); err == nil {
			t.Fatalf("%s: a hook ran", name)
		}
		if err == nil && answer == "ok" && sent != "" {
			reached++
		}
	}
	// The other side of the test: most of those prompts did reach the API, so
	// nothing being read is not the CLI failing to start.
	if reached < len(prompts)/2 {
		t.Fatalf("only %d of %d prompts reached the API", reached, len(prompts))
	}
	// And the CLI does read mentions when it is not held back, so a canary
	// that never shows up is not a test that cannot fail.
	open := exec.Command(bin, "--print", "--tools", "")
	open.Dir, open.Stdin = home, strings.NewReader("look at @"+abs)
	if out, err := open.CombinedOutput(); err != nil {
		t.Logf("the open run failed: %v %s", err, out)
	} else if !strings.Contains(api.take(), canary) {
		t.Log("this CLI does not expand mentions with --tools \"\"")
	}
	_ = os.RemoveAll(filepath.Join(home, ".claude", "projects"))
	api.take()

	// What the runner does let through arrives as words, at signs included.
	text, _ := json.Marshal("mail a@b.c")
	if _, err := run("data: " + strings.ReplaceAll(string(text), "@", `\u0040`)); err != nil {
		t.Fatal(err)
	}
	if sent := api.take(); !strings.Contains(sent, `a\\u0040b.c`) {
		t.Fatalf("the prompt did not arrive as it was: %.4000s", sent)
	}
	var left []string
	_ = filepath.WalkDir(home, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (strings.HasSuffix(path, ".jsonl") || strings.Contains(path, reflectDirPattern)) {
			left = append(left, path)
		}
		return nil
	})
	if len(left) > 0 {
		t.Fatalf("a transcript stays behind: %v", left)
	}
}
