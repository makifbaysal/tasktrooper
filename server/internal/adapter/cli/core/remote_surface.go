package core

import (
	"context"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// RemoteSurface rides a remote CLI run's `mcp` block to the member's runner,
// which hands it to the run's local tool surface (desktop/runner/CLAUDE.md,
// "The local tool surface"): the run's tool policy, so the computer's own
// tools obey it as this server's do, and the code index its index-backed
// tools search. A runner without a surface ignores both.
type RemoteSurface struct {
	ToolPolicy *domain.ToolPolicy `json:"tool_policy,omitempty"`
	Index      *SurfaceIndex      `json:"index,omitempty"`
}

// SurfaceIndex names the run's repository and checked-out branch, as
// agent.run's index does.
type SurfaceIndex struct {
	RepoKey string `json:"repo_key"`
	Branch  string `json:"branch,omitempty"`
}

func RemoteSurfaceFor(ctx context.Context, policy domain.ToolPolicy, branch string) RemoteSurface {
	var surface RemoteSurface
	if !policy.IsZero() {
		surface.ToolPolicy = &policy
	}
	if repo := registry.RepositoryIDFromContext(ctx); repo != uuid.Nil {
		if branch == "" {
			branch = registry.BranchFromContext(ctx)
		}
		surface.Index = &SurfaceIndex{RepoKey: repo.String(), Branch: branch}
	}
	return surface
}
