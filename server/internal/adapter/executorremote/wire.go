package executorremote

import (
	"encoding/json"
	"fmt"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// The executor's wire, as server/.ai/executor.md (OSS) defines it. The
// runner forwards both calls unchanged; the transport adds its own call id
// as `id`, which the executor echoes on every frame.

type agentRunParams struct {
	RunID     string           `json:"run_id"`
	Kind      string           `json:"kind"`
	Agent     agentSpec        `json:"agent"`
	Prompt    string           `json:"prompt,omitempty"`
	Messages  []domain.Message `json:"messages,omitempty"`
	Workspace string           `json:"workspace,omitempty"`
	MCP       *mcpEndpoint     `json:"mcp,omitempty"`
	Index     *indexSpec       `json:"index,omitempty"`
	// Env is the run's session environment (the repository's version pins);
	// the executor hands it to the processes the run starts.
	Env       map[string]string `json:"env,omitempty"`
	TimeoutMS int64             `json:"timeout_ms,omitempty"`
}

type agentSpec struct {
	Name         string            `json:"name"`
	SystemPrompt string            `json:"system_prompt"`
	ProviderID   string            `json:"provider_id"`
	Model        string            `json:"model"`
	ToolPolicy   domain.ToolPolicy `json:"tool_policy"`
	MaxTurns     int               `json:"max_turns"`
	Effort       string            `json:"effort,omitempty"`
}

type mcpEndpoint struct {
	URL        string `json:"url"`
	Token      string `json:"token"`
	ServerName string `json:"server_name"`
}

// indexSpec names the code index for the executor's own context injection:
// repo_key is this server's repository id (stable across renames and the same
// for every member), branch the checkout's branch.
type indexSpec struct {
	RepoKey string `json:"repo_key"`
	Branch  string `json:"branch,omitempty"`
}

type usageTotals struct {
	LLMCalls         int64 `json:"llm_calls"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
}

func (u usageTotals) domain() domain.Usage {
	return domain.Usage{
		PromptTokens:     int(u.PromptTokens),
		CompletionTokens: int(u.CompletionTokens),
		TotalTokens:      int(u.TotalTokens),
		CacheReadTokens:  int(u.CacheReadTokens),
		CacheWriteTokens: int(u.CacheWriteTokens),
	}
}

type runSummary struct {
	Usage      usageTotals    `json:"usage"`
	ToolUsage  []string       `json:"tool_usage"`
	ToolCounts map[string]int `json:"tool_counts,omitempty"`
	ToolErrors map[string]int `json:"tool_errors,omitempty"`
	DurationMS int64          `json:"duration_ms"`
}

type runResult struct {
	FinalText string `json:"final_text"`
	runSummary
	StopReason    string                       `json:"stop_reason,omitempty"`
	Clarification *domain.ClarificationRequest `json:"clarification,omitempty"`
	ResourceBlock *domain.ResourceBlock        `json:"resource_block,omitempty"`
}

type runFailure struct {
	Code         string      `json:"code"`
	Message      string      `json:"message"`
	Run          *runSummary `json:"run,omitempty"`
	Partial      string      `json:"partial,omitempty"`
	RetryAfterMS int64       `json:"retry_after_ms,omitempty"`
}

func decodeResult(raw json.RawMessage) (runResult, error) {
	var result runResult
	if len(raw) == 0 {
		return result, fmt.Errorf("the member's computer finished the agent run without a result")
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return result, fmt.Errorf("the member's computer answered the agent run with a result that is not one: %w", err)
	}
	return result, nil
}

// Frame payloads: the `payload` of an `event` frame, told apart by kind.

type eventHead struct {
	Kind string `json:"kind"`
}

type stepEvent struct {
	Step string          `json:"step"`
	Data json.RawMessage `json:"data"`
}

type toolCallEvent struct {
	CallID string `json:"call_id"`
	Name   string `json:"name"`
	Source string `json:"source"`
}

type toolResultEvent struct {
	CallID  string `json:"call_id"`
	Name    string `json:"name"`
	Source  string `json:"source"`
	IsError bool   `json:"is_error"`
}

type textEvent struct {
	Delta        string `json:"delta"`
	SegmentBreak bool   `json:"segment_break"`
}

type usageEvent struct {
	ProviderID string `json:"provider_id"`
	Model      string `json:"model"`
	domain.Usage
}

const (
	eventStep       = "step"
	eventToolCall   = "tool_call"
	eventToolResult = "tool_result"
	eventText       = "text"
	eventUsage      = "usage"

	sourceRemote = "remote"
)
