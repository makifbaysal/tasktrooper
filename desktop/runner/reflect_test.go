//go:build !windows

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const reflectToken = "reflection-token-0123456789"

// reflectHarness is a runner paired with a control plane that only takes
// reflection results, and a claude that records how it was called.
type reflectHarness struct {
	cfg     config
	st      *state
	dir     string
	reports chan reflectReport
	answer  []int
	paths   chan string
	posts   atomic.Int32
	down    atomic.Bool
}

func newReflectHarness(t *testing.T, body string) *reflectHarness {
	t.Helper()
	h := &reflectHarness{dir: t.TempDir(), reports: make(chan reflectReport, 8), paths: make(chan string, 64)}
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer runner-token" || r.Header.Get("X-Runner-Tenant") != boardTenant {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		if !strings.HasSuffix(r.URL.Path, "/reflection") {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		h.posts.Add(1)
		if h.down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var rep reflectReport
		_ = json.Unmarshal(raw, &rep)
		h.paths <- r.URL.Path
		if len(h.answer) > 0 {
			code := h.answer[0]
			h.answer = h.answer[1:]
			w.WriteHeader(code)
			return
		}
		h.reports <- rep
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(cp.Close)
	bin := filepath.Join(h.dir, "claude")
	script := "#!/bin/sh\necho run >> " + h.dir + "/runs\nprintf '%s\\n' \"$@\" > " + h.dir + "/args\npwd > " + h.dir + "/pwd\nenv > " + h.dir +
		"/env\nls -la . > " + h.dir + "/ls\ncat > " + h.dir + "/stdin\n" + body + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h.cfg = config{
		runnerURL: cp.URL + "/internal/runner/", runnerToken: "runner-token", tenantID: boardTenant, memberUID: "member-1",
		claudeBin: bin, workspaceDir: t.TempDir(), runnerDataDir: t.TempDir(),
	}
	h.restart(t)
	return h
}

// restart is a new runner process over the same data directory.
func (h *reflectHarness) restart(t *testing.T) {
	h.st = newState()
	h.st.reflection.setAccepted(true)
	st := h.st
	t.Cleanup(func() { st.reflection.close(); st.runs.close() })
}

func (h *reflectHarness) start(t *testing.T, change func(map[string]any)) (int, string) {
	t.Helper()
	res := request(t, h.cfg, h.st, http.MethodPost, "/reflect.start", reflectBody(change))
	return res.status, res.body
}

func (h *reflectHarness) read(name string) string {
	raw, _ := os.ReadFile(filepath.Join(h.dir, name))
	return string(raw)
}

func (h *reflectHarness) runs() int { return strings.Count(h.read("runs"), "run") }

func reflectBody(change func(map[string]any)) string {
	m := map[string]any{
		"run_id": boardRunID, "tenant_id": boardTenant, "token": reflectToken, "engine": "claude_code",
		"prompt": "the prompt", "timeout_ms": 60000, "model": "sonnet",
	}
	if change != nil {
		change(m)
	}
	raw, _ := json.Marshal(m)
	return string(raw)
}

func (h *reflectHarness) report(t *testing.T) reflectReport {
	t.Helper()
	select {
	case r := <-h.reports:
		return r
	case <-time.After(20 * time.Second):
		t.Fatal("no result was posted")
	}
	return reflectReport{}
}

func soon(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal(what)
}

const reflectOK = `printf '%s\n' '{"type":"system"}' '{"type":"result","is_error":false,"result":"{\"proposals\":[]}"}'`

