package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/port"
)

// MethodToolchainDetect asks the machine that HOLDS a checkout what that
// checkout declares it needs — the counterpart of local
// application/toolchain, which cannot answer for a checkout that lives on
// somebody's Mac.
const MethodToolchainDetect = "toolchain.detect"

const toolchainDetectTimeout = 45 * time.Second

// Toolchains asks a Mac what the checkout in one of its workspaces declares.
type Toolchains struct {
	tr port.RunnerTransport
}

// NewToolchains returns nil when there is no transport, so a local/OSS build
// keeps resolving its overlay locally.
func NewToolchains(tr port.RunnerTransport) *Toolchains {
	if tr == nil || !tr.Configured() {
		return nil
	}
	return &Toolchains{tr: tr}
}

func (t *Toolchains) Available() bool { return t != nil && t.tr != nil }

type toolchainDetectParams struct {
	Workspace string `json:"workspace"`
}

type toolchainDetectResult struct {
	Env  map[string]string `json:"env"`
	Read []string          `json:"read"`
}

// Detect returns the environment a session in workspace should be given, or
// nil when the checkout pins nothing this run can pass on. The result is
// passed to the executor's TaskExecution.Env unchanged: every name is one
// the runner's own allowlist accepts and every value is already in the form
// the CLI takes.
//
// Every failure is returned rather than swallowed — the board runner starts
// the session anyway on the Mac's own defaults, which is exactly where every
// remote run has been until now.
func (t *Toolchains) Detect(ctx context.Context, memberUID, workspace string) (map[string]string, error) {
	if !t.Available() {
		return nil, ErrNotConfigured
	}
	workspace = strings.Trim(strings.TrimSpace(workspace), "/")
	if workspace == "" {
		return nil, fmt.Errorf("%s needs the workspace the checkout landed in", MethodToolchainDetect)
	}
	ctx, cancel := context.WithTimeout(ctx, toolchainDetectTimeout)
	defer cancel()

	raw, err := t.tr.Do(ctx, memberUID, port.RunnerCall{
		Method: MethodToolchainDetect,
		Params: toolchainDetectParams{Workspace: workspace},
	})
	if err != nil {
		return nil, err
	}
	var res toolchainDetectResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("%s returned something this build cannot read: %w", MethodToolchainDetect, err)
	}
	if len(res.Env) == 0 {
		log.Debug().
			Str("member", memberUID).Str("workspace", workspace).
			Strs("read", res.Read).
			Bool("declares_nothing", len(res.Read) == 0).
			Msg("toolchain.detect: the checkout pins nothing this run can pass on")
		return nil, nil
	}
	env := make(map[string]string, len(res.Env))
	for name, value := range res.Env {
		if name = strings.TrimSpace(name); name != "" {
			env[name] = value
		}
	}
	if len(env) == 0 {
		return nil, nil
	}
	return env, nil
}

var _ port.RemoteToolchainDetector = (*Toolchains)(nil)
