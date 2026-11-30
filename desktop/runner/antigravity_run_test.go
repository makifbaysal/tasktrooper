//go:build !windows

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAntigravityRunNotReadyWithoutTheBinary(t *testing.T) {
	cfg := config{gitBin: "/usr/bin/git", workspaceDir: emptyWorkspace(t)}
	res := request(t, cfg, newState(), http.MethodPost, "/antigravity.run", `{"workspace":"repo","prompt":"go"}`)
	if res.status != http.StatusConflict || res.code() != codeNotReady {
		t.Fatalf("status = %d code = %q, want 409 %s", res.status, res.code(), codeNotReady)
	}
}

func TestAntigravityRunRefusesAModelOrSessionThatIsAFlag(t *testing.T) {
	cfg := config{antigravityBin: "/bin/echo", gitBin: "/usr/bin/git", workspaceDir: emptyWorkspace(t)}
	for _, body := range []string{
		`{"workspace":"repo","prompt":"go","model":"--add-dir"}`,
		`{"workspace":"repo","prompt":"go","resume":"--add-dir"}`,
	} {
		if res := request(t, cfg, newState(), http.MethodPost, "/antigravity.run", body); res.status != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", body, res.status)
		}
	}
}

// The prompt is the value of -p whatever it begins with, the run's MCP server
// is in agy's own file with agy's own key while it runs, and the developer's
// file is back as it was afterwards.
func TestAntigravityRunArgvAndMCPFile(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	script := "#!/bin/sh\n" +
		"for a in \"$@\"; do echo \"arg:$a\"; done\n" +
		"cp " + antigravityMCPRelPath + " \"" + dir + "/seen.json\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	workspace := emptyWorkspace(t)
	mcpPath := filepath.Join(workspace, "repo", antigravityMCPRelPath)
	if err := os.MkdirAll(filepath.Dir(mcpPath), 0o755); err != nil {
		t.Fatal(err)
	}
	const original = `{"mcpServers":{"mine":{"serverUrl":"https://example.com/mcp"}}}`
	if err := os.WriteFile(mcpPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config{antigravityBin: bin, gitBin: "/usr/bin/git", workspaceDir: workspace}
	body := `{"workspace":"repo","prompt":"--looks like a flag","model":"gemini-4-hydrogen-high","resume":"conv-1",` +
		`"mcp":{"url":"` + testMCPURL + `","token":"` + testMCPToken + `","server_name":"tasktrooper"}}`
	res := request(t, cfg, newState(), http.MethodPost, "/antigravity.run", body)
	if res.status != http.StatusOK {
		t.Fatalf("status = %d body=%s", res.status, res.body)
	}

	want := []string{"-p", "--looks like a flag", "--output-format", "stream-json", "--dangerously-skip-permissions",
		"--model", "gemini-4-hydrogen-high", "--conversation", "conv-1"}
	var got []string
	for _, d := range outputData(t, res.body) {
		if len(d) > 4 && d[:4] == "arg:" {
			got = append(got, d[4:])
		}
	}
	if len(got) != len(want) {
		t.Fatalf("argv = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("argv = %q, want %q", got, want)
		}
	}

	seen, err := os.ReadFile(filepath.Join(dir, "seen.json"))
	if err != nil {
		t.Fatalf("agy saw no MCP file: %v", err)
	}
	var doc struct {
		Servers map[string]struct {
			ServerURL string            `json:"serverUrl"`
			Headers   map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(seen, &doc); err != nil {
		t.Fatal(err)
	}
	if s := doc.Servers["tasktrooper"]; s.ServerURL != testMCPURL || s.Headers["Authorization"] != "Bearer "+testMCPToken {
		t.Fatalf("agy did not read the run's server: %+v", doc.Servers)
	}
	if _, kept := doc.Servers["mine"]; !kept {
		t.Fatalf("the developer's own server was dropped: %+v", doc.Servers)
	}
	awaitFileContent(t, mcpPath, original, 5*time.Second)
}
