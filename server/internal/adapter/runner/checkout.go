package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/makifbaysal/tasktrooper/server/internal/domain"
	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// The post-run half of a board run whose checkout is on a member's computer:
// verify, git.status, git.diff and commit_push, which the runner forwards to
// that computer's local executor (backend/agent-server/.ai/executor.md, "The
// post-run half").
const (
	MethodVerify     = "verify"
	MethodGitStatus  = "git.status"
	MethodGitDiff    = "git.diff"
	MethodCommitPush = "commit_push"
)

// reasonWorkflowScope is the executor's commit_push refusal for a push
// GitHub turned down because the token may not change .github/workflows.
const reasonWorkflowScope = "workflow_scope"

const (
	verifyPassTimeout = 40 * time.Minute
	verifyCallTimeout = verifyPassTimeout + 5*time.Minute
	gitCallTimeout    = 90 * time.Second
	commitPushTimeout = 12 * time.Minute
)

// Checkouts reaches a checkout on a member's computer through the runner.
type Checkouts struct {
	tr port.RunnerTransport
}

var _ port.RemoteCheckouts = (*Checkouts)(nil)

// NewCheckouts returns nil when there is no transport: the local/OSS edition
// verifies and commits its own checkouts.
func NewCheckouts(tr port.RunnerTransport) *Checkouts {
	if tr == nil || !tr.Configured() {
		return nil
	}
	return &Checkouts{tr: tr}
}

func (c *Checkouts) Available() bool { return c != nil && c.tr != nil }

type verifyCommandParam struct {
	Dir  string   `json:"dir,omitempty"`
	Argv []string `json:"argv"`
}

type qualityGateParam struct {
	Enabled   bool    `json:"enabled"`
	Threshold float64 `json:"threshold,omitempty"`
}

type qualityParam struct {
	Coverage qualityGateParam `json:"coverage"`
	Mutation qualityGateParam `json:"mutation"`
}

type verifyParams struct {
	Workspace     string               `json:"workspace"`
	Commands      []verifyCommandParam `json:"commands,omitempty"`
	VerifyCommand string               `json:"verify_command,omitempty"`
	Quality       qualityParam         `json:"quality"`
	Env           map[string]string    `json:"env,omitempty"`
	TimeoutMS     int64                `json:"timeout_ms"`
}

type verifyResult struct {
	Passed     bool   `json:"passed"`
	Report     string `json:"report"`
	DurationMS int64  `json:"duration_ms"`
}

// Verify runs one verification pass. The transport splices its own call id
// into the request, which is the id the runner registers the pass under and
// the one a cancel names.
func (c *Checkouts) Verify(ctx context.Context, memberUID string, req port.RemoteVerify, onEvent func(json.RawMessage)) (port.RemoteVerifyResult, error) {
	if !c.Available() {
		return port.RemoteVerifyResult{}, ErrNotConfigured
	}
	workspace, err := checkoutWorkspace(MethodVerify, req.Workspace)
	if err != nil {
		return port.RemoteVerifyResult{}, err
	}
	commands := make([]verifyCommandParam, 0, len(req.Commands))
	for _, cmd := range req.Commands {
		if len(cmd.Argv) == 0 {
			continue
		}
		commands = append(commands, verifyCommandParam{Dir: cmd.Dir, Argv: cmd.Argv})
	}
	ctx, cancel := context.WithTimeout(ctx, verifyCallTimeout)
	defer cancel()

	raw, err := c.tr.Do(ctx, memberUID, port.RunnerCall{
		Method: MethodVerify,
		Params: verifyParams{
			Workspace:     workspace,
			Commands:      commands,
			VerifyCommand: strings.TrimSpace(req.VerifyCommand),
			Quality: qualityParam{
				Coverage: qualityGateParam{Enabled: req.Coverage.Enabled, Threshold: req.Coverage.Threshold},
				Mutation: qualityGateParam{Enabled: req.Mutation.Enabled, Threshold: req.Mutation.Threshold},
			},
			Env:       req.Env,
			TimeoutMS: verifyPassTimeout.Milliseconds(),
		},
		OnEvent: onEvent,
	})
	if err != nil {
		return port.RemoteVerifyResult{}, err
	}
	var res verifyResult
	if err := decodeResult(MethodVerify, raw, &res); err != nil {
		return port.RemoteVerifyResult{}, err
	}
	return port.RemoteVerifyResult{Passed: res.Passed, Report: res.Report, DurationMS: res.DurationMS}, nil
}

