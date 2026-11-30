package port

import (
	"time"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// LocalRunResult is what the computer reports when a run ends.
type LocalRunResult struct {
	Status           string                 `json:"status"`
	Summary          string                 `json:"summary"`
	ToolCalls        int                    `json:"tool_calls"`
	ToolErrors       int                    `json:"tool_errors"`
	ErrorPattern     string                 `json:"error_pattern"`
	LLMCalls         int                    `json:"llm_calls"`
	PromptTokens     int64                  `json:"prompt_tokens"`
	CompletionTokens int64                  `json:"completion_tokens"`
	CacheReadTokens  int64                  `json:"cache_read_tokens"`
	CacheWriteTokens int64                  `json:"cache_write_tokens"`
	CLISessionID     string                 `json:"cli_session_id"`
	CLIProvider      domain.LLMProviderType `json:"cli_provider"`
	// WorkspacePath is the key of the checkout the run worked in, for the
	// next round to find its session by.
	WorkspacePath string `json:"workspace_path"`
	// QuotaResumeAt is set on a run that parked on a spent usage limit.
	QuotaResumeAt *time.Time `json:"quota_resume_at,omitempty"`
}
