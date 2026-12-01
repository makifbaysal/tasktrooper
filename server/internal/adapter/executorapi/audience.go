package executorapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/makifbaysal/tasktrooper/server/internal/application/audience"
	"github.com/makifbaysal/tasktrooper/server/internal/application/executor"
)

const (
	PathAudienceOffer = "/exec/" + audience.MethodJobOffer
	PathAudienceStop  = "/exec/" + audience.MethodJobStop
	PathAudiencePage  = "/exec/" + audience.MethodPageRead
)

// AudienceJobs carries audience research out on this computer
// (platform/executor/audiencejobs).
type AudienceJobs interface {
	Offer(o audience.JobOffer) error
	Stop(s audience.JobStop)
	ReadPage(ctx context.Context, address string) (string, error)
}

// ErrNotNow is an offer that may be sent again later.
var ErrNotNow = errors.New("this computer cannot take a job right now")

func (h *Handler) audienceOffer(w http.ResponseWriter, r *http.Request) {
	var req audience.JobOffer
	if failure := decode(r, unaryBodyLimit, &req); failure != nil {
		h.writeError(w, failure)
		return
	}
	if err := h.people.Offer(req); err != nil {
		code := executor.CodeBadRequest
		if errors.Is(err, ErrNotNow) {
			code = executor.CodeNotReady
		}
		h.writeError(w, &executor.Failure{Code: code, Message: err.Error()})
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]bool{"accepted": true})
}

func (h *Handler) audienceStop(w http.ResponseWriter, r *http.Request) {
	var req audience.JobStop
	if failure := decode(r, unaryBodyLimit, &req); failure != nil {
		h.writeError(w, failure)
		return
	}
	h.people.Stop(req)
	h.writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) audiencePage(w http.ResponseWriter, r *http.Request) {
	var req audience.PageReadRequest
	if failure := decode(r, unaryBodyLimit, &req); failure != nil {
		h.writeError(w, failure)
		return
	}
	text, err := h.people.ReadPage(r.Context(), req.URL)
	if err != nil {
		h.writeError(w, &executor.Failure{Code: executor.CodeUpstream, Message: err.Error()})
		return
	}
	h.writeJSON(w, http.StatusOK, audience.PageReadResponse{Text: text})
}
