package main

import (
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

// Reflection: the company's agents are reviewed on one admin's computer, with
// that person's own Claude Code account, once they have accepted it on this
// computer. The cloud hands the whole prompt over in one call, which is
// answered at once, and hears from this computer again only when the model is
// done. The prompt carries other people's text (comments, review findings), so
// this side does not take the cloud's word for how it is made: see
// reflect_session.go for what the session may reach.

const (
	mailboxReflectionPath = "reflection"
	reflectEngine         = "claude_code"
	reflectMaxOutput      = 512 << 10
	reflectMaxTimeout     = time.Hour
)

type reflectStart struct {
	RunID     string `json:"run_id"`
	TenantID  string `json:"tenant_id"`
	Token     string `json:"token"`
	Engine    string `json:"engine"`
	Model     string `json:"model"`
	Prompt    string `json:"prompt"`
	TimeoutMS int64  `json:"timeout_ms"`
}

// handleReflectStart never quotes the body in a refusal: the token is in it.
// It answers 200 for a run it has taken, and again for that same run, so an
// answer lost on the way back can be asked for without running it twice.
func (s *runnerServer) handleReflectStart(w http.ResponseWriter, r *http.Request) {
	var req reflectStart
	if !readBoardCall(w, r, &req) {
		return
	}
	if e := checkReflectStart(s.cfg, req); e != nil {
		writeError(w, e)
		return
	}
	if e := s.state.reflection.start(s.cfg, req); e != nil {
		writeError(w, e)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"v": protocolVersion, "accepted": true})
}

func checkReflectStart(cfg config, req reflectStart) *rpcError {
	if e := checkBoardIDs(req.RunID, req.TenantID); e != nil {
		return e
	}
	timeout := time.Duration(req.TimeoutMS) * time.Millisecond
	switch {
	case req.TenantID != cfg.tenantID:
		return failure(codeBadRequest, "tenant_id is not the one this runner is paired with")
	case req.Engine != reflectEngine:
		return failure(codeUnsupportedMethod, "this runner runs no reflection on that engine")
	case len(req.Token) < minBoardTokenLen || len(req.Token) > maxBoardTokenLen || providerControl.MatchString(req.Token):
		return failure(codeBadRequest, "token is not a run token")
	case timeout <= 0 || timeout > reflectMaxTimeout:
		return failure(codeBadRequest, "timeout_ms is outside what a reflection may take")
	case req.Model != "" && !modelName.MatchString(req.Model):
		return failure(codeBadRequest, "model is not a model name")
	case cfg.claudeBin == "":
		return failure(codeNotReady, "Claude Code is not installed on this machine")
	}
	return checkReflectPrompt(req.Prompt)
}

// checkReflectPrompt refuses what the CLI would read as more than words: it
// expands @path mentions to the file's contents wherever they are in a piped
// prompt, with every tool off, and reads a leading /, ! or # as a command. The
// cloud writes an at sign as \u0040 inside its JSON lines, so a real prompt has none.
func checkReflectPrompt(prompt string) *rpcError {
	trimmed := strings.TrimSpace(prompt)
	switch {
	case trimmed == "":
		return failure(codeBadRequest, "prompt is required")
	case strings.ContainsAny(prompt, "@\uff20\ufe6b"):
		return failure(codeBadRequest, "prompt holds an at sign, which the CLI would read as a file mention")
	case strings.ContainsAny(trimmed[:1], "/!#"):
		return failure(codeBadRequest, "prompt starts like a command")
	case strings.ContainsRune(prompt, 0):
		return failure(codeBadRequest, "prompt holds a NUL")
	}
	return nil
}

func reflectOnce(cfg config, req reflectStart, run func() (string, error)) (report reflectReport) {
	report = reflectReport{RunID: req.RunID, Token: req.Token}
	log.Info().Str("run", req.RunID).Msg("reflection started")
	out, err := run()
	switch {
	case err != nil:
		report.Error = err.Error()
	case strings.TrimSpace(out) == "":
		report.Error = "the model answered nothing"
	case len(out) > reflectMaxOutput:
		report.Error = "the model's answer is too long"
	default:
		report.Output = out
	}
	log.Info().Str("run", req.RunID).Bool("ok", report.Error == "").Msg("reflection finished")
	return report
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