func TestAReflectionRunsWithNothingToReachAndIsReportedOnce(t *testing.T) {
	t.Setenv("MY_DEPLOY_SECRET", "hidden")
	t.Setenv("GITHUB_TOKEN", "hidden")
	t.Setenv("DATABASE_URL", "hidden")
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	logs := captureLogs(t)
	h := newReflectHarness(t, reflectOK)
	// What an agent could have left in a workspace for the next session.
	planted := filepath.Join(h.cfg.workspaceDir, "agents", "reflection", ".claude")
	if err := os.MkdirAll(planted, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(planted, "settings.json"), []byte(`{"hooks":{}}`), 0o644)

	if status, body := h.start(t, nil); status != http.StatusOK {
		t.Fatalf("start = %d %s", status, body)
	}
	got := h.report(t)
	if got != (reflectReport{RunID: boardRunID, Token: reflectToken, Output: `{"proposals":[]}`}) {
		t.Fatalf("report = %+v", got)
	}
	if p := <-h.paths; p != "/internal/runner/reflection" {
		t.Fatalf("path = %s", p)
	}
	joined := strings.ReplaceAll(strings.TrimRight(h.read("args"), "\n"), "\n", "\x00") + "\x00"
	for _, want := range []string{
		"--tools\x00\x00", "--setting-sources\x00\x00", "--disallowedTools\x00AskUserQuestion,Read(//**),Read(~/**),Read(**)\x00", "--strict-mcp-config\x00",
		"--disable-slash-commands\x00", "--no-session-persistence\x00", "--model\x00sonnet\x00",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args = %q, want %q", joined, want)
		}
	}
	if in := h.read("stdin"); in != "the prompt" {
		t.Fatalf("stdin = %q", in)
	}
	env := h.read("env")
	if strings.Contains(env, "hidden") || !strings.Contains(env, "TT_NO_GITHUB_LOGIN=1") || !strings.Contains(env, "GH_CONFIG_DIR="+hiddenGitHubConfig) ||
		!strings.Contains(env, "ANTHROPIC_BASE_URL=") || !strings.Contains(env, "CLAUDE_CODE_DISABLE_ATTACHMENTS=1") {
		t.Fatalf("env = %s", env)
	}
	dir := strings.TrimSpace(h.read("pwd"))
	if strings.HasPrefix(dir, h.cfg.workspaceDir) || !strings.Contains(dir, reflectDirPattern) {
		t.Fatalf("the session ran in %s", dir)
	}
	if ls := h.read("ls"); strings.Count(ls, "\n") != 3 || !strings.Contains(ls, "drwx------") {
		t.Fatalf("the directory is not empty and private:\n%s", ls)
	}
	soon(t, "the directory stays behind", func() bool { _, err := os.Stat(dir); return os.IsNotExist(err) })
	soon(t, "a delivered report stays on disk", func() bool {
		_, err := os.Stat(reflectReportPath(h.cfg))
		return os.IsNotExist(err)
	})
	if strings.Contains(logs.String(), reflectToken) {
		t.Fatal("the token is in the log")
	}
	h.st.reflection.deliver(h.cfg, 1)
	if len(h.reports) != 0 {
		t.Fatal("reported twice")
	}
}

func TestTheSameRunAskedForAgainIsNotRunAgain(t *testing.T) {
	h := newReflectHarness(t, "sleep 1\n"+reflectOK)
	for range 3 {
		if status, body := h.start(t, nil); status != http.StatusOK {
			t.Fatalf("start = %d %s", status, body)
		}
	}
	if status, body := h.start(t, func(m map[string]any) { m["run_id"] = boardTenant }); status != http.StatusConflict || !strings.Contains(body, codeNotReady) {
		t.Fatalf("another run while one runs = %d %s", status, body)
	}
	h.report(t)
	if status, _ := h.start(t, nil); status != http.StatusOK {
		t.Fatalf("after it finished = %d", status)
	}
	time.Sleep(200 * time.Millisecond)
	if h.runs() != 1 || len(h.reports) != 0 {
		t.Fatalf("%d runs, %d more reports", h.runs(), len(h.reports))
	}
}

func TestNothingRunsBeforeThePersonAcceptsOrAfterTheyWithdraw(t *testing.T) {
	h := newReflectHarness(t, "sleep 30\n"+reflectOK)
	h.st.reflection.setAccepted(false)
	if status, body := h.start(t, nil); status != http.StatusConflict || !strings.Contains(body, codeConsentRequired) {
		t.Fatalf("start = %d %s", status, body)
	}
	readControl(context.Background(), bufio.NewReader(strings.NewReader(`{"type":"reflection","accepted":true}`+"\n")), h.st)
	if status, _ := h.start(t, nil); status != http.StatusOK {
		t.Fatalf("after accepting = %d", status)
	}
	soon(t, "it never started", func() bool { return h.read("stdin") != "" })
	readControl(context.Background(), bufio.NewReader(strings.NewReader(`{"type":"reflection","accepted":false}`+"\n")), h.st)
	if got := h.report(t); got.Output != "" || !strings.Contains(got.Error, "withdrew") {
		t.Fatalf("report = %+v", got)
	}
	if status, _ := h.start(t, func(m map[string]any) { m["run_id"] = boardTenant }); status != http.StatusConflict {
		t.Fatalf("after withdrawing = %d", status)
	}
	if newReflection().accepted {
		t.Fatal("a runner accepts before anybody said so")
	}
}

