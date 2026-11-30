package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"time"
)

// antigravity.run — a headless Antigravity (agy) session, streamed. Params,
// result, MCP-file discipline and process handling are cursor.run's; argv and
// the MCP file are agy's, mirrored from the server's own executor
// (server/internal/adapter/cli/antigravity) and checked against agy 1.2.17:
//
//   - `-p` takes the prompt as its VALUE, so a prompt beginning with `-` is
//     never read as a flag (`agy -p -x --bogusflag` complains about
//     --bogusflag alone).
//   - MCP servers come from `<workspace>/.agents/mcp_config.json`, under
//     `serverUrl` rather than `url`.
//   - `--conversation <id>` resumes.
const antigravityMCPRelPath = ".agents/mcp_config.json"

func writeAntigravityMCP(dir string, m *mcpConfig) (func(), *rpcError) {
	return writeWorkspaceMCP(dir, antigravityMCPRelPath, "serverUrl", m)
}

func (s *runnerServer) prepareAntigravityRun(p cursorRunParams) (preparedCursorRun, *rpcError) {
	if p.Prompt == "" {
		return preparedCursorRun{}, failure(codeBadRequest, "prompt is required")
	}
	if s.cfg.antigravityBin == "" {
		return preparedCursorRun{}, failure(codeNotReady, "this machine has no Antigravity CLI (antigravity_bin was not sent)")
	}
	if _, err := launcherFor(s.cfg.antigravityBin); err != nil {
		return preparedCursorRun{}, failure(codeNotReady, "%v", err)
	}
	dir, err := resolveInWorkspace(s.cfg.workspaceDir, p.Workspace)
	if err != nil {
		return preparedCursorRun{}, failure(codeBadRequest, "workspace: %v", err)
	}
	if info, statErr := os.Stat(dir); statErr != nil || !info.IsDir() {
		return preparedCursorRun{}, failure(codeBadRequest,
			"workspace %q is not a directory on this machine; call workspace.prepare or workspace.ensure first", p.Workspace)
	}
	args := []string{"-p", p.Prompt, "--output-format", "stream-json", "--dangerously-skip-permissions"}
	if p.Model != "" {
		if !cursorModelName.MatchString(p.Model) {
			return preparedCursorRun{}, failure(codeBadRequest, "model %q is not a model name this runner will use", p.Model)
		}
		args = append(args, "--model", p.Model)
	}
	if p.Resume != "" {
		if !cursorSessionID.MatchString(p.Resume) {
			return preparedCursorRun{}, failure(codeBadRequest, "resume %q is not a session id this runner will use", p.Resume)
		}
		args = append(args, "--conversation", p.Resume)
	}
	mcpCfg, mcpErr := checkMCP(p.MCP)
	if mcpErr != nil {
		return preparedCursorRun{}, mcpErr
	}
	env, envErr := checkEnv(p.Env)
	if envErr != nil {
		return preparedCursorRun{}, envErr
	}
	return preparedCursorRun{
		dir:     dir,
		args:    args,
		env:     env,
		mcp:     mcpCfg,
		timeout: time.Duration(p.TimeoutMS) * time.Millisecond,
	}, nil
}

func (s *runnerServer) handleAntigravityRun(w http.ResponseWriter, r *http.Request) {
	body, readErr := readBody(r)
	if readErr != nil {
		writeError(w, readErr)
		return
	}
	var req cursorRunRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, failure(codeBadRequest, "the request body is not the expected object: %v", err))
		return
	}
	prepared, prepErr := s.prepareAntigravityRun(req.cursorRunParams)
	if prepErr != nil {
		writeError(w, prepErr)
		return
	}
	s.serveArgvRun(w, r, body, req, prepared, argvCLI{
		method:   "antigravity.run",
		writeMCP: writeAntigravityMCP,
		spawn: func(ctx context.Context, c *call) (any, *rpcError) {
			return spawnArgvCLI(ctx, c, "Antigravity", c.cfg.antigravityBin, prepared.dir, prepared.args, prepared.env)
		},
	})
}
