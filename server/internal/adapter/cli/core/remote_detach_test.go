package core

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

func TestReleaseUnlessDetachedKeepsTheCredentialOfADetachedRun(t *testing.T) {
	released := 0
	release := func() { released++ }

	var err error
	ReleaseUnlessDetached(release, &err)
	require.Equal(t, 1, released)

	err = errors.New("the build failed")
	ReleaseUnlessDetached(release, &err)
	require.Equal(t, 2, released)

	err = fmt.Errorf("run: %w", domain.ErrRunDetached)
	ReleaseUnlessDetached(release, &err)
	require.Equal(t, 2, released, "the run still calls back with it")
}
