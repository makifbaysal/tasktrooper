package main

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// The runner's copy of the server's internal/platform/childenv/agent.go; the
// names and values are a contract between the two.
const (
	agentRunVar        = "TASKTROOPER_AGENT_RUN"
	noGitHubLoginVar   = "TT_NO_GITHUB_LOGIN"
	hiddenGitHubConfig = "/dev/null/tasktrooper-agent-runs-have-no-github-login"
)

var gitHubLoginVars = []string{
	"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GH_CONFIG_DIR",
}

// agentEnv is the environment of an agent CLI session: this process's own, the
// run's on top, and agentRunVar so a TaskTrooper under test that the session
// starts knows what it is. When the run asks for it, the GitHub CLI finds no
// login; git signed in through gh keeps working through the appended helper.
func agentEnv(env []string) []string {
	all := append(os.Environ(), env...)
	last := func(name string) string {
		for i := len(all) - 1; i >= 0; i-- {
			if got, val, ok := strings.Cut(all[i], "="); ok && got == name {
				return val
			}
		}
		return ""
	}
	if last(noGitHubLoginVar) != "1" {
		return append(all, agentRunVar+"=1")
	}
	n, err := strconv.Atoi(last("GIT_CONFIG_COUNT"))
	if err != nil || n < 0 {
		n = 0
	}
	out := make([]string, 0, len(all)+6)
	for _, entry := range all {
		name, _, _ := strings.Cut(entry, "=")
		if !isGitHubLoginVar(name) {
			out = append(out, entry)
		}
	}
	return append(out,
		agentRunVar+"=1",
		"GH_CONFIG_DIR="+hiddenGitHubConfig,
		fmt.Sprintf("GIT_CONFIG_COUNT=%d", n+1),
		fmt.Sprintf("GIT_CONFIG_KEY_%d=credential.https://github.com.helper", n),
		fmt.Sprintf("GIT_CONFIG_VALUE_%d=!env -u GH_CONFIG_DIR gh auth git-credential", n),
	)
}

func isGitHubLoginVar(name string) bool {
	for _, login := range gitHubLoginVars {
		if name == login || runtime.GOOS == "windows" && strings.EqualFold(name, login) {
			return true
		}
	}
	return false
}
