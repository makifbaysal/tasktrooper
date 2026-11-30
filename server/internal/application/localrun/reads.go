package localrun

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// Read is a tool's answer the computer holds for the run. It is made at the
// claim and again with every write, so the run reads its own task without
// asking.
type Read struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Content   string `json:"content"`
	// Gone takes back a read that can no longer be answered.
	Gone bool `json:"gone,omitempty"`
}

// ID is the read's name in Have.
func (r Read) ID() string { return r.Name + " " + r.Arguments }

// Hash is what the computer says it holds.
func (r Read) Hash() string {
	sum := sha256.Sum256([]byte(r.Content))
	return hex.EncodeToString(sum[:12])
}

// heldRead is a tool the computer answers from what it holds. Its default is
// the run's own task or repository, so an argument that names it changes
// nothing.
type heldRead struct {
	taskArg, repoArg bool
	// arguments of the call that is made for it.
	needsTask bool
	limit     int
}

// CommentsTool is held whole and cut to the limit a call asks for.
const (
	CommentsTool         = "list_task_comments"
	CommentsDefaultLimit = 20
	commentsHeld         = 500
)

var heldReads = map[string]heldRead{
	"list_acceptance_criteria":  {taskArg: true, needsTask: true},
	"list_test_cases":           {taskArg: true, needsTask: true},
	CommentsTool:                {taskArg: true, limit: commentsHeld},
	"list_task_documents":       {taskArg: true},
	"list_document_annotations": {taskArg: true},
	"list_open_questions":       {taskArg: true},
	"get_project_brief":         {repoArg: true},
	"get_design_system":         {repoArg: true},
	"list_component_checks":     {repoArg: true},
	"list_links":                {repoArg: true},
	"get_board_summary":         {},
	"list_board_tasks":          {},
	"list_ready_tasks":          {},
	"list_projects":             {},
	"list_repositories":         {},
	"list_team":                 {},
}

// maxRead keeps one read that is out of proportion off every answer.
const maxRead = 256 << 10

// IsRead is a tool that changes nothing, by its name.
func IsRead(name string) bool {
	return strings.HasPrefix(name, "list_") || strings.HasPrefix(name, "get_") ||
		strings.HasPrefix(name, "search_") || strings.HasPrefix(name, "query_")
}

// Canonical is a call's arguments without what they would mean anyway.
func Canonical(name, arguments, taskID, taskKey, repositoryID string) string {
	var doc map[string]any
	if json.Unmarshal([]byte(arguments), &doc) != nil {
		return arguments
	}
	held := heldReads[name]
	for arg, value := range doc {
		text, isText := value.(string)
		text = strings.TrimSpace(text)
		own := arg == "task_id" && held.taskArg && (strings.EqualFold(text, taskID) || taskKey != "" && strings.EqualFold(text, taskKey)) ||
			arg == "repository_id" && held.repoArg && strings.EqualFold(text, repositoryID)
		if value == nil || isText && (text == "" || own) {
			delete(doc, arg)
		}
	}
	if len(doc) == 0 {
		return "{}"
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return arguments
	}
	return string(out)
}
