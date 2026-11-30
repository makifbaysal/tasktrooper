package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A board run carried out on this computer reaches the CLI over the local
// channel; its session is marked and finds no login as one that came through
// the tunnel does.
func TestALocalCLIRunIsMarkedAndHasNoGitHubLogin(t *testing.T) {
	t.Setenv("GH_TOKEN", "the-persons-own")
	t.Setenv("GH_CONFIG_DIR", "/home/person/gh")
	cfg, st := localConfig(t)
	cfg.claudeBin = filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\necho \"mark=$TASKTROOPER_AGENT_RUN token=$GH_TOKEN config=$GH_CONFIG_DIR.\"\n"
	if err := os.WriteFile(cfg.claudeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f := newLocalExec(t)
	st.executor.publish(f.proc)
	ch := startLocalChannel(t.Context(), cfg, st, fastLocalTimings)
	t.Cleanup(ch.close)

	f.call("c-env", "claude.run", `{"id":"run-env","workspace":"ws","prompt":"hi","env":{"TT_NO_GITHUB_LOGIN":"1"}}`)
	out := f.answer("c-env").rest(t)
	if want := "mark=1 token= config=" + hiddenGitHubConfig + "."; !strings.Contains(out, want) {
		t.Fatalf("the session's environment was not %q: %s", want, out)
	}
}
