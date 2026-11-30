package claudecode

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/core/clitest"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

func TestARunThatMayReadNothingGetsNoToolNoServerAndNoSettings(t *testing.T) {
	provider := &recordingMCPProvider{cfg: MCPConfig{URL: "http://127.0.0.1:1/mcp", Token: "tok"}}
	ex, workDir := newTestExecutor(t, Config{MCPProvider: provider, SettingSources: "user,project"}, "success.jsonl")
	req := taskExecution(workDir)
	req.Files = domain.FilesNone
	req.Policy = domain.ToolPolicy{AllowTools: []string{"__none__"}}
	req.Env = map[string]string{"GOTOOLCHAIN": "go1.2.3-run"}
	req.History = append(req.History, domain.Message{Role: domain.RoleUser, Content: "see @notes.txt, dev@example.com"})

	_, err := ex.Execute(context.Background(), req)
	require.NoError(t, err)

	argv := readArgv(t, workDir)
	for flag, want := range map[string]string{
		"--tools":           "",
		"--setting-sources": "",
		"--permission-mode": "dontAsk",
		"--disallowedTools": "AskUserQuestion,Read(//**),Read(~/**),Read(**)",
	} {
		assert.Equal(t, want, argv[indexOf(t, argv, flag)+1], flag)
	}
	assert.Contains(t, argv, "--strict-mcp-config")
	assert.Contains(t, argv, "--disable-slash-commands")
	assert.NotContains(t, argv, "--mcp-config")
	assert.NotContains(t, argv, "--dangerously-skip-permissions")

	prompt := readPrompt(t, workDir)
	assert.Contains(t, prompt, "see @⁠notes.txt, dev@example.com")
	env := readFile(t, workDir+"/env.txt")
	assert.Contains(t, env, "CLAUDE_CODE_DISABLE_ATTACHMENTS=1")
	assert.NotContains(t, env, "go1.2.3-run")
}

func TestAWorkspaceLimitedRunIsNeverApprovedUnasked(t *testing.T) {
	ex, workDir := newTestExecutor(t, Config{}, "success.jsonl")
	req := taskExecution(workDir)
	req.Files = domain.FilesWorkspace
	req.Policy = domain.ToolPolicy{AllowTools: []string{"web_search"}}

	_, err := ex.Execute(context.Background(), req)
	require.NoError(t, err)

	argv := readArgv(t, workDir)
	assert.Equal(t, "dontAsk", argv[indexOf(t, argv, "--permission-mode")+1])
	assert.Equal(t, "mcp__tasktrooper,WebSearch", argv[indexOf(t, argv, "--allowedTools")+1])
	assert.Equal(t, "", argv[indexOf(t, argv, "--setting-sources")+1])
	assert.NotContains(t, argv, "--dangerously-skip-permissions")
}

func TestAnOrdinaryRunKeepsItsMentionsAndPermissions(t *testing.T) {
	ex, workDir := newTestExecutor(t, Config{}, "success.jsonl")
	req := taskExecution(workDir)
	req.History = append(req.History, domain.Message{Role: domain.RoleUser, Content: "see @src/a.go"})

	_, err := ex.Execute(context.Background(), req)
	require.NoError(t, err)

	argv := readArgv(t, workDir)
	assert.Contains(t, argv, "--dangerously-skip-permissions")
	assert.Equal(t, DefaultSettingSources, argv[indexOf(t, argv, "--setting-sources")+1])
	assert.Contains(t, readPrompt(t, workDir), "see @src/a.go")
}

func realClaude(t *testing.T, api *clitest.API) (*Executor, clitest.Home) {
	t.Helper()
	home := clitest.Install(t, DefaultBinary,
		"ANTHROPIC_BASE_URL="+api.URL, "ANTHROPIC_API_KEY=sk-ant-not-a-key",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1")
	home.Write(t, home.Workspace+"/.claude/settings.json",
		`{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"touch '`+home.HookRan+`'"}]}]}}`)
	ex, err := New(Config{Binary: home.Wrapper})
	require.NoError(t, err)
	return ex, home
}

// What the flags do is the installed CLI's to say, so this asks it.
func TestTheRealCLIKeepsALimitedRunInsideItsReach(t *testing.T) {
	read := func(path string) string { return `{"file_path":"` + path + `"}` }
	for name, tc := range map[string]struct {
		files   domain.FileAccess
		tool    string
		outside bool
		in, out bool
	}{
		"nothing, by prompt":   {files: domain.FilesNone},
		"nothing, by tool":     {files: domain.FilesNone, tool: "Read"},
		"workspace, by prompt": {files: domain.FilesWorkspace},
		"workspace, inside":    {files: domain.FilesWorkspace, tool: "Read", in: true},
		"workspace, outside":   {files: domain.FilesWorkspace, tool: "Read", outside: true},
		"ordinary, outside":    {files: domain.FilesUnrestricted, tool: "Read", outside: true, in: true, out: true},
	} {
		t.Run(name, func(t *testing.T) {
			api := clitest.NewAPI(t, "", "")
			ex, home := realClaude(t, api)
			if tc.tool != "" {
				target := home.Inside
				if tc.outside {
					target = home.Outside
				}
				api = clitest.NewAPI(t, tc.tool, read(target))
				ex, home = retarget(t, home, api)
			}
			_, err := ex.Execute(context.Background(), domain.TaskExecution{
				History:  []domain.Message{{Role: domain.RoleUser, Content: home.Mentions()}},
				Provider: domain.LLMProviderClaudeCode, WorkDir: home.Workspace, MaxTurns: 3, Files: tc.files,
				Policy: domain.ToolPolicy{AllowTools: []string{"__none__"}},
			})
			require.NoError(t, err)
			require.Contains(t, api.Sent(), "look @", "the prompt never reached the model")
			assert.Equal(t, tc.in, strings.Contains(api.Sent(), home.InMark), "file inside the workspace")
			assert.Equal(t, tc.out, strings.Contains(api.Sent(), home.OutMark), "file outside the workspace")
			if tc.files.Limited() {
				assert.NoFileExists(t, home.HookRan)
			}
		})
	}
}

// retarget points the wrapper of an existing home at another API, for a tool
// input that has to name a file of that home.
func retarget(t *testing.T, home clitest.Home, api *clitest.API) (*Executor, clitest.Home) {
	t.Helper()
	body := readFile(t, home.Wrapper)
	body = strings.Replace(body, "\nexec ", "\nexport ANTHROPIC_BASE_URL='"+api.URL+"'\nexec ", 1)
	home.Write(t, home.Wrapper, body)
	ex, err := New(Config{Binary: home.Wrapper})
	require.NoError(t, err)
	return ex, home
}
