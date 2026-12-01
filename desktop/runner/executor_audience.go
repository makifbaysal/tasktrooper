package main

import (
	"net/http"
	"strings"
)

// Audience research on this computer. The cloud offers a job and the
// executor takes it from there, calling back with the job's own token, as a
// board run does (executor_board.go).

const maxAudienceURLLen = 8192

type audienceOffer struct {
	JobID     string `json:"job_id"`
	TenantID  string `json:"tenant_id"`
	BaseURL   string `json:"base_url"`
	Token     string `json:"token"`
	MemberUID string `json:"member_uid"`
}

type audienceStop struct {
	JobID    string `json:"job_id"`
	TenantID string `json:"tenant_id"`
}

type audiencePage struct {
	URL string `json:"url"`
}

func checkAudienceIDs(jobID, tenantID string) *rpcError {
	if !uuidText.MatchString(jobID) {
		return failure(codeBadRequest, "job_id is not a uuid")
	}
	if !uuidText.MatchString(tenantID) {
		return failure(codeBadRequest, "tenant_id is not a uuid")
	}
	return nil
}

// handleAudienceOffer never quotes the body in a refusal: the token is in it.
func (s *runnerServer) handleAudienceOffer(w http.ResponseWriter, r *http.Request) {
	var offer audienceOffer
	if !readBoardCall(w, r, &offer) {
		return
	}
	if e := checkAudienceIDs(offer.JobID, offer.TenantID); e != nil {
		writeError(w, e)
		return
	}
	if !sameOrigin(offer.BaseURL, s.cfg.runnerURL) {
		writeError(w, failure(codeBadRequest, "base_url is not this runner's own control plane"))
		return
	}
	if len(offer.Token) < minBoardTokenLen || len(offer.Token) > maxBoardTokenLen || providerControl.MatchString(offer.Token) {
		writeError(w, failure(codeBadRequest, "token is not a job token"))
		return
	}
	if offer.MemberUID == "" || len(offer.MemberUID) > maxMemberUIDLen || providerControl.MatchString(offer.MemberUID) {
		writeError(w, failure(codeBadRequest, "member_uid is not a member's id"))
		return
	}
	if ex := s.state.executorSupervisor(); ex != nil {
		ex.board.hold(offer.JobID, offer.Token)
	}
	s.forwardBoard(w, r, "/exec/audience.offer", offer)
}

func (s *runnerServer) handleAudienceStop(w http.ResponseWriter, r *http.Request) {
	var stop audienceStop
	if !readBoardCall(w, r, &stop) {
		return
	}
	if e := checkAudienceIDs(stop.JobID, stop.TenantID); e != nil {
		writeError(w, e)
		return
	}
	s.forwardBoard(w, r, "/exec/audience.stop", stop)
}

// handleAudiencePage reads a public page; the executor refuses any address of
// this computer or its network.
func (s *runnerServer) handleAudiencePage(w http.ResponseWriter, r *http.Request) {
	var page audiencePage
	if !readBoardCall(w, r, &page) {
		return
	}
	if len(page.URL) > maxAudienceURLLen || !strings.HasPrefix(page.URL, "https://") && !strings.HasPrefix(page.URL, "http://") {
		writeError(w, failure(codeBadRequest, "url is not a web address"))
		return
	}
	s.forwardBoard(w, r, "/exec/audience.page", page)
}
