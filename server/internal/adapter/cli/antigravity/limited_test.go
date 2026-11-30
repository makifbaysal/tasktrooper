package antigravity

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

func TestALimitedRunIsNeverApprovedUnasked(t *testing.T) {
	ex, workDir := newTestExecutor(t, Config{}, "success.jsonl")
	req := taskExecution(workDir)
	req.Files = domain.FilesNone
	req.History = []domain.Message{{Role: domain.RoleUser, Content: "see @notes.txt"}}

	_, err := ex.Execute(context.Background(), req)
	require.NoError(t, err)

	argv := readArgv(t, workDir)
	assert.Subset(t, argv, []string{"--sandbox", "--disable-slash-commands"})
	assert.NotContains(t, argv, "--dangerously-skip-permissions")
	assert.Equal(t, "see @⁠notes.txt", argv[indexOf(t, argv, "-p")+1])

	req.Files = domain.FilesUnrestricted
	_, err = ex.Execute(context.Background(), req)
	require.NoError(t, err)
	argv = readArgv(t, workDir)
	assert.Contains(t, argv, "--dangerously-skip-permissions")
	assert.Equal(t, "see @notes.txt", argv[indexOf(t, argv, "-p")+1])
}
