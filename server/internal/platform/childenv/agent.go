package childenv

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// AgentRunVar marks everything an agent run or a local preview starts. A
// TaskTrooper server that finds it in its own environment is the app under
// test, so it must not act on the person's real accounts.
const AgentRunVar = "TASKTROOPER_AGENT_RUN"

// NoGitHubLoginVar asks Agent to hide the person's GitHub login. It carries the
// TT_ prefix because that is the family a run's env may use on the way to
// another computer's runner.
const NoGitHubLoginVar = "TT_NO_GITHUB_LOGIN"

// hiddenGitHubConfig cannot exist: its parent is the null device. gh prints the
// path when it fails, so the name is the explanation.
const hiddenGitHubConfig = "/dev/null/tasktrooper-agent-runs-have-no-github-login"

// gitHubLoginVars hold a token gh uses, or say where its login lives.
var gitHubLoginVars = []string{
	"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GH_CONFIG_DIR",
}

// UnderAgentRun reports whether this process was started by an agent run or a
// local preview.
func UnderAgentRun() bool { return os.Getenv(AgentRunVar) != "" }

// Agent finishes the environment of a process an agent run or a preview starts:
// it always carries AgentRunVar, and when env asks for it (NoGitHubLoginVar)
// the GitHub CLI finds no login. git keeps reading private repositories: where
// the person's git signs in through gh, the appended helper runs gh with its
// own config again, and a git credential creates no repository by itself.
func Agent(env []string) []string {
	hide := value(env, NoGitHubLoginVar) == "1"
	out := make([]string, 0, len(env)+6)
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if hide && isGitHubLoginVar(name) {
			continue
		}
		out = append(out, entry)
	}
	out = append(out, AgentRunVar+"=1")
	if !hide {
		return out
	}
	n, err := strconv.Atoi(value(env, "GIT_CONFIG_COUNT"))
	if err != nil || n < 0 {
		n = 0
	}
	return append(out,
		"GH_CONFIG_DIR="+hiddenGitHubConfig,
		fmt.Sprintf("GIT_CONFIG_COUNT=%d", n+1),
		fmt.Sprintf("GIT_CONFIG_KEY_%d=credential.https://github.com.helper", n),
		fmt.Sprintf("GIT_CONFIG_VALUE_%d=!env -u GH_CONFIG_DIR gh auth git-credential", n),
	)
}

// AgentWithoutGitHub is Agent with the GitHub login always hidden: what a
// preview or a verify stage needs, whoever asked for it.
func AgentWithoutGitHub(env []string) []string {
	return Agent(append(append([]string(nil), env...), NoGitHubLoginVar+"=1"))
}

func isGitHubLoginVar(name string) bool {
	for _, login := range gitHubLoginVars {
		if name == login || runtime.GOOS == "windows" && strings.EqualFold(name, login) {
			return true
		}
	}
	return false
}

// value is the last occurrence, the one os/exec hands the child.
func value(env []string, name string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if got, val, ok := strings.Cut(env[i], "="); ok && got == name {
			return val
		}
	}
	return ""
}
