package executorremote

import (
	"context"
	"encoding/json"

	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/application/activity"
	"github.com/makifbaysal/tasktrooper/server/internal/application/agent"
	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/application/runtrace"
	usageapp "github.com/makifbaysal/tasktrooper/server/internal/application/usage"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// runState records one executor run's stream where a run in this process
// records itself: steps into the run's activity, tokens into the usage meter,
// tool calls into the run's tool-usage ledger, text into the chat stream.
//
// A coordination tool (source "remote") was executed by this server's MCP
// endpoint under the run's own context, which already recorded its activity
// steps and its tool usage. Recording the executor's copy of that call too
// would count every board tool twice, so its tool_call_start/tool_call_result
// steps and its result are dropped here. The loop records tool_call_start
// before the call reaches the registry that reports its source, so that step
// waits for its tool_call event.
//
// The transport delivers events from one goroutine, in stream order.
type runState struct {
	ctx         context.Context
	rec         *activity.Recorder
	tools       *registry.ToolUsage
	trace       *runtrace.Recorder
	meter       *usageapp.Meter
	out         port.ChatStream
	providerID  string
	model       string
	remoteNames map[string]bool

	sources      map[string]string
	pending      map[string]json.RawMessage
	pendingOrder []string

	succeeded  map[string]int
	failed     map[string]int
	remoteSeen map[string]bool
	usageSeen  usageTotals
	iterations int
}

func newRunState(ctx context.Context, meter *usageapp.Meter, out port.ChatStream, params agentRunParams, remoteTools []string) *runState {
	remoteNames := make(map[string]bool, len(remoteTools))
	for _, name := range remoteTools {
		remoteNames[name] = true
	}
	return &runState{
		ctx:         ctx,
		rec:         activity.FromContext(ctx),
		tools:       registry.ToolUsageFromContext(ctx),
		trace:       runtrace.FromContext(ctx),
		meter:       meter,
		out:         out,
		providerID:  params.Agent.ProviderID,
		model:       params.Agent.Model,
		remoteNames: remoteNames,
		sources:     map[string]string{},
		pending:     map[string]json.RawMessage{},
		succeeded:   map[string]int{},
		failed:      map[string]int{},
		remoteSeen:  map[string]bool{},
	}
}

func (s *runState) onEvent(payload json.RawMessage) {
	var head eventHead
	if err := json.Unmarshal(payload, &head); err != nil {
		log.Debug().Err(err).Msg("executor run: skipping an event that is not an object")
		return
	}
	switch head.Kind {
	case eventStep:
		var ev stepEvent
		if json.Unmarshal(payload, &ev) == nil {
			s.onStep(ev)
		}
	case eventToolCall:
		var ev toolCallEvent
		if json.Unmarshal(payload, &ev) == nil {
			s.onToolCall(ev)
		}
	case eventToolResult:
		var ev toolResultEvent
		if json.Unmarshal(payload, &ev) == nil {
			s.onToolResult(ev)
		}
	case eventText:
		var ev textEvent
		if json.Unmarshal(payload, &ev) == nil {
			s.onText(ev)
		}
	case eventUsage:
		var ev usageEvent
		if json.Unmarshal(payload, &ev) == nil {
			s.onUsage(ev)
		}
	}
}

func (s *runState) onStep(ev stepEvent) {
	switch ev.Step {
	case "tool_call_start":
		callID := callIDOf(ev.Data)
		if source, known := s.sources[callID]; known || callID == "" {
			if source != sourceRemote {
				s.record(ev.Step, ev.Data)
			}
			return
		}
		s.pending[callID] = ev.Data
		s.pendingOrder = append(s.pendingOrder, callID)
		return
	case "tool_call_result":
		if s.sources[callIDOf(ev.Data)] == sourceRemote {
			return
		}
	case "iteration_start":
		s.iterations++
	}
	s.record(ev.Step, ev.Data)
}

func (s *runState) onToolCall(ev toolCallEvent) {
	s.sources[ev.CallID] = ev.Source
	data, waiting := s.pending[ev.CallID]
	if !waiting {
		return
	}
	delete(s.pending, ev.CallID)
	if ev.Source != sourceRemote {
		s.record("tool_call_start", data)
	}
}

func (s *runState) onToolResult(ev toolResultEvent) {
	if ev.Source == sourceRemote {
		s.remoteSeen[ev.Name] = true
		if ev.IsError {
			s.failed[ev.Name]++
		} else {
			s.succeeded[ev.Name]++
		}
		return
	}
	if ev.IsError {
		s.failed[ev.Name]++
		s.tools.RecordError(ev.Name)
		return
	}
	s.succeeded[ev.Name]++
	s.tools.Record(ev.Name)
}

func (s *runState) onText(ev textEvent) {
	if ev.SegmentBreak {
		s.out.SegmentBreak()
	}
	if ev.Delta != "" {
		s.out.Text(ev.Delta)
	}
}

func (s *runState) onUsage(ev usageEvent) {
	s.usageSeen.LLMCalls++
	s.usageSeen.PromptTokens += int64(ev.PromptTokens)
	s.usageSeen.CompletionTokens += int64(ev.CompletionTokens)
	s.usageSeen.CacheReadTokens += int64(ev.CacheReadTokens)
	s.usageSeen.CacheWriteTokens += int64(ev.CacheWriteTokens)
	provider, model := ev.ProviderID, ev.Model
	if provider == "" {
		provider = s.providerID
	}
	if model == "" {
		model = s.model
	}
	s.recordUsage(provider, model, ev.Usage)
}

func (s *runState) recordUsage(provider, model string, u domain.Usage) {
	s.meter.Record(s.ctx, domain.LLMUsageRecord{
		Kind:             domain.LLMUsageKindAPI,
		Provider:         provider,
		Model:            model,
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		CacheReadTokens:  u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens,
	})
}

// flushPending records the tool_call_start steps whose call never reported
// where it ran (the stream ended first): a step that might be a duplicate
// beats a run whose feed is missing a call.
func (s *runState) flushPending() {
	for _, callID := range s.pendingOrder {
		if data, waiting := s.pending[callID]; waiting {
			s.record("tool_call_start", data)
		}
	}
	s.pending = map[string]json.RawMessage{}
	s.pendingOrder = nil
}

// reconcile tops the ledgers up from the run's own summary for anything its
// events did not carry, so the evidence gates and the token totals never read
// less than the executor counted.
func (s *runState) reconcile(summary runSummary) {
	for name, n := range summary.ToolCounts {
		for missing := n - s.succeeded[name]; missing > 0 && !s.servedRemotely(name); missing-- {
			s.tools.Record(name)
		}
	}
	for name, n := range summary.ToolErrors {
		for missing := n - s.failed[name]; missing > 0 && !s.servedRemotely(name); missing-- {
			s.tools.RecordError(name)
		}
	}
	gap := domain.Usage{
		PromptTokens:     int(summary.Usage.PromptTokens - s.usageSeen.PromptTokens),
		CompletionTokens: int(summary.Usage.CompletionTokens - s.usageSeen.CompletionTokens),
		CacheReadTokens:  int(summary.Usage.CacheReadTokens - s.usageSeen.CacheReadTokens),
		CacheWriteTokens: int(summary.Usage.CacheWriteTokens - s.usageSeen.CacheWriteTokens),
	}
	if gap.PromptTokens > 0 || gap.CompletionTokens > 0 {
		s.recordUsage(s.providerID, s.model, domain.Usage{
			PromptTokens:     max(gap.PromptTokens, 0),
			CompletionTokens: max(gap.CompletionTokens, 0),
			CacheReadTokens:  max(gap.CacheReadTokens, 0),
			CacheWriteTokens: max(gap.CacheWriteTokens, 0),
		})
	}
}

// stats is the loop's RunStats as far as this side saw it, preferring the
// executor's own per-tool counts when the failure carried them.
func (s *runState) stats(summary *runSummary) agent.RunStats {
	succeeded, failed := s.succeeded, s.failed
	if summary != nil && (len(summary.ToolCounts) > 0 || len(summary.ToolErrors) > 0) {
		succeeded, failed = summary.ToolCounts, summary.ToolErrors
	}
	stats := agent.RunStats{
		Iterations:   s.iterations,
		ByTool:       map[string]int{},
		ErrorsByTool: map[string]int{},
	}
	for name, n := range succeeded {
		stats.ByTool[name] += n
		stats.ToolCalls += n
	}
	for name, n := range failed {
		stats.ByTool[name] += n
		stats.ErrorsByTool[name] += n
		stats.ToolCalls += n
		stats.ToolErrors += n
	}
	return stats
}

func (s *runState) servedRemotely(name string) bool {
	return s.remoteSeen[name] || s.remoteNames[name] && s.succeeded[name]+s.failed[name] == 0
}

func (s *runState) record(step string, data json.RawMessage) {
	s.traceStep(step, data)
	if s.rec == nil {
		return
	}
	if !json.Valid(data) {
		data = json.RawMessage("{}")
	}
	s.rec.Step(step, data)
}

func callIDOf(data json.RawMessage) string {
	var payload struct {
		CallID string `json:"call_id"`
	}
	_ = json.Unmarshal(data, &payload)
	return payload.CallID
}

// traceStep writes the executor's tool calls into the run trace. It sees only
// the calls this process did not execute itself: a coordination tool ran on this
// server's MCP endpoint, which traces it where it runs.
func (s *runState) traceStep(step string, data json.RawMessage) {
	if s.trace == nil {
		return
	}
	var payload struct {
		Tool      string `json:"tool"`
		CallID    string `json:"call_id"`
		Arguments string `json:"arguments"`
		Content   string `json:"content"`
		IsError   bool   `json:"is_error"`
	}
	if json.Unmarshal(data, &payload) != nil || payload.CallID == "" {
		return
	}
	switch step {
	case "tool_call_start":
		s.trace.Open(runtrace.CallStart{CallID: payload.CallID, Tool: payload.Tool, Arguments: payload.Arguments, Source: domain.TraceSourceLoop})
	case "tool_call_result":
		s.trace.Close(payload.CallID, runtrace.CallResult{Content: payload.Content, IsError: payload.IsError})
	}
}
