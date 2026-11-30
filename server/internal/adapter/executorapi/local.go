package executorapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/runner"
	"github.com/makifbaysal/tasktrooper/server/internal/application/executor"
	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
)

const (
	PathLocalNext  = "/exec/local.next"
	PathLocalReply = "/exec/local.reply/"
	PathBoardOffer = "/exec/board.offer"
	PathBoardStop  = "/exec/board.stop"

	maxLocalWait = 55 * time.Second
)

// LocalCalls is what the runner asks for work and answers it through
// (runner.Loopback).
type LocalCalls interface {
	Next(ctx context.Context, maxWait time.Duration) (runner.LocalCall, bool)
	Reply(id string, status int, contentType string, body io.Reader) error
}

// BoardRuns carries board runs out on this computer.
type BoardRuns interface {
	Offer(o localrun.Offer) error
	Stop(s localrun.Stop)
}

func (h *Handler) localNext(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MaxWaitMS int64 `json:"max_wait_ms"`
	}
	if failure := decode(r, unaryBodyLimit, &req); failure != nil {
		h.writeError(w, failure)
		return
	}
	wait := min(max(time.Duration(req.MaxWaitMS)*time.Millisecond, 0), maxLocalWait)
	call, ok := h.local.Next(r.Context(), wait)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(call)
}

func (h *Handler) localReply(w http.ResponseWriter, r *http.Request) {
	status, err := strconv.Atoi(r.Header.Get("X-Runner-Status"))
	if err != nil || status < 100 || status > 599 {
		h.writeError(w, &executor.Failure{Code: executor.CodeBadRequest, Message: "X-Runner-Status is required"})
		return
	}
	// The reply's body is read while the run goes on, and can last as long.
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
	err = h.local.Reply(strings.TrimPrefix(r.URL.Path, PathLocalReply), status, r.Header.Get("Content-Type"), r.Body)
	switch {
	case errors.Is(err, runner.ErrNoSuchCall):
		h.writeError(w, &executor.Failure{Code: executor.CodeBadRequest, Message: "nobody waits for that call"})
	case err != nil:
		h.writeError(w, &executor.Failure{Code: executor.CodeInternal, Message: "the answer could not be read"})
	default:
		h.writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (h *Handler) boardOffer(w http.ResponseWriter, r *http.Request) {
	var req localrun.Offer
	if failure := decode(r, unaryBodyLimit, &req); failure != nil {
		h.writeError(w, failure)
		return
	}
	if err := h.board.Offer(req); err != nil {
		code := executor.CodeBadRequest
		if errors.Is(err, localrun.ErrNotNow) {
			code = executor.CodeNotReady
		}
		h.writeError(w, &executor.Failure{Code: code, Message: err.Error()})
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]bool{"accepted": true})
}

func (h *Handler) boardStop(w http.ResponseWriter, r *http.Request) {
	var req localrun.Stop
	if failure := decode(r, unaryBodyLimit, &req); failure != nil {
		h.writeError(w, failure)
		return
	}
	h.board.Stop(req)
	h.writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
