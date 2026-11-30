package main

import "strings"

// A claude.run whose tool policy names no native tool answers a prompt that may
// hold other people's text, so it reaches nothing of this computer: see
// claudeArgs for the flags and spawnClaude for the directory and environment.

// noToolArgs loads no setting source, so nothing a directory holds runs, and
// denies the file tools by path: the CLI attaches the files a prompt names
// without calling a tool, and only a path rule stops that.
var noToolArgs = []string{
	"--setting-sources", "",
	"--disable-slash-commands",
	"--strict-mcp-config",
	"--disallowedTools", "AskUserQuestion,Read(//**),Read(~/**),Read(**)",
}

func namesNoNativeTool(tools []string) bool {
	for _, tool := range tools {
		if !strings.HasPrefix(tool, mcpToolPrefix) {
			return false
		}
	}
	return len(tools) > 0
}

// hasNoNativeTool is namesNoNativeTool read back from the argv it produced.
func hasNoNativeTool(args []string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--tools" {
			return args[i+1] == ""
		}
	}
	return false
}

// claudePrompt is the prompt with its @ made inert unless the run may read
// anything anyway: the CLI attaches a file a prompt names without asking for
// the permission the same file read by a tool would need.
func claudePrompt(p claudeRunParams) string {
	if p.PermissionMode == "bypassPermissions" && !namesNoNativeTool(p.Tools) {
		return p.Prompt
	}
	return neutralizeMentions(p.Prompt)
}

// neutralizeMentions is the server's core.NeutralizeMentions: an invisible
// character behind every @ that does not follow an ASCII letter or digit.
func neutralizeMentions(text string) string {
	if !strings.Contains(text, "@") {
		return text
	}
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		b.WriteByte(text[i])
		if text[i] == '@' && (i == 0 || !asciiAlnum(text[i-1])) {
			b.WriteString("⁠")
		}
	}
	return b.String()
}

func asciiAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// noToolEnvNames and noToolEnvPrefixes are what such a session needs to start,
// find its sign-in and reach its API.
var (
	noToolEnvNames = map[string]bool{
		"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SHELL": true, "TERM": true,
		"TMPDIR": true, "TMP": true, "TEMP": true, "LANG": true, "TZ": true,
		"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true,
		"SSL_CERT_FILE": true, "SSL_CERT_DIR": true, "NODE_EXTRA_CA_CERTS": true,
		"XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true, "XDG_CACHE_HOME": true, "XDG_STATE_HOME": true,
		"USERPROFILE": true, "HOMEDRIVE": true, "HOMEPATH": true, "APPDATA": true, "LOCALAPPDATA": true,
		"PROGRAMDATA": true, "PROGRAMFILES": true, "PROGRAMFILES(X86)": true, "SYSTEMROOT": true,
		"SYSTEMDRIVE": true, "WINDIR": true, "COMSPEC": true, "PATHEXT": true, "USERNAME": true, "OS": true,
	}
	noToolEnvPrefixes = []string{"LC_", "CLAUDE_", "ANTHROPIC_", "AWS_", "GOOGLE_", "CLOUD_ML_", "VERTEX_"}
)

func noToolEnv() []string {
	var out []string
	for _, entry := range agentEnv([]string{noGitHubLoginVar + "=1"}) {
		name, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(name)
		keep := noToolEnvNames[upper] || name == agentRunVar
		for _, prefix := range noToolEnvPrefixes {
			keep = keep || strings.HasPrefix(upper, prefix)
		}
		if keep {
			out = append(out, entry)
		}
	}
	return append(out, "CLAUDE_CODE_DISABLE_ATTACHMENTS=1")
}
