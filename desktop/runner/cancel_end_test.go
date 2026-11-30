//go:build unix

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func post(t *testing.T, srv *httptest.Server, path, body string) *http.Response {
	t.Helper()
	res, err := srv.Client().Post(srv.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

func cancelCall(t *testing.T, srv *httptest.Server, id string) (out cancelResponse) {
	t.Helper()
	if err := json.NewDecoder(post(t, srv, "/cancel", `{"id":"`+id+`"}`).Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// leavingClaude ends on SIGTERM and leaves a child that does not, with none of
// its pipes.
func leavingClaude(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\n(trap '' TERM; exec sleep 300) >/dev/null 2>&1 </dev/null &\necho grandchild:$!\nsleep 300 &\nwait\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestACancelIsAnsweredWhenNothingOfTheCallIsLeft(t *testing.T) {
	for name, claude := range map[string]func(*testing.T) string{"ignores SIGTERM": stubbornClaude, "leaves a child": leavingClaude} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(newRunnerServer(config{claudeBin: claude(t), gitBin: "/usr/bin/git", workspaceDir: emptyWorkspace(t)}, newState()).handler())
			t.Cleanup(srv.Close)
			child, _ := awaitGrandchild(t, frames(post(t, srv, "/claude.run", `{"id":"a","workspace":"repo","prompt":"go"}`)), 15*time.Second)
			out := cancelCall(t, srv, "a")
			if !out.Cancelled || !out.Ended || out.Stopping {
				t.Fatalf("answered %+v", out)
			}
			if alive(child) {
				t.Fatal("the cancel was answered while a process of the call was running")
			}
			if again := cancelCall(t, srv, "a"); again.Cancelled || !again.Ended {
				t.Fatalf("a call that ended is answered %+v", again)
			}
		})
	}
}

func TestARunWaitsForTheOneBeingStoppedInItsWorkspace(t *testing.T) {
	srv := httptest.NewServer(newRunnerServer(config{claudeBin: stubbornClaude(t), gitBin: "/usr/bin/git", workspaceDir: emptyWorkspace(t)}, newState()).handler())
	t.Cleanup(srv.Close)
	first, _ := awaitGrandchild(t, frames(post(t, srv, "/claude.run", `{"id":"a","workspace":"repo","prompt":"go"}`)), 15*time.Second)
	// One nobody stopped shares it.
	beside, _ := awaitGrandchild(t, frames(post(t, srv, "/claude.run", `{"id":"c","workspace":"repo","prompt":"go"}`)), 15*time.Second)
	if !alive(first) || !alive(beside) {
		t.Fatal("two runs that go on do not wait for each other")
	}
	go func() {
		res, err := srv.Client().Post(srv.URL+"/cancel", "application/json", strings.NewReader(`{"id":"a"}`))
		if err == nil {
			_ = res.Body.Close()
		}
	}()
	time.Sleep(300 * time.Millisecond)
	second, _ := awaitGrandchild(t, frames(post(t, srv, "/claude.run", `{"id":"b","workspace":"repo","prompt":"go"}`)), 25*time.Second)
	if alive(first) {
		t.Fatal("two CLIs wrote in one workspace")
	}
	cancelCall(t, srv, "b")
	cancelCall(t, srv, "c")
	awaitGone(t, second, time.Second)
	awaitGone(t, beside, time.Second)
}

func TestTheRunnerAfterACrashEndsTheSessionsItLeft(t *testing.T) {
	dir := t.TempDir()
	reg := newRunRegistry(dir, defaultRunBufferBytes, runRetention)
	start := func() (int, func()) {
		cmd := exec.Command("sleep", "300")
		prepareProcessGroup(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = cmd.Wait() }()
		return cmd.Process.Pid, func() { _ = cmd.Process.Kill() }
	}
	left, _ := start()
	reg.recordCLI(left)
	other, kill := start()
	defer kill()
	ended := reg.recordCLI(other)
	ended()
	// A record whose pid is another process by now.
	raw, _ := json.Marshal(cliRecord{PID: other, Started: "Thu Jan  1 00:00:00 1970"})
	if err := os.WriteFile(filepath.Join(dir, cliRecordsDir, strconv.Itoa(other)+".json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	newRunRegistry(dir, defaultRunBufferBytes, runRetention)
	if alive(left) {
		t.Fatal("a session the crashed runner left still writes")
	}
	if !alive(other) {
		t.Fatal("a process that is not a session was ended")
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, cliRecordsDir)); len(entries) != 0 {
		t.Fatalf("%d records were left", len(entries))
	}
}