type gitStatusParams struct {
	Workspace string `json:"workspace"`
}

func (c *Checkouts) Status(ctx context.Context, memberUID, workspace string) (port.CheckoutStatus, error) {
	var status port.CheckoutStatus
	if !c.Available() {
		return status, ErrNotConfigured
	}
	workspace, err := checkoutWorkspace(MethodGitStatus, workspace)
	if err != nil {
		return status, err
	}
	err = c.document(ctx, memberUID, MethodGitStatus, gitCallTimeout, gitStatusParams{Workspace: workspace}, &status)
	return status, err
}

type gitDiffParams struct {
	Workspace string `json:"workspace"`
	Base      string `json:"base,omitempty"`
	NameOnly  bool   `json:"name_only,omitempty"`
	MaxBytes  int    `json:"max_bytes,omitempty"`
}

func (c *Checkouts) Diff(ctx context.Context, memberUID, workspace string, query port.CheckoutDiffQuery) (port.CheckoutDiff, error) {
	var diff port.CheckoutDiff
	if !c.Available() {
		return diff, ErrNotConfigured
	}
	workspace, err := checkoutWorkspace(MethodGitDiff, workspace)
	if err != nil {
		return diff, err
	}
	err = c.document(ctx, memberUID, MethodGitDiff, gitCallTimeout, gitDiffParams{
		Workspace: workspace, Base: query.Base, NameOnly: query.NameOnly, MaxBytes: query.MaxBytes,
	}, &diff)
	return diff, err
}

type commitPushParams struct {
	Workspace string `json:"workspace"`
	Message   string `json:"message"`
	Branch    string `json:"branch"`
	// GitHubToken is the company's GitHub connection, sent only for an
	// https://github.com/ remote; the executor hands it to git through the
	// push's environment and scrubs it from its answer.
	GitHubToken string `json:"github_token,omitempty"`
}

func (c *Checkouts) CommitPush(ctx context.Context, memberUID string, req port.RemoteCommitPush) (port.CheckoutPushResult, error) {
	var result port.CheckoutPushResult
	if !c.Available() {
		return result, ErrNotConfigured
	}
	workspace, err := checkoutWorkspace(MethodCommitPush, req.Workspace)
	if err != nil {
		return result, err
	}
	if strings.TrimSpace(req.Branch) == "" {
		return result, fmt.Errorf("%s needs the branch to commit onto", MethodCommitPush)
	}
	err = c.document(ctx, memberUID, MethodCommitPush, commitPushTimeout, commitPushParams{
		Workspace:   workspace,
		Message:     req.Message,
		Branch:      strings.TrimSpace(req.Branch),
		GitHubToken: (&Workspaces{tr: c.tr}).gitHubToken(ctx, req.RepoURL),
	}, &result)
	if err != nil {
		return result, workflowScopeOf(err)
	}
	return result, nil
}

func (c *Checkouts) document(ctx context.Context, memberUID, method string, timeout time.Duration, params, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := c.tr.Do(ctx, memberUID, port.RunnerCall{Method: method, Params: params})
	if err != nil {
		return err
	}
	return decodeResult(method, raw, out)
}

func checkoutWorkspace(method, workspace string) (string, error) {
	workspace = strings.Trim(strings.TrimSpace(workspace), "/")
	if workspace == "" {
		return "", fmt.Errorf("%s needs the workspace the checkout landed in", method)
	}
	return workspace, nil
}

func decodeResult(method string, raw json.RawMessage, out any) error {
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s returned something this build cannot read: %w", method, err)
	}
	return nil
}

// workflowScopeOf turns the executor's workflow-scope push refusal into
// domain.ErrGitHubWorkflowScope, which the board parks on for a person to
// replace the token.
func workflowScopeOf(err error) error {
	e, ok := ErrorOf(err)
	if !ok || e.Code != CodeUpstream || len(e.Detail) == 0 {
		return err
	}
	var detail struct {
		Reason string `json:"reason"`
	}
	if json.Unmarshal(e.Detail, &detail) != nil || detail.Reason != reasonWorkflowScope {
		return err
	}
	return fmt.Errorf("%w: %s", domain.ErrGitHubWorkflowScope, e.Message)
}