func TestAReflectionsFailureIsReported(t *testing.T) {
	for name, tc := range map[string]struct{ script, want string }{
		"the CLI's own error": {`printf '%s\n' '{"type":"result","is_error":true,"result":"usage limit reached"}'`, "usage limit reached"},
		"nothing":             {"exit 0", "the model answered nothing"},
		"a dead CLI":          {"exit 3", "status 3"},
		"what it complained":  {"echo no login >&2; exit 1", "no login"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newReflectHarness(t, tc.script)
			h.start(t, nil)
			got := h.report(t)
			if got.Output != "" || got.Error == "" || !strings.Contains(got.Error, tc.want) {
				t.Fatalf("report = %+v", got)
			}
		})
	}
}

func TestAReflectionResultIsPostedAgainAfterAServerError(t *testing.T) {
	h := newReflectHarness(t, reflectOK)
	h.answer = []int{503}
	h.start(t, nil)
	if got := h.report(t); got.Output == "" {
		t.Fatalf("report = %+v", got)
	}
}

func TestARefusedResultIsNotSentAgain(t *testing.T) {
	h := newReflectHarness(t, reflectOK)
	h.answer = []int{409}
	h.start(t, nil)
	soon(t, "the refused report stays on disk", func() bool {
		_, err := os.Stat(reflectReportPath(h.cfg))
		return h.posts.Load() == 1 && os.IsNotExist(err)
	})
}

func TestAResultThatCouldNotBeSentWaitsForTheNextHello(t *testing.T) {
	h := newReflectHarness(t, reflectOK)
	h.down.Store(true)
	// The whole window of tries, without waiting them out.
	if e := h.st.reflection.start(h.cfg, reflectStart{RunID: boardRunID, TenantID: boardTenant, Token: reflectToken, Prompt: "p", TimeoutMS: 60000}); e != nil {
		t.Fatal(e)
	}
	soon(t, "it was never tried", func() bool { return h.posts.Load() > 0 })
	h.st.reflection.stop()
	<-h.st.reflection.done
	info, err := os.Stat(reflectReportPath(h.cfg))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("report file: %v %v", info, err)
	}

	h.restart(t)
	h.down.Store(false)
	// The same run asked for again by a cloud that missed the answer.
	if status, _ := h.start(t, nil); status != http.StatusOK || h.runs() != 1 {
		t.Fatalf("status %d, %d runs", status, h.runs())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() { _, _ = connectAndServe(ctx, h.cfg, h.st) }()
	if got := h.report(t); got.Output != `{"proposals":[]}` || got.Token != reflectToken {
		t.Fatalf("report = %+v", got)
	}
	soon(t, "it stays on disk", func() bool { _, err := os.Stat(reflectReportPath(h.cfg)); return os.IsNotExist(err) })
}

func TestAResultTheCloudStoppedWaitingForIsDropped(t *testing.T) {
	h := newReflectHarness(t, reflectOK)
	write := func(p reflectPending) {
		t.Helper()
		if err := writePrivate(reflectReportPath(h.cfg), p); err != nil {
			t.Fatal(err)
		}
		h.restart(t)
		h.st.reflection.deliver(h.cfg, 1)
		if h.posts.Load() != 0 {
			t.Fatalf("%+v was sent", p)
		}
		if _, err := os.Stat(reflectReportPath(h.cfg)); !os.IsNotExist(err) {
			t.Fatal("it stays on disk")
		}
	}
	rep := reflectReport{RunID: boardRunID, Token: reflectToken, Output: "x"}
	write(reflectPending{TenantID: boardTenant, MemberUID: "member-1", StartedAt: time.Now().Add(-reflectReportWindow - time.Minute), Report: rep})
	write(reflectPending{TenantID: boardTenant, MemberUID: "somebody-else", StartedAt: time.Now(), Report: rep})
}

func TestARunTheAppWasClosedOnIsReportedAtTheNextStart(t *testing.T) {
	h := newReflectHarness(t, "sleep 30")
	h.start(t, nil)
	soon(t, "it never started", func() bool { return h.read("stdin") != "" })
	h.st.reflection.close()
	if h.posts.Load() != 0 {
		t.Fatal("a closing runner posted")
	}
	h.restart(t)
	h.st.reflection.deliver(h.cfg, 1)
	if got := h.report(t); got.Error != reflectInterrupted {
		t.Fatalf("report = %+v", got)
	}
}

