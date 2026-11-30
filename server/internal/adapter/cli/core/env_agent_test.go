package core

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/platform/childenv"
)

// Both environments a CLI can get must carry the marker, and hide the GitHub
// login exactly when the run asked for it.
func TestChildEnvMarksTheRunAndHidesTheGitHubLogin(t *testing.T) {
	hidden := registry.ContextWithSessionEnv(context.Background(), map[string]string{childenv.NoGitHubLoginVar: "1"})
	isHidden := func(e string) bool { return strings.HasPrefix(e, "GH_CONFIG_DIR=/dev/null/") }
	for _, full := range []bool{true, false} {
		env := ChildEnv(hidden, full, nil)
		if !slices.Contains(env, childenv.AgentRunVar+"=1") || !slices.ContainsFunc(env, isHidden) {
			t.Errorf("full=%v: marker or hidden login missing: %v", full, env)
		}
		if slices.ContainsFunc(ChildEnv(context.Background(), full, nil), isHidden) {
			t.Errorf("full=%v: the login was hidden without being asked", full)
		}
	}
}
