package git

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	githubapi "github.com/makifbaysal/tasktrooper/server/internal/adapter/vcs/github"
	"github.com/makifbaysal/tasktrooper/server/internal/platform/childenv"
)

// ghCalls runs EnsureRepoWithRemote on a fresh folder and returns the gh
// commands it issued. gh itself never runs.
func ghCalls(t *testing.T) (root string, calls [][]string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs /usr/bin/true")
	}
	root = t.TempDir()
	c := NewClient()
	c.observe = func(cmd *exec.Cmd) {
		if filepath.Base(cmd.Args[0]) == "gh" {
			calls = append(calls, cmd.Args)
			// Never reach a real gh, whatever PATH resolved to.
			cmd.Path, cmd.Args, cmd.Err = "/usr/bin/true", []string{"true"}, nil
		}
	}
	if err := c.EnsureRepoWithRemote(context.Background(), root, "app", ""); err != nil {
		t.Fatal(err)
	}
	return root, calls
}

func TestAnAppUnderTestCreatesNoGitHubRepository(t *testing.T) {
	t.Setenv(childenv.AgentRunVar, "1")
	root, calls := ghCalls(t)
	if len(calls) != 0 {
		t.Fatalf("gh was called: %v", calls)
	}
	if !NewClient().HasGit(root) {
		t.Fatal("the folder must still become a local git repository")
	}
}

func TestThePersonsOwnServerStillCreatesTheRepository(t *testing.T) {
	t.Setenv(childenv.AgentRunVar, "")
	_, calls := ghCalls(t)
	if len(calls) != 1 || !slices.Contains(calls[0], "create") {
		t.Fatalf("gh calls = %v, want one repo create", calls)
	}
}

// A connected account's token is the other way to create one, and must not be
// used either.
func TestAnAppUnderTestIgnoresAConnectedToken(t *testing.T) {
	t.Setenv(childenv.AgentRunVar, "1")
	c := tokenClient(testToken)
	// Seeded so the commit needs no /user round-trip.
	c.identityToken = testToken
	c.identity = githubapi.Identity{Login: "tester", ID: 42}
	c.identityAt = time.Now()
	if err := c.EnsureRepoWithRemote(context.Background(), t.TempDir(), "app", ""); err != nil {
		t.Fatal(err)
	}
}
