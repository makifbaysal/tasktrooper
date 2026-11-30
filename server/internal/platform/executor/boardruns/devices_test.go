package boardruns

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
)

// fakeHub is this computer's Appium behind its runner.
type fakeHub struct {
	inventory string
	sessions  string
	fails     string          // a path that is answered with an error
	apps      map[string]bool // what is installed
	seen      []string
	bodies    []string
}

func (f *fakeHub) RoundTrip(req *http.Request) (*http.Response, error) {
	status, answer := http.StatusOK, `{"value":null}`
	if strings.HasSuffix(req.URL.Path, devicesMethod) {
		answer = f.inventory
	} else {
		var call struct {
			Method, Path string
			Body         json.RawMessage
		}
		raw, _ := io.ReadAll(req.Body)
		_ = json.Unmarshal(raw, &call)
		f.seen = append(f.seen, call.Method+" "+call.Path)
		f.bodies = append(f.bodies, string(call.Body))
		var app struct{ AppID string }
		_ = json.Unmarshal(call.Body, &app)
		switch {
		case f.fails != "" && strings.HasSuffix(call.Path, f.fails):
			status, answer = http.StatusInternalServerError, `{"value":{"error":"x","message":"no"}}`
		case call.Path == "/sessions":
			answer = f.sessions
		case call.Path == "/session":
			answer = `{"value":{"sessionId":"s-1"}}`
		case strings.HasSuffix(call.Path, "/app_installed"):
			answer = `{"value":false}`
			if f.apps[app.AppID] {
				answer = `{"value":true}`
			}
		}
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(answer)), Request: req}, nil
}

func (f *fakeHub) cleared() (n int) {
	for _, b := range f.bodies {
		if strings.Contains(b, "clearApp") {
			n++
		}
	}
	return n
}

const simulator = "0F1E2D3C-4B5A-6978-8796-A5B4C3D2E1F0"

func as(company string) context.Context {
	return withOpener(context.Background(), opener{company: company, app: func() string { return "com.acme.demo" }})
}

func phoneDrive(t *testing.T, f *fakeHub) *drive {
	d := newDrive(f, filepath.Join(t.TempDir(), "sessions.json"))
	d.change(func(k *driveState) { k.Sessions = []driveSession{{ID: "s-1", UDID: simulator}} })
	return d
}

func TestOnlyWhatARunInstalledIsEverCleared(t *testing.T) {
	t.Run("a run installed it", func(t *testing.T) {
		f := &fakeHub{apps: map[string]bool{}}
		d := phoneDrive(t, f)
		require.True(t, d.installing(as("a"), "s-1"))
		f.apps["com.acme.demo"] = true
		require.Empty(t, d.clear(as("a"), "s-1", simulator))
		require.Zero(t, f.cleared())
		require.Empty(t, d.clear(as("b"), "s-1", simulator))
		require.Equal(t, 1, f.cleared())
	})
	t.Run("the person had it", func(t *testing.T) {
		f := &fakeHub{apps: map[string]bool{"com.acme.demo": true}}
		d := phoneDrive(t, f)
		require.True(t, d.installing(as("a"), "s-1"))
		require.NotEmpty(t, d.clear(as("b"), "s-1", simulator))
		require.Zero(t, f.cleared())
	})
	t.Run("nothing can be said of it", func(t *testing.T) {
		d := phoneDrive(t, &fakeHub{fails: "/app_installed"})
		require.False(t, d.installing(as("a"), "s-1"))
	})
	require.True(t, systemApp("com.apple.MobileSMS"))
	require.False(t, systemApp("com.applesauce.demo"))
}

func TestADeviceSomebodyUsesIsNotFree(t *testing.T) {
	for sessions, want := range map[string][2]bool{
		`{"value":[]}`: {true, true},
		`{"value":[{"id":"x","capabilities":{"udid":"` + simulator + `"}}]}`: {false, true},
		`{"value":[{"id":"x","capabilities":{"udid":"another"}}]}`:           {true, true},
		`{"value":[{"id":"x"}]}`: {false, true},
		`{"value":null}`:         {false, false},
	} {
		d := newDrive(&fakeHub{sessions: sessions}, filepath.Join(t.TempDir(), "sessions.json"))
		free, known := d.free(context.Background(), simulator)
		require.Equal(t, want, [2]bool{free, known}, sessions)
	}
}

func TestAnEndThatFailedIsKept(t *testing.T) {
	f := &fakeHub{fails: "/s-1"}
	d := phoneDrive(t, f)
	d.end("s-1")
	require.Len(t, d.ending(), 1)
	f.fails = ""
	d.retry(context.Background())
	require.Empty(t, d.ending())
	require.Equal(t, []string{"DELETE /session/s-1", "DELETE /session/s-1"}, f.seen)
}

func TestARunHasDeviceToolsOnlyWithItsPersonsLeave(t *testing.T) {
	state := func(appium string) string {
		return `{"ios":[{"udid":"` + simulator + `","state":"Booted"}],"capabilities":{"ios_simulators":{"available":true},"appium":` + appium + `}}`
	}
	for _, c := range []struct {
		appium string
		grant  *localrun.Mobile
		tools  int
		off    bool
	}{
		{`{"configured":true,"reachable":true,"local_drive":true}`, &localrun.Mobile{Tools: []string{launchTool}}, 1, false},
		{`{"configured":true,"reachable":true,"local_drive":true}`, nil, 0, false},
		{`{"configured":true,"reachable":true}`, &localrun.Mobile{Tools: []string{launchTool}}, 0, false},
		{`{"configured":true,"reachable":true,"devices_off":true}`, &localrun.Mobile{Tools: []string{launchTool}}, 0, true},
	} {
		s, _, run := cloudService(t, func(string, string, int) (string, any) { return "ok", struct{}{} })
		s.devices = newDevices(&fakeHub{inventory: state(c.appium)}, t.TempDir())
		ses := newSession(s, run("t"), localrun.Claim{Mobile: c.grant})
		require.Len(t, ses.deviceTools(context.Background()), c.tools, c.appium)
		require.Equal(t, c.off, ses.NoUIEvidence() != "", c.appium)
	}
}
