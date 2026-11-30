//go:build !windows

package main

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const ownSimulator = "0F1E2D3C-4B5A-6978-8796-A5B4C3D2E1F0"

func TestMobileDriveReachesTheHubFromTheLocalChannelOnly(t *testing.T) {
	hub := newFakeHub(t)
	cfg, st := localConfig(t)
	st.devices.allow(true)
	cfg.appiumBaseURL = hub.srv.URL
	f := newLocalExec(t)
	st.executor.publish(f.proc)
	ch := startLocalChannel(t.Context(), cfg, st, fastLocalTimings)
	t.Cleanup(ch.close)

	f.call("d-1", mobileDriveMethod, `{"method":"POST","path":"/session","body":{"capabilities":{"alwaysMatch":{"appium:udid":"`+ownSimulator+`"}}}}`)
	if body := f.answer("d-1").rest(t); body != hub.body {
		t.Fatalf("answer = %s", body)
	}
	f.call("d-2", mobileDriveMethod, `{"method":"GET","path":"/session/abc/screenshot"}`)
	f.answer("d-2").rest(t)
	if got := hub.requests(); strings.Join(got, ",") != "POST /session,GET /session/abc/screenshot" {
		t.Fatalf("the hub saw %v", got)
	}

	res := request(t, cfg, st, http.MethodPost, "/"+mobileDriveMethod, `{"method":"GET","path":"/sessions"}`)
	if res.status != http.StatusNotFound {
		t.Fatalf("over the tunnel it answered %d", res.status)
	}
}

