package board

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/platform/childenv"
)

func TestOnlyTheReleaseEngineerKeepsTheGitHubLogin(t *testing.T) {
	pins := map[string]string{"GOTOOLCHAIN": "go1.25"}
	for _, slug := range []string{"qa-agent", "backend-developer", "product-manager", ""} {
		got := withoutGitHubLogin(domain.Agent{CatalogSlug: slug}, pins)
		assert.Equal(t, "1", got[childenv.NoGitHubLoginVar], slug)
		assert.Equal(t, "go1.25", got["GOTOOLCHAIN"], slug)
	}
	assert.Equal(t, pins, withoutGitHubLogin(domain.Agent{CatalogSlug: "release-engineer"}, pins))
	assert.NotContains(t, pins, childenv.NoGitHubLoginVar, "the detected pins are not modified")
	// A remote run carries it in its env, where only allowlisted names travel.
	assert.True(t, domain.SessionEnvAllowed(childenv.NoGitHubLoginVar))
}
