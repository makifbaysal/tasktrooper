package domain

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrSessionNotFound names the one reason a session command can fail that the
// caller could have avoided, so the transport can answer 404 for it without
// having to read every store error as "missing".
var ErrSessionNotFound = errors.New("session not found")

type Session struct {
	ID           uuid.UUID  `json:"id"`
	Title        string     `json:"title,omitempty"`
	Model        string     `json:"model,omitempty"`
	WorkspaceDir string     `json:"workspace_dir,omitempty"`
	ProjectRoot  string     `json:"project_root,omitempty"`
	ProjectID    *uuid.UUID `json:"project_id,omitempty"`
	AgentID      *uuid.UUID `json:"agent_id,omitempty"`
	// TaskID makes this chat be about ONE board task. It changes two things
	// about every turn: the workspace is the task's own branch checkout instead
	// of the shared mirror clone (which SyncDefaultBranch force-resets, so work
	// done there would be silently thrown away), and the prompt carries the task
	// and its pull request. Nil for every other chat.
	TaskID *uuid.UUID `json:"task_id,omitempty"`
	// CLISessionID is the Claude Code conversation behind this chat — what makes
	// it multi-turn: with it, the next message resumes the live CLI session and
	// sends only what the user typed; without it, every turn re-flattens the
	// whole transcript into a new session, paying for the conversation again
	// each time. Not in the JSON view: it names a process-local artefact on the
	// runner host and means nothing to a client.
	CLISessionID string `json:"-"`
	// AutoTitled marks whether this chat's title has already been decided (by
	// the auto-title generator, once, on its first exchange) — never in the
	// JSON view, it means nothing to a client.
	AutoTitled bool       `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
}

// PendingSessionTurn is a chat turn parked on the Claude Code usage limit (see
// QuotaBlock), waiting for a SessionQuotaSweeper to rerun it once ResumeAt has
// passed — the chat's counterpart to the board's own quota park (migration
// 101); see migration 137 for where it lives. The user's message is not carried
// here: it was already appended to the session's transcript before the run that
// hit the limit, so the sweeper rebuilds history from the store and only needs
// the original request and the policy it resolved to.
type PendingSessionTurn struct {
	SessionID uuid.UUID
	Request   SessionMessageRequest
	Policy    ToolPolicy
	ResumeAt  time.Time
	// MemberUID is who sent the turn. A company-edition turn runs on that
	// person's computer with their subscription, so the resumed turn runs as
	// them and as nobody else. Empty on the local edition.
	MemberUID string
}

// ChatActivityEntry is one agent-authored chat message surfaced on the
// activity feed — the workspace.Service.ListActivity "chat_message" source,
// distinct from SessionMessage because the feed never needs tool calls or
// attachments, only who said what and where.
type ChatActivityEntry struct {
	ID        uuid.UUID
	SessionID uuid.UUID
	AgentID   uuid.UUID
	TaskID    *uuid.UUID
	Content   string
	CreatedAt time.Time
}

type SessionMessage struct {
	ID            uuid.UUID             `json:"id"`
	SessionID     uuid.UUID             `json:"session_id"`
	Role          Role                  `json:"role"`
	Content       string                `json:"content"`
	ToolCalls     json.RawMessage       `json:"tool_calls,omitempty"`
	Clarification *ClarificationRequest `json:"clarification,omitempty"`
	CreatedAt     time.Time             `json:"created_at"`
	// Hidden messages are part of what the model reads but are never sent to a client.
	Hidden bool `json:"-"`
	// Attachments are the binary files sent with this message, enriched on the
	// history read path. The image ones also reach the model as multimodal
	// content; documents ride the transcript only.
	Attachments []AttachmentMeta `json:"attachments,omitempty"`
}

type CreateSessionRequest struct {
	Title     string     `json:"title,omitempty"`
	Model     string     `json:"model,omitempty"`
	ProjectID *uuid.UUID `json:"project_id,omitempty"`
	AgentID   *uuid.UUID `json:"agent_id,omitempty"`
	// TaskID binds the new chat to a board task (see Session.TaskID). Only
	// meaningful together with ProjectID: the task is read through its
	// repository, so a task without one cannot be resolved or ownership-checked.
	TaskID *uuid.UUID `json:"task_id,omitempty"`
}

type SessionMessageRequest struct {
	Role        Role             `json:"role"`
	Content     string           `json:"content"`
	Model       string           `json:"model,omitempty"`
	ToolPolicy  ToolPolicy       `json:"tool_policy,omitempty"`
	Stream      bool             `json:"stream,omitempty"`
	FileIDs     []string         `json:"file_ids,omitempty"`
	Orchestrate *bool            `json:"orchestrate,omitempty"`
	Mentions    []MessageMention `json:"mentions,omitempty"`
	// AttachmentIDs are already-uploaded binary attachments (POST
	// /v1/attachments) to link to the persisted user message. Unlike FileIDs
	// (RAG context, chunked text) the image ones go to the model as native
	// multimodal content; documents are linked but not sent.
	AttachmentIDs []string `json:"attachment_ids,omitempty"`
	// Voice is set when the user spoke this message and hears the reply: the
	// language of the voice that reads it out ("tr" or "en"). Any other value
	// is ignored. Never persisted; it shapes only this turn's reply.
	Voice string `json:"voice,omitempty"`
	// ToolCeiling, when set, narrows the turn's tools to these names after
	// the agent's own policy is applied (CeilToolPolicy). Never read from a
	// request body and never persisted, so a turn carrying one is never
	// parked on a usage limit either.
	ToolCeiling []string `json:"-"`
	// NoQuotaPark answers a usage limit with its error instead of parking the
	// turn to resume once the limit resets.
	NoQuotaPark bool `json:"-"`
}

// MessageMention is an @-tag the user picked from the composer's autocomplete.
// The message text keeps the human-readable "@Name"; this carries the exact
// entity the user selected, so the backend never has to guess between
// same-named entities of different kinds.
type MessageMention struct {
	Kind string    `json:"kind"` // "agent" | "project" | "repository"
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

const (
	WakeKindAudienceBuild = "audience_build"
	WakeKindStudy         = "study"
)

// SessionWake is a chat agent's promise to come back: the session is rerun
// once the watched thing (Kind, RefID) has ended, or at ExpiresAt.
type SessionWake struct {
	ID        uuid.UUID `json:"id"`
	SessionID uuid.UUID `json:"session_id"`
	Kind      string    `json:"kind"`
	RefID     uuid.UUID `json:"ref_id"`
	Label     string    `json:"label"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}