func TestMobileDriveRefuses(t *testing.T) {
	hub := newFakeHub(t)
	s := driving(hub)
	for name, params := range map[string]string{
		"no document":        `[]`,
		"another method":     `{"method":"PUT","path":"/sessions"}`,
		"another path":       `{"method":"GET","path":"/status"}`,
		"a traversal":        `{"method":"GET","path":"/session/../x"}`,
		"a query":            `{"method":"GET","path":"/sessions?x=1"}`,
		"a phone":            `{"method":"POST","path":"/session","body":{"capabilities":{"alwaysMatch":{"appium:udid":"R58M123ABC"}}}}`,
		"an iPhone":          `{"method":"POST","path":"/session","body":{"capabilities":{"alwaysMatch":{"appium:udid":"00008030-001A2B3C4D5E6F70"}}}}`,
		"whichever there is": `{"method":"POST","path":"/session","body":{"capabilities":{"alwaysMatch":{}}}}`,
		"one of two":         `{"method":"POST","path":"/session","body":{"capabilities":{"alwaysMatch":{"appium:udid":"` + ownSimulator + `"},"firstMatch":[{}]}}}`,
		"the older spelling": `{"method":"POST","path":"/session","body":{"desiredCapabilities":{"udid":"R58M"},"capabilities":{"alwaysMatch":{"appium:udid":"` + ownSimulator + `"}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			w := serveDirect(s.driveMobile, params)
			if w.Code < 400 || !strings.Contains(w.Body.String(), codeBadRequest) {
				t.Fatalf("answered %d %s", w.Code, w.Body)
			}
		})
	}
	if got := hub.requests(); len(got) != 0 {
		t.Fatalf("the hub saw %v", got)
	}
}

func TestMobileDriveDoesNotStartAHubToEndASession(t *testing.T) {
	s := newRunnerServer(config{appiumBaseURL: "http://127.0.0.1:1"}, newState())
	w := serveDirect(s.driveMobile, `{"method":"DELETE","path":"/session/abc"}`)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "invalid session id") {
		t.Fatalf("answered %d %s", w.Code, w.Body)
	}
}

func serveDirect(h http.HandlerFunc, params string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(params)))
	return w
}

func driving(hub *fakeHub) *runnerServer {
	st := newState()
	st.devices.allow(true)
	return newRunnerServer(config{appiumBaseURL: hub.srv.URL}, st)
}

func TestMobileDriveTakesOnlyWhatWasChecked(t *testing.T) {
	own := `"appium:udid":"` + ownSimulator + `"`
	create := func(caps string) string {
		return `{"method":"POST","path":"/session","body":{"capabilities":{"alwaysMatch":{` + caps + `}}}}`
	}
	for name, params := range map[string]string{
		"a second spelling":       `{"method":"POST","path":"/session","body":{"capabilities":{"alwaysMatch":{` + own + `}},"Capabilities":{"alwaysMatch":{"appium:udid":"R58M"}}}}`,
		"a nested device":         create(own + `,"appium:options":{"udid":"00008110-001A2B3C4D5E6F78"}`),
		"a file of the computer":  create(own + `,"appium:app":"/Users/x/evil.app"`),
		"another driver":          create(own + `,"appium:webDriverAgentUrl":"http://10.0.0.9:8100"`),
		"an app opened with it":   create(own + `,"appium:bundleId":"com.apple.MobileSMS"`),
		"a value of another kind": create(own + `,"appium:noReset":{"a":1}`),
		"two devices":             create(own + `,"appium:udid":"R58M"`),
		"an unknown field":        `{"method":"GET","path":"/sessions","headers":{}}`,
		"two documents":           `{"method":"GET","path":"/sessions"}{}`,
		"an escaped path":         `{"method":"GET","path":"/session/s/%2e%2e/%2e%2e/status"}`,
		"a script":                `{"method":"POST","path":"/session/s/execute/sync","body":{"script":"mobile: shell","args":[]}}`,
		"a script's other field":  `{"method":"POST","path":"/session/s/execute/sync","body":{"script":"mobile: activeAppInfo","args":[{"appId":"a","x":1}]}}`,
		"a file":                  `{"method":"POST","path":"/session/s/appium/device/pull_file","body":{"path":"/x"}}`,
		"settings":                `{"method":"POST","path":"/session/s/appium/settings","body":{}}`,
		"an install from here":    `{"method":"POST","path":"/session/s/appium/device/install_app","body":{"appPath":"/Users/x/evil.app"}}`,
		"an install from a file":  `{"method":"POST","path":"/session/s/appium/device/install_app","body":{"appPath":"file:///evil.app"}}`,
		"a body it does not take": `{"method":"POST","path":"/session/s/element/e/click","body":{"x":1}}`,
		"a body on a read":        `{"method":"GET","path":"/session/s/source","body":{}}`,
		"deleting a part":         `{"method":"DELETE","path":"/session/s/window/rect"}`,
	} {
		t.Run(name, func(t *testing.T) {
			hub := newFakeHub(t)
			if w := serveDirect(driving(hub).driveMobile, params); w.Code < 400 || len(hub.requests()) != 0 {
				t.Fatalf("answered %d %s, and the hub saw %v", w.Code, w.Body, hub.requests())
			}
		})
	}
}

func TestMobileDriveMakesTheCallsTheToolsMake(t *testing.T) {
	hub := newFakeHub(t)
	s := driving(hub)
	for _, params := range []string{
		`{"method":"POST","path":"/session","body":{"capabilities":{"alwaysMatch":{"platformName":"iOS","appium:automationName":"XCUITest","appium:udid":"` + ownSimulator + `","appium:noReset":true,"appium:newCommandTimeout":360,"appium:platformVersion":"18.2"}}}}`,
		`{"method":"POST","path":"/session","body":{"capabilities":{"alwaysMatch":{"platformName":"Android","appium:automationName":"UiAutomator2","appium:udid":"emulator-5554","appium:autoGrantPermissions":true}}}}`,
		`{"method":"GET","path":"/sessions"}`,
		`{"method":"GET","path":"/session/s-1/screenshot"}`,
		`{"method":"GET","path":"/session/s-1/source"}`,
		`{"method":"GET","path":"/session/s-1/window/rect"}`,
		`{"method":"GET","path":"/session/s-1/alert/text"}`,
		`{"method":"POST","path":"/session/s-1/element","body":{"using":"xpath","value":"//a"}}`,
		`{"method":"POST","path":"/session/s-1/element/00-1/click","body":{}}`,
		`{"method":"POST","path":"/session/s-1/element/00-1/clear","body":{}}`,
		`{"method":"POST","path":"/session/s-1/element/00-1/value","body":{"text":"x"}}`,
		`{"method":"POST","path":"/session/s-1/actions","body":{"actions":[{"type":"pointer"}]}}`,
		`{"method":"POST","path":"/session/s-1/orientation","body":{"orientation":"PORTRAIT"}}`,
		`{"method":"POST","path":"/session/s-1/appium/device/press_keycode","body":{"keycode":4}}`,
		`{"method":"POST","path":"/session/s-1/appium/device/is_locked","body":{}}`,
		`{"method":"POST","path":"/session/s-1/appium/device/unlock","body":{}}`,
		`{"method":"POST","path":"/session/s-1/appium/device/install_app","body":{"appPath":"https://builds.example.com/a.apk?sig=1"}}`,
		`{"method":"POST","path":"/session/s-1/appium/device/activate_app","body":{"appId":"com.acme.demo"}}`,
		`{"method":"POST","path":"/session/s-1/appium/device/app_installed","body":{"appId":"a.b","bundleId":"a.b"}}`,
		`{"method":"POST","path":"/session/s-1/execute/sync","body":{"script":"mobile: activeAppInfo","args":[]}}`,
		`{"method":"DELETE","path":"/session/s-1"}`,
	} {
		if w := serveDirect(s.driveMobile, params); w.Code >= 400 {
			t.Fatalf("%s answered %d %s", params, w.Code, w.Body)
		}
	}
}

// The person's leave is kept here, and nothing the cloud or an agent sends
// changes it.
func TestMobileDriveNeedsThePersonsLeave(t *testing.T) {
	hub := newFakeHub(t)
	st := newState()
	s := newRunnerServer(config{appiumBaseURL: hub.srv.URL}, st)
	for _, params := range []string{
		`{"method":"GET","path":"/sessions"}`,
		`{"method":"POST","path":"/session","body":{"capabilities":{"alwaysMatch":{"appium:udid":"` + ownSimulator + `"}}}}`,
		`{"method":"GET","path":"/session/s-1/screenshot"}`,
	} {
		if w := serveDirect(s.driveMobile, params); w.Code < 400 || !strings.Contains(w.Body.String(), codeNotReady) {
			t.Fatalf("answered %d %s", w.Code, w.Body)
		}
	}
	if got := hub.requests(); len(got) != 0 {
		t.Fatalf("the hub saw %v", got)
	}
	// What is open may be ended all the same.
	if w := serveDirect(s.driveMobile, `{"method":"DELETE","path":"/session/s-1"}`); w.Code >= 400 {
		t.Fatalf("ending one answered %d %s", w.Code, w.Body)
	}

	readControl(t.Context(), bufio.NewReader(strings.NewReader(`{"type":"devices","allowed":true}`+"\n")), st)
	if !st.devicesAllowed() {
		t.Fatal("the person's yes did not arrive")
	}
	cfg, err := loadConfig([]byte(configWith(t, map[string]any{})))
	if err != nil || cfg.allowDevices {
		t.Fatalf("off is the default: %v %v", cfg.allowDevices, err)
	}
	if cfg, err = loadConfig([]byte(configWith(t, map[string]any{"allow_devices": true}))); err != nil || !cfg.allowDevices {
		t.Fatalf("allowed at the start: %v %v", cfg.allowDevices, err)
	}
}

func TestSwitchingDevicesOffEndsWhatAgentsHaveOpen(t *testing.T) {
	hub := newFakeHub(t)
	s := driving(hub)
	s.state.devices.end = s.endDriven
	s.state.devices.used("s-1")
	readControl(t.Context(), bufio.NewReader(strings.NewReader(`{"type":"devices","allowed":false}`+"\n")), s.state)
	deadline := time.Now().Add(5 * time.Second)
	for len(s.state.devices.ids()) > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := strings.Join(hub.requests(), ","); !strings.Contains(got, "DELETE /session/s-1") {
		t.Fatalf("the hub saw %v", got)
	}
	if len(s.state.devices.ids()) > 0 {
		t.Fatal("it still counts as open")
	}
}

// Only a hub nothing listens for holds no session: one that is slow or answers
// nonsense is asked, and its session stays somebody's to end.
func TestEndingASessionOfAHubThatDoesNotAnswerIsNotForgotten(t *testing.T) {
	hub := newFakeHub(t)
	hub.status, hub.body = http.StatusInternalServerError, `{"value":{"error":"unknown error","message":"busy"}}`
	s := driving(hub)
	s.state.devices.used("s-1")
	if w := serveDirect(s.driveMobile, `{"method":"DELETE","path":"/session/s-1"}`); w.Code != http.StatusInternalServerError {
		t.Fatalf("answered %d %s", w.Code, w.Body)
	}
	if got := strings.Join(hub.requests(), ","); got != "DELETE /session/s-1" {
		t.Fatalf("the hub saw %s", got)
	}
	if len(s.state.devices.ids()) != 1 {
		t.Fatal("the session was forgotten")
	}
	s.endDriven("s-1")
	if len(s.state.devices.ids()) != 1 {
		t.Fatal("the session was forgotten when it was switched off")
	}

	hub.srv.Close()
	if w := serveDirect(s.driveMobile, `{"method":"DELETE","path":"/session/s-1"}`); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "invalid session id") {
		t.Fatalf("answered %d %s", w.Code, w.Body)
	}
	if len(s.state.devices.ids()) != 0 {
		t.Fatal("a hub that is gone still holds it")
	}
}

// Whose an app is cannot be known for sure, so no call empties or removes one.
func TestMobileDriveNeitherEmptiesNorRemovesAnApp(t *testing.T) {
	hub := newFakeHub(t)
	s := driving(hub)
	var calls []string
	for _, script := range []string{"mobile: clearApp", "mobile: removeApp", "mobile: uninstallApp", "mobile: resetApp", "mobile: shell", "mobile: clearKeychains"} {
		calls = append(calls, `{"method":"POST","path":"/session/s/execute/sync","body":{"script":"`+script+`","args":[{"bundleId":"a.b"}]}}`,
			`{"method":"POST","path":"/session/s/execute/sync","body":{"script":"`+script+`","args":[{"appId":"a.b"}]}}`)
	}
	for _, path := range []string{"/appium/device/remove_app", "/appium/device/uninstall_app", "/appium/app/reset", "/appium/app/close"} {
		calls = append(calls, `{"method":"POST","path":"/session/s`+path+`","body":{"appId":"a.b","bundleId":"a.b"}}`)
	}
	for _, reset := range []string{"appium:fullReset", "appium:app", "appium:bundleId", "appium:appPackage", "appium:uninstallOtherPackages"} {
		calls = append(calls, `{"method":"POST","path":"/session","body":{"capabilities":{"alwaysMatch":{"appium:udid":"`+ownSimulator+`","`+reset+`":true}}}}`)
	}
	for _, params := range calls {
		if w := serveDirect(s.driveMobile, params); w.Code < 400 {
			t.Errorf("%s answered %d", params, w.Code)
		}
	}
	if got := hub.requests(); len(got) != 0 {
		t.Fatalf("the hub saw %v", got)
	}
}
