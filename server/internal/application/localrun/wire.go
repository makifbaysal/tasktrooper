// Package localrun is what the hosted board and a member's computer say to
// each other about a run the computer carries out on its own (.ai/executor.md,
// "Board runs"): the wire types and the names of what is read. The computer's
// half of the work is platform/executor/boardruns; the board's half is not
// here.
package localrun

import (
	"encoding/json"
	"errors"

	"github.com/makifbaysal/tasktrooper/server/internal/application/board"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// Protocol is what the executor says it speaks when it claims. Only a claim
// is refused for it: a run that is going may always end.
const Protocol = 1

// MaxBody is the largest body the computer sends; the pod reads at most 4 MiB
// of any request.
const MaxBody = 3 << 20

const (
	MethodOffer = "board.offer"
	MethodStop  = "board.stop"
)

// Offer is board.offer.
type Offer struct {
	RunID    string `json:"run_id"`
	TenantID string `json:"tenant_id"`
	BaseURL  string `json:"base_url"`
	Token    string `json:"token"`
	// MemberUID is whose copy of the configuration the run is made from.
	MemberUID string `json:"member_uid,omitempty"`
}

// Stop is board.stop.
type Stop struct {
	RunID    string `json:"run_id"`
	TenantID string `json:"tenant_id"`
}

type ClaimRequest struct {
	Protocol int `json:"protocol"`
	// Config is what the computer has kept of the configuration; nil asks for
	// the whole bundle, as a server that does not know the field answers.
	Config *ConfigHave `json:"config,omitempty"`
}

// ReleaseRequest gives a run back; Session is the CLI session it was in.
type ReleaseRequest struct {
	Session string `json:"session,omitempty"`
}

// Claim is what a claimed run starts from: the bundle and the tools as they
// are, or Config and Fresh, which the computer makes them from.
type Claim struct {
	Bundle *board.LocalBundle `json:"bundle,omitempty"`
	Config *ConfigAnswer      `json:"config,omitempty"`
	Fresh  *board.LocalFresh  `json:"fresh,omitempty"`
	// First is the root of the configuration the run was first claimed under, as
	// the server recorded it: the only one a run may go on under.
	First        string                  `json:"first,omitempty"`
	DefaultModel string                  `json:"default_model,omitempty"`
	MCPURL       string                  `json:"mcp_url"`
	Tools        []domain.ToolDefinition `json:"tools,omitempty"`
	ToolNames    []string                `json:"tool_names,omitempty"`
	Reads        []Read                  `json:"reads,omitempty"`
	MaxAgents    int                     `json:"max_agents"`
	MaxTasks     int                     `json:"max_tasks"`
	GitHubToken  string                  `json:"github_token,omitempty"`
	// Moved: the card is where this run itself moved it, so the run is only to
	// be brought to its end.
	Moved bool `json:"moved,omitempty"`
	// Mobile is nil for a run with no device tools, and from an older server.
	Mobile *Mobile `json:"mobile,omitempty"`
}

// Mobile is the device tools the run may use on the member's computer, and the
// apps they may open.
type Mobile struct {
	Tools []string    `json:"tools"`
	Apps  []MobileApp `json:"apps,omitempty"`
}

type MobileApp struct {
	Env     string `json:"env"`
	Package string `json:"package"`
	URL     string `json:"url,omitempty"`
}

// Have names the reads the computer holds by their hash; the answer carries
// those that changed. Key is the computer's own name for this write, the same
// on every try.
type CallRequest struct {
	Key   string            `json:"key,omitempty"`
	Have  map[string]string `json:"have,omitempty"`
	Write board.LocalWrite  `json:"write"`
}

type CallResponse struct {
	Result board.LocalWriteResult `json:"result"`
	// Refused is the board's reason for turning the write down.
	Refused string `json:"refused,omitempty"`
	// MoveRefused: the workflow or one of its gates declined the move.
	MoveRefused bool                `json:"move_refused,omitempty"`
	Snapshot    board.LocalSnapshot `json:"snapshot"`
	Reads       []Read              `json:"reads,omitempty"`
	GitHubToken string              `json:"github_token,omitempty"`
}

// ToolRequest calls one of the run's tools. Used is what the run has called so
// far, for the checks that ask what it did.
type ToolRequest struct {
	Key       string            `json:"key,omitempty"`
	Have      map[string]string `json:"have,omitempty"`
	Name      string            `json:"name"`
	Arguments json.RawMessage   `json:"arguments"`
	Used      map[string]int    `json:"used,omitempty"`
}

type ToolResponse struct {
	Content  string                   `json:"content"`
	IsError  bool                     `json:"is_error,omitempty"`
	Images   []domain.ToolResultImage `json:"images,omitempty"`
	Snapshot board.LocalSnapshot      `json:"snapshot"`
	Reads    []Read                   `json:"reads,omitempty"`
}

type FinishRequest struct {
	Result port.LocalRunResult     `json:"result"`
	Usage  []domain.LLMUsageRecord `json:"usage,omitempty"`
}

// ErrorBody is every refusal's body.
type ErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		// Removed: the member is no longer on the team, so this computer may
		// keep nothing of the company's.
		Removed bool `json:"removed,omitempty"`
	} `json:"error"`
}

const (
	CodeGone    = "gone"
	CodeMoved   = "moved"
	CodeTaken   = "taken"
	CodeBusy    = "busy"
	CodeUpgrade = "upgrade_required"
	CodeBad     = "bad_request"
	CodeRetry   = "unavailable"
	// CodeStale: connect the computer, and the same token is good again.
	CodeStale = "stale"
	// CodeLost: whether a hand-off was made is not known.
	CodeLost = "lost"
	// CodePending is the same write still being made by an earlier try.
	CodePending = "pending"
)

// ErrNotNow is a computer's answer to an offer that may be sent again later.
var ErrNotNow = errors.New("this computer cannot take a run right now")