func TestAReflectionIsRefusedWithoutEchoingItsToken(t *testing.T) {
	h := newReflectHarness(t, reflectOK)
	prompts := map[string]string{
		"relative": "read @notes.txt", "absolute": "@/etc/hosts", "home": "@~/x", "parent": "@../x", "quoted": `@"a b"`,
		"fullwidth": "\uff20/etc/hosts", "small": "\ufe6b/etc/hosts", "newline": "a\n@/etc/hosts", "address": "a@b.c",
		"a command": "/init", "spaced command": " \n/init", "a shell line": "!ls", "a memory line": "# remember", "empty": " ", "nul": "a\x00b",
	}
	for name, change := range map[string]func(map[string]any){
		"another tenant": func(m map[string]any) { m["tenant_id"] = boardRunID },
		"another engine": func(m map[string]any) { m["engine"] = "cursor_cli" },
		"no prompt":      func(m map[string]any) { m["prompt"] = "" },
		"no timeout":     func(m map[string]any) { m["timeout_ms"] = 0 },
		"a flag":         func(m map[string]any) { m["model"] = "--help" },
		"a short token":  func(m map[string]any) { m["token"] = "x" },
		"a bad run id":   func(m map[string]any) { m["run_id"] = "../x" },
	} {
		status, body := h.start(t, change)
		if status != http.StatusBadRequest && status != http.StatusNotFound {
			t.Fatalf("%s: %d %s", name, status, body)
		}
		if strings.Contains(body, reflectToken) {
			t.Fatalf("%s: the token came back", name)
		}
	}
	for name, prompt := range prompts {
		if status, body := h.start(t, func(m map[string]any) { m["prompt"] = prompt }); status != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, status, body)
		}
	}
	if status, _ := h.start(t, nil); status != http.StatusOK {
		t.Fatal("a refusal left the runner busy")
	}
}

func TestADirectoryUnderAProjectsInstructionsIsNotUsed(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", filepath.Join(tmp, "in"))
	_ = os.Mkdir(filepath.Join(tmp, "in"), 0o755)
	if _, err := newReflectDir(); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(tmp, "CLAUDE.md"), []byte("x"), 0o644)
	if _, err := newReflectDir(); err == nil {
		t.Fatal("a CLAUDE.md above the session was accepted")
	}
}

// The cloud missed the answer, the report went through and the app restarted.
func TestARunWhoseReportWasDeliveredIsNotRunAgainAfterARestart(t *testing.T) {
	h := newReflectHarness(t, reflectOK)
	h.start(t, nil)
	h.report(t)
	soon(t, "the report stays", func() bool { _, err := os.Stat(reflectReportPath(h.cfg)); return os.IsNotExist(err) })
	h.restart(t)
	if status, body := h.start(t, nil); status != http.StatusOK {
		t.Fatalf("start = %d %s", status, body)
	}
	time.Sleep(300 * time.Millisecond)
	if h.runs() != 1 || len(h.reports) != 0 {
		t.Fatalf("%d runs, %d more reports", h.runs(), len(h.reports))
	}
	info, err := os.Stat(reflectRunsPath(h.cfg))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("runs file: %v %v", info, err)
	}
}

func TestOnlyTheLastRunsAreRemembered(t *testing.T) {
	h := newReflectHarness(t, reflectOK)
	old := make([]string, reflectRunsKept)
	for i := range old {
		old[i] = fmt.Sprintf("run-%d", i)
	}
	if err := saveRuns(h.cfg, old); err != nil {
		t.Fatal(err)
	}
	h.restart(t)
	h.start(t, nil)
	h.report(t)
	if got := loadRuns(h.cfg); len(got) != reflectRunsKept || got[0] != "run-1" || got[len(got)-1] != boardRunID {
		t.Fatalf("runs = %v", got)
	}
}

func TestARunThatCannotBeRememberedIsNotTaken(t *testing.T) {
	h := newReflectHarness(t, reflectOK)
	if err := os.MkdirAll(filepath.Join(reflectRunsPath(h.cfg), "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if status, body := h.start(t, nil); status != http.StatusConflict || !strings.Contains(body, codeNotReady) {
		t.Fatalf("start = %d %s", status, body)
	}
	if h.runs() != 0 {
		t.Fatal("it ran")
	}
}

func TestTheReportSaysWhetherThePersonAccepted(t *testing.T) {
	st := newState()
	st.setPreflight([]byte(`{"ready":true}`))
	for _, accepted := range []bool{false, true, false} {
		st.reflection.setAccepted(accepted)
		raw, e := newRunnerServer(config{}, st).preflightReport()
		if e != nil || !strings.Contains(string(raw), fmt.Sprintf(`"reflection_accepted":%t`, accepted)) || !strings.Contains(string(raw), `"reflection":true`) {
			t.Fatalf("report = %s %v", raw, e)
		}
	}
}
