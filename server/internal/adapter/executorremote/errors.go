package executorremote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/application/agent"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

const (
	codeBadRequest        = "bad_request"
	codeBudgetExhausted   = "budget_exhausted"
	codeRateLimited       = "rate_limited"
	codeUpstream          = "upstream"
	codeCancelled         = "cancelled"
	codeTimeout           = "timeout"
	codeUnsupportedMethod = "unsupported_method"
	codeNotImplemented    = "not_implemented"
)

// errExecutorMissing is a computer whose runner predates the local executor,
// or has none running: it answers agent.run/llm.complete with
// unsupported_method or not_implemented.
var errExecutorMissing = errors.New("the TaskTrooper app on the member's computer cannot run API-key agents yet; update it and make sure its provider keys are entered")

// callError turns a failed agent.run into the error the board runner and the
// session service already know how to handle, so a run on a member's
// computer fails, parks and reports exactly as an in-process run would.
func (e *Executor) callError(runCtx, parent context.Context, member string, params agentRunParams, state *runState, err error) error {
	if block, ok := domain.RunnerBlockOf(err); ok {
		return block
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	var failure port.RunnerFailure
	if errors.As(err, &failure) {
		return e.failureError(params, state, failure)
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("the agent run on the member's computer did not finish within %s and was stopped: %w",
			e.runTimeout, context.DeadlineExceeded)
	}
	if errors.Is(err, domain.ErrRunnerConnectionLost) {
		return fmt.Errorf("the agent run on the member's computer lost its connection: %w", err)
	}
	log.Warn().Err(err).Str("run_id", params.RunID).Str("member", member).
		Msg("agent.run on the member's computer did not complete")
	return fmt.Errorf("the agent run on the member's computer did not complete: %w", err)
}

func (e *Executor) failureError(params agentRunParams, state *runState, failure port.RunnerFailure) error {
	detail := failureOf(failure)
	if detail.Run != nil {
		state.reconcile(*detail.Run)
	}
	stats := state.stats(detail.Run)
	switch detail.Code {
	case codeBudgetExhausted:
		return budgetExhausted(detail, params, stats)
	case codeRateLimited:
		return &agent.ChatFailedError{Stats: stats, Err: &domain.LLMHTTPError{
			StatusCode: http.StatusTooManyRequests,
			Body:       detail.Message,
			Provider:   params.Agent.ProviderID,
			Model:      params.Agent.Model,
			RetryAfter: time.Duration(detail.RetryAfterMS) * time.Millisecond,
		}}
	case codeUpstream:
		return &agent.ChatFailedError{Stats: stats, Err: &domain.LLMHTTPError{
			StatusCode: http.StatusBadGateway,
			Body:       detail.Message,
			Provider:   params.Agent.ProviderID,
			Model:      params.Agent.Model,
		}}
	case codeCancelled:
		return &cancelledOnDevice{message: detail.Message}
	case codeTimeout:
		return fmt.Errorf("the agent run on the member's computer did not finish within %s and was stopped: %s: %w",
			e.runTimeout, detail.Message, context.DeadlineExceeded)
	case codeUnsupportedMethod, codeNotImplemented:
		return fmt.Errorf("%w (%s)", errExecutorMissing, detail.Message)
	default:
		return fmt.Errorf("the agent run on the member's computer failed (%s): %s", detail.Code, detail.Message)
	}
}

// failureOf reads the executor's own error object back out of the transport's
// refusal; a refusal written by the runner or the control plane carries only
// a code and a message.
func failureOf(failure port.RunnerFailure) runFailure {
	var detail runFailure
	if raw := failure.FailureDetail(); len(raw) > 0 {
		_ = json.Unmarshal(raw, &detail)
	}
	if strings.TrimSpace(detail.Code) == "" {
		detail.Code = failure.FailureCode()
	}
	if strings.TrimSpace(detail.Message) == "" {
		detail.Message = failure.FailureMessage()
	}
	return detail
}

// budgetExhausted rebuilds the loop's own error. The executor sends it as
// text (its Error()), so the kind of stop is read back from the wording the
// loop in this same module writes, to keep the board's out-of-budget comment
// saying why the run stopped.
func budgetExhausted(detail runFailure, params agentRunParams, stats agent.RunStats) *agent.BudgetExhaustedError {
	budget := params.Agent.MaxTurns
	if budget <= 0 {
		budget = stats.Iterations
	}
	out := &agent.BudgetExhaustedError{Budget: budget, Stats: stats, Partial: strings.TrimSpace(detail.Partial)}
	message := strings.ToLower(detail.Message)
	switch {
	case strings.Contains(message, "in a row failed"):
		out.DeadEnd = true
	case strings.Contains(message, "repeated the same call"):
		out.Stuck = true
	case strings.Contains(message, "token budget exhausted"):
		out.TokenExhausted = true
		if detail.Run != nil {
			out.TokensUsed = int(detail.Run.Usage.TotalTokens)
		}
	}
	return out
}

// cancelledOnDevice is a run the member's computer stopped without this
// server asking: the desktop app quit, or the runner lost the caller. A board
// run parks on it (domain.RunnerParkOf) rather than spending a failure on a
// computer that went away; a chat sees a cancellation.
type cancelledOnDevice struct {
	message string
}

func (e *cancelledOnDevice) Error() string {
	return "the agent run was stopped on the member's computer: " + e.message
}

func (e *cancelledOnDevice) Unwrap() []error {
	return []error{context.Canceled, domain.ErrRunnerConnectionLost}
}
