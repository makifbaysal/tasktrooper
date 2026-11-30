package childenv_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/makifbaysal/tasktrooper/server/internal/platform/childenv"
)

func lookup(env []string, name string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if got, val, ok := strings.Cut(env[i], "="); ok && got == name {
			return val, true
		}
	}
	return "", false
}

func TestAgentAlwaysCarriesTheMarkerAndKeepsTheLoginUnlessAsked(t *testing.T) {
	env := childenv.Agent([]string{"PATH=/bin", "GH_CONFIG_DIR=/home/me/gh"})
	if got, _ := lookup(env, childenv.AgentRunVar); got != "1" {
		t.Fatalf("marker = %q, want 1", got)
	}
	if got, _ := lookup(env, "GH_CONFIG_DIR"); got != "/home/me/gh" {
		t.Fatalf("GH_CONFIG_DIR = %q, the login was hidden without being asked", got)
	}
}

func TestAgentHidesTheGitHubLogin(t *testing.T) {
	env := childenv.AgentWithoutGitHub([]string{
		"PATH=/bin", "GH_TOKEN=t1", "GITHUB_TOKEN=t2", "GH_ENTERPRISE_TOKEN=t3", "GH_CONFIG_DIR=/home/me/gh",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=me",
	})
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN"} {
		if _, ok := lookup(env, name); ok {
			t.Errorf("%s reached the child", name)
		}
	}
	if got, _ := lookup(env, "GH_CONFIG_DIR"); !strings.HasPrefix(got, "/dev/null/") {
		t.Errorf("GH_CONFIG_DIR = %q, want a path that cannot exist", got)
	}
	// The git config the parent already carried stays, the helper goes after it.
	for name, want := range map[string]string{
		"GIT_CONFIG_COUNT": "2",
		"GIT_CONFIG_KEY_0": "user.name",
		"GIT_CONFIG_KEY_1": "credential.https://github.com.helper",
	} {
		if got, _ := lookup(env, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// git's credential helper must see gh without the hidden config, or a person
// who signs git in through gh loses every private clone.
func TestTheCredentialHelperDropsTheHiddenConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	dir := t.TempDir()
	fakeGH(t, dir, `[ -z "$GH_CONFIG_DIR" ] && echo username=me && echo password=secret`)
	cmd := exec.Command("git", "credential", "fill")
	cmd.Env = childenv.AgentWithoutGitHub([]string{
		"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
	})
	cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\n\n")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "password=secret") {
		t.Fatalf("git found no credential: %v (%s)", err, out)
	}
}

func fakeGH(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestWithoutServerKeepsThePersonsEnvironmentAndDropsTheServersOwn(t *testing.T) {
	got := childenv.WithoutServer([]string{
		"PATH=/bin", "SERVER_API_KEY=k", "MCP_SECRETS_KEY=m", "DATABASE_URL=d", "DATA_DIR=/live",
		"PORT=0", "SECRETS_ON_STDIN=1", "SHUTDOWN_ON_STDIN_CLOSE=1", "EMBEDDED_POSTGRES_CACHE_DIR=/c", "MY_VAR=kept",
	})
	if strings.Join(got, " ") != "PATH=/bin MY_VAR=kept" {
		t.Fatalf("got %q", got)
	}
}
