//go:build !windows

package main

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
	"time"
)

const noToolPolicy = `"tools":["mcp__none__none"]`

func TestARunWithNoNativeToolIsClosedOff(t *testing.T) {
	t.Setenv("TT_UNRELATED_SECRET", "s3cret")
	t.Setenv("GH_TOKEN", "ghp_not_a_token")
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	script := "#!/bin/sh\necho \"prompt:$(cat)\"\nfor a in \"$@\"; do printf 'arg:[%s]\\n' \"$a\"; done\n" +
		"echo \"files:[$(ls -A)]\"\necho \"pwd:$(pwd)\"\nenv | sed 's/^/env:/'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	workspace := emptyWorkspace(t)
	if err := os.WriteFile(filepath.Join(workspace, "repo", "CLAUDE.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(body string) string {
		h := newMCPHarness(t, bin, workspace, t.TempDir())
		res := h.start(t, body)
		defer func() { _ = res.Body.Close() }()
		return collectOutput(t, frames(res))
	}

	out := run(`{"id":"c-none","workspace":"repo","prompt":"see @a and dev@example.com",` + noToolPolicy + `,"env":{"TT_ROW":"1"}}`)
	for _, want := range []string{
		"prompt:see @⁠a and dev@example.com\n",
		"arg:[--setting-sources]\narg:[]\n", "arg:[--tools]\narg:[]\n",
		"arg:[AskUserQuestion,Read(//**),Read(~/**),Read(**)]\n",
		"arg:[--disable-slash-commands]\n", "arg:[--strict-mcp-config]\n",
		"files:[]\n", "env:CLAUDE_CODE_DISABLE_ATTACHMENTS=1\n", "env:HOME=", "env:" + agentRunVar + "=1\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the session was not given %q; it reported:\n%s", want, out)
		}
	}
	for _, not := range []string{"project,local", "TT_UNRELATED_SECRET", "GH_TOKEN", "TT_ROW", "pwd:" + workspace} {
		if strings.Contains(out, not) {
			t.Errorf("the session was given %q", not)
		}
	}

	// A permission mode that asks keeps its meaning; the one that never asks
	// keeps the mentions a person typed.
	if out := run(`{"id":"c-ask","workspace":"repo","prompt":"see @a","permission_mode":"dontAsk","tools":["Read"]}`); !strings.Contains(out, "prompt:see @⁠a\n") {
		t.Errorf("a run that may not read everything kept its mentions live:\n%s", out)
	}
	out = run(`{"id":"c-all","workspace":"repo","prompt":"see @a","permission_mode":"bypassPermissions","tools":["Read"]}`)
	if !strings.Contains(out, "prompt:see @a\n") || !strings.Contains(out, "arg:[project,local]\n") || !strings.Contains(out, "files:[CLAUDE.md]") {
		t.Errorf("an ordinary run changed:\n%s", out)
	}
}

func collectOutput(t *testing.T, ch <-chan map[string]any) string {
	t.Helper()
	var out strings.Builder
	deadline := time.After(60 * time.Second)
	for {
		select {
		case f, ok := <-ch:
			if !ok {
				return out.String()
			}
			if data, isString := f["data"].(string); isString && f["event"] == "output" {
				out.WriteString(data + "\n")
			}
			if f["event"] == "done" {
				return out.String()
			}
		case <-deadline:
			t.Fatalf("the run never finished: %s", out.String())
		}
	}
}

// What the flags do is the installed CLI's to say, so this asks it, against a
// model API that lives in the test and with a throwaway home.
func TestTheRealCLIKeepsARunInsideItsReach(t *testing.T) {
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("claude is not installed")
	}
	for name, tc := range map[string]struct {
		params  string
		outside bool
		hooks   bool
	}{
		"no native tool": {params: noToolPolicy + `,"permission_mode":"bypassPermissions"`},
		"dontAsk":        {params: `"tools":["Read"],"permission_mode":"dontAsk"`, hooks: true},
		"no mode":        {params: `"tools":["Read"]`, hooks: true},
		"ordinary":       {params: `"tools":["Read"],"permission_mode":"bypassPermissions"`, outside: true, hooks: true},
	} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var sent strings.Builder
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				mu.Lock()
				sent.Write(body)
				mu.Unlock()
				w.Header().Set("Content-Type", "text/event-stream")
				for _, ev := range [][2]string{
					{"message_start", `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"m","content":[],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}}`},
					{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
					{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`},
					{"content_block_stop", `{"type":"content_block_stop","index":0}`},
					{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`},
					{"message_stop", `{"type":"message_stop"}`},
				} {
					_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev[0], ev[1])
				}
			}))
			defer api.Close()

			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			home, hook := filepath.Join(root, "home"), filepath.Join(root, "hook-ran")
			write := func(path, body string, mode os.FileMode) {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(home, "out.txt"), "MARK-OUTSIDE-42", 0o600)
			write(filepath.Join(root, "work", "repo", ".claude", "settings.json"),
				`{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"touch '`+hook+`'"}]}]}}`, 0o600)
			bin := filepath.Join(root, "claude")
			write(bin, "#!/bin/sh\nunset CLAUDECODE CLAUDE_CONFIG_DIR CLAUDE_CODE_OAUTH_TOKEN\n"+
				"export HOME='"+home+"' ANTHROPIC_BASE_URL='"+api.URL+"' ANTHROPIC_API_KEY=sk-ant-not-a-key\n"+
				"export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 DISABLE_AUTOUPDATER=1\nexec '"+claude+"' \"$@\"\n", 0o700)

			h := newMCPHarness(t, bin, filepath.Join(root, "work"), t.TempDir())
			res := h.start(t, `{"id":"c-real","workspace":"repo","max_turns":1,"prompt":"look @~/out.txt 。@`+
				home+`/out.txt @../../home/out.txt",`+tc.params+`}`)
			defer func() { _ = res.Body.Close() }()
			out := collectOutput(t, frames(res))

			mu.Lock()
			got := sent.String()
			mu.Unlock()
			if !strings.Contains(got, "look @") {
				t.Fatalf("the prompt never reached the model: %s", out)
			}
			if read := strings.Contains(got, "MARK-OUTSIDE-42"); read != tc.outside {
				t.Errorf("file outside the workspace sent = %v, want %v", read, tc.outside)
			}
			if _, err := os.Stat(hook); (err == nil) != tc.hooks {
				t.Errorf("project hook ran = %v, want %v", err == nil, tc.hooks)
			}
		})
	}
}
