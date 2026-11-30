package executorapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/makifbaysal/tasktrooper/server/internal/adapter/runner"
	"github.com/makifbaysal/tasktrooper/server/internal/application/executor"
	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
)

type fakeLocalCalls struct {
	call  *runner.LocalCall
	reply string
}

func (f *fakeLocalCalls) Next(context.Context, time.Duration) (runner.LocalCall, bool) {
	if f.call == nil {
		return runner.LocalCall{}, false
	}
	return *f.call, true
}

func (f *fakeLocalCalls) Reply(id string, _ int, _ string, body io.Reader) error {
	if id != "c1" {
		return runner.ErrNoSuchCall
	}
	raw, _ := io.ReadAll(body)
	f.reply = string(raw)
	return nil
}

type fakeBoardRuns struct{ err error }

func (f *fakeBoardRuns) Offer(localrun.Offer) error { return f.err }
func (f *fakeBoardRuns) Stop(localrun.Stop)         {}

func (s *HandlerSuite) TestLocalAndBoardRoutes() {
	calls, board := &fakeLocalCalls{}, &fakeBoardRuns{}
	server := httptest.NewServer(NewHandler(s.svc, Options{Token: testToken, Local: calls, Board: board}))
	defer server.Close()
	s.server.Close()
	s.server = server
	ctx := context.Background()
	offer := localrun.Offer{RunID: "r", TenantID: "t", BaseURL: "https://x", Token: "k"}

	resp := s.request(ctx, http.MethodPost, PathLocalNext, "", map[string]int{"max_wait_ms": 1})
	s.Equal(http.StatusUnauthorized, resp.StatusCode)
	resp = s.request(ctx, http.MethodPost, PathLocalNext, testToken, map[string]int{"max_wait_ms": 1})
	s.Equal(http.StatusNoContent, resp.StatusCode)
	calls.call = &runner.LocalCall{CallID: "c1", Method: "git.status", Params: json.RawMessage(`{}`)}
	resp = s.request(ctx, http.MethodPost, PathLocalNext, testToken, map[string]int{"max_wait_ms": 1})
	body, _ := io.ReadAll(resp.Body)
	s.JSONEq(`{"call_id":"c1","method":"git.status","params":{}}`, string(body))

	for id, want := range map[string]int{"c1": http.StatusOK, "c2": http.StatusBadRequest} {
		req, err := http.NewRequest(http.MethodPost, server.URL+PathLocalReply+id, http.NoBody)
		s.Require().NoError(err)
		req.Header.Set("Authorization", "Bearer "+testToken)
		resp = s.do(req)
		s.Equal(http.StatusBadRequest, resp.StatusCode, "a reply names the runner's status")
		req = req.Clone(ctx)
		req.Header.Set("X-Runner-Status", "200")
		s.Equal(want, s.do(req).StatusCode)
	}

	s.Equal(http.StatusOK, s.request(ctx, http.MethodPost, PathBoardOffer, testToken, offer).StatusCode)
	s.Equal(http.StatusOK, s.request(ctx, http.MethodPost, PathBoardStop, testToken, localrun.Stop{RunID: "unknown"}).StatusCode)
	board.err = errors.New("base_url is not an address")
	s.Equal(executor.CodeBadRequest, s.errorOf(s.request(ctx, http.MethodPost, PathBoardOffer, testToken, offer)).Code)
	board.err = localrun.ErrNotNow
	s.Equal(executor.CodeNotReady, s.errorOf(s.request(ctx, http.MethodPost, PathBoardOffer, testToken, offer)).Code, "an offer to send again is not withdrawn")
}

func (s *HandlerSuite) TestBoardRoutesNeedADataDirectory() {
	resp := s.request(context.Background(), http.MethodPost, PathBoardOffer, testToken, map[string]string{})
	s.Equal(http.StatusNotFound, resp.StatusCode)
}

func (s *HandlerSuite) do(req *http.Request) *http.Response {
	resp, err := http.DefaultClient.Do(req)
	s.Require().NoError(err)
	return resp
}
