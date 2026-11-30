package main

import (
	"slices"
	"strings"
	"testing"
)

func TestAgentEnvMarksTheSessionAndHidesTheGitHubLoginWhenAsked(t *testing.T) {
	t.Setenv("GH_TOKEN", "real-token")
	t.Setenv("GH_CONFIG_DIR", "/home/me/gh")

	plain := agentEnv([]string{"CI=1"})
	if !slices.Contains(plain, agentRunVar+"=1") || !slices.Contains(plain, "GH_TOKEN=real-token") {
		t.Fatalf("a run that did not ask must be marked and keep its login: %v", plain)
	}

	hidden := agentEnv([]string{noGitHubLoginVar + "=1"})
	for _, want := range []string{agentRunVar + "=1", "GH_CONFIG_DIR=" + hiddenGitHubConfig} {
		if !slices.Contains(hidden, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, entry := range hidden {
		if strings.HasPrefix(entry, "GH_TOKEN=") || entry == "GH_CONFIG_DIR=/home/me/gh" {
			t.Errorf("%s reached the session", entry)
		}
	}
}

// The flag arrives from the server as an ordinary run env value.
func TestTheGitHubLoginFlagIsAnAllowedEnvName(t *testing.T) {
	if _, err := checkEnv(map[string]string{noGitHubLoginVar: "1"}); err != nil {
		t.Fatal(err.Message)
	}
}
