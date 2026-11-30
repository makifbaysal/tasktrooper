package boardruns

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/cli/core"
	"github.com/makifbaysal/tasktrooper/server/internal/adapter/tools/clarification"
	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
	"github.com/makifbaysal/tasktrooper/server/internal/application/registry"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// ForRun is core.MCPProvider: the CLI's tool surface is opened on this
// computer as always, and asks this process for the coordination tools
// (Connector). The address is the cloud's own for a CLI whose surface did not
// open.
func (s *session) ForRun(ctx context.Context, _ core.MCPRun) (core.MCPConfig, func(), error) {
	s.mu.Lock()
	s.ledger, s.asked = registry.ToolUsageFromContext(ctx), domain.ClarificationSinkFrom(ctx)
	asks := s.asked != nil
	s.mu.Unlock()
	names := make([]string, 0, len(s.claim.ToolNames))
	for _, name := range s.claim.ToolNames {
		if name != domain.AskUserToolName || asks {
			names = append(names, name)
		}
	}
	for _, tool := range s.phones {
		names = append(names, tool.Name())
	}
	return core.MCPConfig{URL: s.claim.MCPURL, Token: s.run.held.Offer.Token, Tools: names}, func() {}, nil
}

func (s *session) proxies() []port.ToolExecutor {
	out := make([]port.ToolExecutor, 0, len(s.claim.Tools))
	for _, def := range s.claim.Tools {
		out = append(out, proxyTool{s: s, def: def})
	}
	return out
}

type cachedRead struct {
	content string
	until   time.Time // the run's next write ends it too
}

// readTTL is how long an answered read is answered from memory.
var readTTL = 30 * time.Second

// heldTTL is how old the reads the cloud keeps current may get without an
// answer of its.
var heldTTL = 3 * time.Minute

// canonical is the arguments as the cloud names them in a read it keeps.
func (s *session) canonical(name, arguments string) string {
	task := s.b.Job.Task
	return localrun.Canonical(name, arguments, task.ID.String(), task.Key, s.b.Job.RepositoryID.String())
}

// heldRead answers a read the cloud keeps current with every write.
func (s *session) heldRead(name, arguments string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if name != localrun.CommentsTool {
		r, ok := s.held[localrun.Read{Name: name, Arguments: arguments}.ID()]
		return r.Content, ok
	}
	var args map[string]json.RawMessage
	if json.Unmarshal([]byte(arguments), &args) != nil {
		return "", false
	}
	limit := 0
	if raw, ok := args["limit"]; ok {
		if json.Unmarshal(raw, &limit) != nil {
			return "", false
		}
		delete(args, "limit")
	}
	if len(args) > 0 {
		return "", false
	}
	for _, r := range s.held {
		if r.Name == name {
			return lastComments(r.Content, limit)
		}
	}
	return "", false
}

// lastComments cuts the comments the run holds to the newest a call asks for,
// as the tool does.
func lastComments(content string, limit int) (string, bool) {
	var doc struct {
		Comments []json.RawMessage `json:"comments"`
		Count    int               `json:"count"`
		TaskID   string            `json:"task_id"`
	}
	if json.Unmarshal([]byte(content), &doc) != nil {
		return "", false
	}
	if limit <= 0 {
		limit = localrun.CommentsDefaultLimit
	}
	if len(doc.Comments) <= limit {
		return content, true
	}
	doc.Comments = doc.Comments[len(doc.Comments)-limit:]
	doc.Count = len(doc.Comments)
	out, err := json.Marshal(doc)
	return string(out), err == nil
}

// proxyTool is one coordination tool of the run. A read is answered from what
// the run already knows; anything else is one call to the cloud, which decides
// it under the policy it kept.
type proxyTool struct {
	s   *session
	def domain.ToolDefinition
}

func (t proxyTool) Name() string                      { return t.def.Function.Name }
func (t proxyTool) Definition() domain.ToolDefinition { return t.def }

func (t proxyTool) Execute(ctx context.Context, arguments string) domain.ToolResult {
	res := t.s.callTool(ctx, t.Name(), arguments)
	t.s.mu.Lock()
	ledger := t.s.ledger
	t.s.mu.Unlock()
	if res.IsError {
		ledger.RecordError(t.Name())
	} else {
		ledger.Record(t.Name())
	}
	return res
}

func (s *session) callTool(ctx context.Context, name, arguments string) domain.ToolResult {
	if name == domain.AskUserToolName {
		return s.ask(ctx, arguments)
	}
	failed := func(message string) domain.ToolResult {
		return domain.ToolResult{Name: name, Content: message, IsError: true}
	}
	if err := s.writable(); err != nil {
		return failed("This run has ended.")
	}
	if trimmed := strings.TrimSpace(arguments); trimmed == "" || trimmed == "null" {
		arguments = "{}"
	}
	if !json.Valid([]byte(arguments)) {
		return failed("the arguments are not valid JSON")
	}
	args := s.canonical(name, arguments)
	content, held := s.heldRead(name, args)
	if held {
		if err := s.fresh(ctx); err != nil {
			return failed("The board could not be reached: " + err.Error())
		}
		content, held = s.heldRead(name, args)
	}
	if held {
		return domain.ToolResult{Name: name, Content: content}
	}
	key, read := name+"\x00"+args, localrun.IsRead(name)
	s.mu.Lock()
	hit, ok := s.reads[key]
	used := s.ledger.Snapshot()
	s.mu.Unlock()
	if read && ok && time.Now().Before(hit.until) {
		return domain.ToolResult{Name: name, Content: hit.content}
	}
	gen := s.generation()
	seen := s.lookAtGitHub(ctx, name, key, arguments)
	if seen.ok {
		return domain.ToolResult{Name: name, Content: seen.content}
	}
	var out localrun.ToolResponse
	err := s.svc.cloud.write(ctx, s.run.held.Offer, "tool",
		localrun.ToolRequest{Key: uuid.NewString(), Have: s.have(), Name: name, Arguments: json.RawMessage(arguments), Used: used}, &out)
	if err != nil {
		if !read {
			s.forget() // it may have been made
		}
		_ = s.seen(err)
		return failed("The board could not be reached: " + err.Error())
	}
	s.learn(out.Snapshot, out.Reads)
	switch {
	case !read:
		s.forget()
	case !out.IsError && len(out.Images) == 0 && seen.keep && (name != pipelineTool || hasPipeline(out.Content)):
		s.keep(gen, func() {
			s.reads[key] = cachedRead{content: out.Content, until: time.Now().Add(readTTL)}
			if seen.checks != "" {
				s.pipeline = pipelineRead{key: key, content: out.Content, checks: seen.checks, until: time.Now().Add(pipelineTTL)}
			}
		})
	}
	return domain.ToolResult{Name: name, Content: out.Content, IsError: out.IsError, Images: out.Images}
}

// ask keeps the agent's question until the run ends, when it becomes one write.
func (s *session) ask(ctx context.Context, arguments string) domain.ToolResult {
	s.mu.Lock()
	sink := s.asked
	s.mu.Unlock()
	if sink == nil {
		return domain.ToolResult{Name: domain.AskUserToolName, Content: "Nobody can answer a question from this run.", IsError: true}
	}
	res := clarification.NewAskUserTool().Execute(ctx, arguments)
	if res.Clarification != nil {
		sink.Record(*res.Clarification)
	}
	return res
}
