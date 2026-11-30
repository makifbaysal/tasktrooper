package opencode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/core/clitest"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

func TestALimitedRunBringsAnAgentThatMayDoNothingElse(t *testing.T) {
	ex, workDir := newTestExecutor(t, Config{MCP: MCPConfig{URL: "http://127.0.0.1:1/mcp", Token: "tok"}}, "success.jsonl")
	req := taskExecution(workDir)
	req.Files = domain.FilesNone
	req.History = append(req.History, domain.Message{Role: domain.RoleUser, Content: strings.Repeat("long ", 400_000)})

	_, err := ex.Execute(context.Background(), req)
	require.NoError(t, err)

	assert.Equal(t, []string{"run", "--format", "json", "--agent", limitedAgent}, readArgv(t, workDir))
	var cfg map[string]any
	for _, line := range strings.Split(readFile(t, workDir+"/env.txt"), "\n") {
		if body, ok := strings.CutPrefix(line, "OPENCODE_CONFIG_CONTENT="); ok {
			require.NoError(t, json.Unmarshal([]byte(body), &cfg))
		}
	}
	deny := map[string]any{"*": "deny"}
	assert.Equal(t, map[string]any{
		"permission": deny,
		"agent":      map[string]any{limitedAgent: map[string]any{"mode": "primary", "permission": deny}},
	}, cfg, "no tool, and no MCP server either")
}

// What the rules do is the installed CLI's to say, so this asks it. The
// person's own configuration allows everything to its agents.
func TestTheRealCLIKeepsALimitedRunInsideItsReach(t *testing.T) {
	for name, tc := range map[string]struct {
		files   domain.FileAccess
		tool    string
		outside bool
		in, out bool
	}{
		"nothing, inside":    {files: domain.FilesNone, tool: "read"},
		"nothing, shell":     {files: domain.FilesNone, tool: "shell", outside: true},
		"workspace, inside":  {files: domain.FilesWorkspace, tool: "read", in: true},
		"workspace, outside": {files: domain.FilesWorkspace, tool: "read", outside: true},
		"workspace, shell":   {files: domain.FilesWorkspace, tool: "shell", outside: true},
		"ordinary, outside":  {files: domain.FilesUnrestricted, tool: "read", outside: true, out: true},
	} {
		t.Run(name, func(t *testing.T) {
			home := clitest.Install(t, "opencode")
			target := home.Inside
			if tc.outside {
				target = home.Outside
			}
			input := `{"path":"` + target + `"}`
			if tc.tool == "shell" {
				input = `{"command":"cat '` + target + `'"}`
			}
			api := clitest.NewAPI(t, tc.tool, input)
			allow := map[string]any{"mode": "primary", "permission": map[string]string{"*": "allow", "external_directory": "allow"}}
			config, err := json.Marshal(map[string]any{
				"provider": map[string]any{"local": map[string]any{
					"npm":     "@ai-sdk/openai-compatible",
					"options": map[string]any{"baseURL": api.URL + "/v1", "apiKey": "not-a-key"},
					"models":  map[string]any{"m": map[string]any{"name": "m", "tool_call": true}},
				}},
				"agent": map[string]any{"build": allow, "general": allow},
			})
			require.NoError(t, err)
			home.Write(t, home.Dir+"/.config/opencode/opencode.json", string(config))

			ex, err := New(Config{Binary: home.Wrapper})
			require.NoError(t, err)
			_, err = ex.Execute(context.Background(), domain.TaskExecution{
				History:  []domain.Message{{Role: domain.RoleUser, Content: home.Mentions()}},
				Provider: domain.LLMProviderOpencode, Model: "local/m", WorkDir: home.Workspace, Files: tc.files,
			})
			require.NoError(t, err)
			require.Contains(t, api.Sent(), "look @", "the prompt never reached the model")
			assert.Equal(t, tc.in, strings.Contains(api.Sent(), home.InMark), "file inside the workspace")
			assert.Equal(t, tc.out, strings.Contains(api.Sent(), home.OutMark), "file outside the workspace")
		})
	}
}
