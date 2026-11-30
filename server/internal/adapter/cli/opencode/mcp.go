package opencode

import (
	"encoding/json"
	"fmt"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/core"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

const mcpServerName = "tasktrooper"

type MCPConfig = core.MCPConfig

type MCPRun = core.MCPRun

type MCPProvider = core.MCPProvider

// limitedAgent is the agent a limited run names. A permission rule on an agent
// beats the global one and a person's own config may hold such rules, so the
// run brings an agent of its own.
const limitedAgent = "tasktrooper-limited"

func limitedConfig(files domain.FileAccess) map[string]any {
	permission := map[string]string{"*": "deny"}
	switch files {
	case domain.FilesUnrestricted:
		return map[string]any{}
	case domain.FilesWorkspace:
		for _, allowed := range []string{"read", "list", "webfetch", "websearch", mcpServerName + "_*"} {
			permission[allowed] = "allow"
		}
		permission["external_directory"] = "deny"
	}
	return map[string]any{
		"permission": permission,
		"agent":      map[string]any{limitedAgent: map[string]any{"mode": "primary", "permission": permission}},
	}
}

// mcpConfigContentEnv renders the run's MCP server as opencode 1.x's inline
// config env var. Nothing is written into the workspace, so there is no
// cleanup.
func mcpConfigContentEnv(cfg core.MCPConfig, files domain.FileAccess) (string, error) {
	doc := limitedConfig(files)
	if cfg.Set() {
		doc["mcp"] = map[string]any{
			mcpServerName: map[string]any{
				"type":    "remote",
				"url":     cfg.URL,
				"headers": mcpHeaders(cfg),
			},
		}
	}
	return renderConfig(doc)
}

// mcpServersConfigContent is the same server in opencode 2.x's shape. The run
// token is a plain bearer, so OAuth discovery is switched off, and code mode
// is off so the tools stay direct tasktrooper_* tools as they are on 1.x.
func mcpServersConfigContent(cfg core.MCPConfig, files domain.FileAccess) (string, error) {
	doc := limitedConfig(files)
	if cfg.Set() {
		doc["mcp"] = map[string]any{
			"servers": map[string]any{
				mcpServerName: map[string]any{
					"type":     "remote",
					"url":      cfg.URL,
					"headers":  mcpHeaders(cfg),
					"oauth":    false,
					"codemode": false,
				},
			},
		}
	}
	return renderConfig(doc)
}

func renderConfig(doc map[string]any) (string, error) {
	if len(doc) == 0 {
		return "", nil
	}
	body, err := json.Marshal(doc)
	if err != nil {
		return "", fmt.Errorf("render opencode config: %w", err)
	}
	return string(body), nil
}

func mcpHeaders(cfg core.MCPConfig) map[string]string {
	headers := map[string]string{}
	if cfg.Token != "" {
		headers["Authorization"] = "Bearer " + cfg.Token
	}
	return headers
}
