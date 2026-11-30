package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
)

// mobileDriveMethod is one Appium call of a board run this computer carries
// out. The executor beside this runner makes it, over the local channel only,
// and only while the person allows it (state.devices). What an agent asked for
// never reaches the hub as it was written: the path is one of a list, and the
// body is made anew from the fields that path takes.
const mobileDriveMethod = "mobile.drive"

// driveIdle is when a session nobody calls is the hub's to have ended
// (newCommandTimeout).
const driveIdle = 7 * time.Minute

const devicesOffMessage = "agents may not use simulators and emulators on this computer; the person can allow it in the app's settings"

type mobileDriveParams struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body,omitempty"`
}

// driveSessions is whether agents may use this computer's devices, and the
// sessions they have open.
type driveSessions struct {
	mu      sync.Mutex
	allowed bool
	open    map[string]time.Time
	said    int
	sweep   *time.Timer
	end     func(id string) // set once, at startup
}

// allow is the person's decision. Off ends what agents have open.
func (d *driveSessions) allow(on bool) {
	d.mu.Lock()
	d.allowed = on
	d.mu.Unlock()
	if on || d.end == nil {
		return
	}
	for _, id := range d.ids() {
		go d.end(id)
	}
}

func (d *driveSessions) isAllowed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.allowed
}

func (d *driveSessions) used(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.open == nil {
		d.open = map[string]time.Time{}
	}
	d.open[id] = time.Now()
	d.sayLocked()
}

// touch keeps a session that is open from lapsing.
func (d *driveSessions) touch(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.open[id]; ok {
		d.open[id] = time.Now()
	}
}

func (d *driveSessions) ended(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.open, id)
	d.sayLocked()
}

func (d *driveSessions) ids() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, 0, len(d.open))
	for id := range d.open {
		out = append(out, id)
	}
	return out
}

// sayLocked tells the desktop app, which reads this log, how many there are.
func (d *driveSessions) sayLocked() {
	for id, at := range d.open {
		if time.Since(at) >= driveIdle {
			delete(d.open, id)
		}
	}
	if n := len(d.open); n != d.said {
		d.said = n
		log.Info().Int("count", n).Msg("devices in use by agents")
	}
	if d.sweep != nil {
		d.sweep.Stop()
		d.sweep = nil
	}
	if len(d.open) > 0 {
		d.sweep = time.AfterFunc(time.Minute, func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.sayLocked()
		})
	}
}

func (s *runnerServer) driveMobile(w http.ResponseWriter, r *http.Request) {
	raw, readErr := readBody(r)
	if readErr != nil {
		writeError(w, readErr)
		return
	}
	var p mobileDriveParams
	if err := strictly(raw, &p); err != nil {
		writeError(w, failure(codeBadRequest, "the params are not the expected document: %v", err))
		return
	}
	session, body, err := driveCall(p)
	if err != nil {
		writeError(w, failure(codeBadRequest, "%v", err))
		return
	}
	// What is open may always be ended.
	if p.Method != http.MethodDelete && !s.state.devices.isAllowed() {
		writeError(w, failure(codeNotReady, "%s", devicesOffMessage))
		return
	}
	if p.Method == http.MethodDelete && hubGone(r.Context(), s.cfg.appiumBaseURL) {
		// A hub that is not running holds no session, and is not started to say so.
		s.state.devices.ended(session)
		writeJSON(w, http.StatusNotFound, map[string]any{"value": map[string]string{
			"error": "invalid session id", "message": "invalid session id: the hub is not running"}})
		return
	}
	switch {
	case p.Path == "/sessions":
		// Appium 3's own place for it; before that it was the plain one.
		got := s.hubCall(r.Context(), http.MethodGet, "/appium/sessions", nil)
		if got.status == http.StatusNotFound {
			got = s.hubCall(r.Context(), http.MethodGet, "/sessions", nil)
		}
		got.send(w)
	case p.Path == "/session":
		got := s.hubCall(r.Context(), p.Method, p.Path, body)
		id := sessionIn(got)
		if id != "" {
			s.state.devices.used(id)
		}
		got.send(w)
		if id != "" && !s.state.devices.isAllowed() {
			s.endDriven(id) // switched off while it was made
		}
	case p.Method == http.MethodDelete:
		got := s.hubCall(r.Context(), p.Method, p.Path, nil)
		if got.status < 300 || strings.Contains(got.body.String(), "invalid session id") {
			s.state.devices.ended(session)
		}
		got.send(w)
	default:
		s.state.devices.touch(session)
		s.proxyAppium(w, hubRequest(r.Context(), p.Method, p.Path, body))
	}
}

// hubGone reports that nothing listens where the hub would, so that it holds no
// session. One that is slow or broken still may.
func hubGone(ctx context.Context, base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" {
		return false
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	ctx, cancel := context.WithTimeout(ctx, appiumStatusTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err == nil {
		_ = conn.Close()
		return false
	}
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, wsaConnRefused)
}

// wsaConnRefused is what Windows calls it.
const wsaConnRefused = syscall.Errno(10061)

// endDriven ends one session agents have open.
func (s *runnerServer) endDriven(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !hubGone(ctx, s.cfg.appiumBaseURL) {
		if got := s.hubCall(ctx, http.MethodDelete, "/session/"+id, nil); got.status >= 300 && !strings.Contains(got.body.String(), "invalid session id") {
			log.Warn().Int("status", got.status).Msg("a device session could not be ended")
			return
		}
	}
	s.state.devices.ended(id)
}

func hubRequest(ctx context.Context, method, path string, body []byte) *http.Request {
	req, err := http.NewRequestWithContext(ctx, method, "http://runner"+appiumPrefix+path, bytes.NewReader(body))
	if err != nil {
		// Every path is one of the list, so it makes a URL.
		req = &http.Request{Method: method, URL: &url.URL{Path: "/"}, Header: http.Header{}, Body: http.NoBody}
		req = req.WithContext(ctx)
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

// hubAnswer is an answer looked at before it is passed on.
type hubAnswer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (a *hubAnswer) Header() http.Header { return a.header }

func (a *hubAnswer) WriteHeader(status int) {
	if a.status == 0 {
		a.status = status
	}
}

func (a *hubAnswer) Write(p []byte) (int, error) {
	a.WriteHeader(http.StatusOK)
	return a.body.Write(p)
}

func (a *hubAnswer) send(w http.ResponseWriter) {
	for key, values := range a.header {
		w.Header()[key] = values
	}
	w.WriteHeader(a.status)
	_, _ = w.Write(a.body.Bytes())
}

func (s *runnerServer) hubCall(ctx context.Context, method, path string, body []byte) *hubAnswer {
	out := &hubAnswer{header: http.Header{}}
	s.proxyAppium(out, hubRequest(ctx, method, path, body))
	out.WriteHeader(http.StatusOK)
	return out
}

func sessionIn(a *hubAnswer) string {
	var doc struct {
		Value struct {
			SessionID string `json:"sessionId"`
		} `json:"value"`
		SessionID string `json:"sessionId"`
	}
	if a.status >= 300 || json.Unmarshal(a.body.Bytes(), &doc) != nil {
		return ""
	}
	id := doc.Value.SessionID
	if id == "" {
		id = doc.SessionID
	}
	if !driveID.MatchString(id) {
		return ""
	}
	return id
}

// strictly decodes one document that has no field out does not name.
func strictly(raw []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("there is more than one document")
	}
	return nil
}

var (
	driveID      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	driveSession = regexp.MustCompile(`^/session/([A-Za-z0-9_-]{1,128})(/[a-z_/]+|/element/[A-Za-z0-9_.-]{1,128}/(?:click|clear|value))?$`)
	driveElement = regexp.MustCompile(`^/element/[A-Za-z0-9_.-]{1,128}/(click|clear|value)$`)
	driveApp     = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,255}$`)
	driveVersion = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,3}){0,2}$`)

	errDrivePath = errors.New("that is no Appium call a run makes")
	errDriveBody = errors.New("that is not what this Appium call takes")
)

// driveField says whether a field's value is one its call takes.
type driveField func(v any) bool

func text(v any) bool    { _, ok := v.(string); return ok }
func number(v any) bool  { _, ok := v.(json.Number); return ok }
func boolean(v any) bool { _, ok := v.(bool); return ok }
func list(v any) bool    { _, ok := v.([]any); return ok }
func named(re *regexp.Regexp) driveField {
	return func(v any) bool { s, ok := v.(string); return ok && re.MatchString(s) }
}
func one(of ...string) driveField {
	return func(v any) bool { s, ok := v.(string); return ok && slices.Contains(of, s) }
}

// download keeps an install to a build that is fetched: a file of this
// computer is not the run's to put on a device.
func download(v any) bool {
	s, _ := v.(string)
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

// script arguments: none, or the app they are about.
func appArgs(v any) bool {
	args, ok := v.([]any)
	if !ok || len(args) > 1 {
		return false
	}
	for _, a := range args {
		doc, ok := a.(map[string]any)
		if !ok || !takes(doc, map[string]driveField{"appId": named(driveApp), "bundleId": named(driveApp)}) {
			return false
		}
	}
	return true
}

var (
	driveGets  = []string{"/screenshot", "/source", "/window/rect", "/alert/text"}
	drivePosts = map[string]map[string]driveField{
		"/element":                     {"using": one("id", "xpath", "accessibility id", "-android uiautomator"), "value": text},
		"/element/click":               {},
		"/element/clear":               {},
		"/element/value":               {"text": text},
		"/actions":                     {"actions": list},
		"/orientation":                 {"orientation": one("PORTRAIT", "LANDSCAPE")},
		"/appium/device/press_keycode": {"keycode": number},
		"/appium/device/is_locked":     {},
		"/appium/device/unlock":        {},
		"/appium/device/install_app":   {"appPath": download},
		"/appium/device/activate_app":  {"appId": named(driveApp)},
		"/appium/device/app_installed": {"appId": named(driveApp), "bundleId": named(driveApp)},
		"/execute/sync":                {"script": one("mobile: activeAppInfo", "mobile: getCurrentPackage", "mobile: clearApp"), "args": appArgs},
	}
	driveCaps = map[string]driveField{
		"platformName":                one("iOS", "Android"),
		"appium:automationName":       one("XCUITest", "UiAutomator2"),
		"appium:udid":                 func(v any) bool { return named(simulatorUDID)(v) || named(emulatorSerial)(v) },
		"appium:platformVersion":      named(driveVersion),
		"appium:noReset":              boolean,
		"appium:autoGrantPermissions": boolean,
		"appium:newCommandTimeout":    number,
	}
)

func takes(doc map[string]any, fields map[string]driveField) bool {
	for key, v := range doc {
		ok, known := fields[key], false
		if ok != nil {
			known = ok(v)
		}
		if !known {
			return false
		}
	}
	return true
}

// driveCall is the session a call is about and its body made anew; an error is
// a call no run makes. A map's keys are exact and its last one wins, so what
// was checked is what is sent.
func driveCall(p mobileDriveParams) (session string, body []byte, err error) {
	if p.Method == http.MethodGet && p.Path == "/sessions" && !hasBody(p.Body) {
		return "", nil, nil
	}
	if p.Method == http.MethodPost && p.Path == "/session" {
		body, err = driveCreate(p.Body)
		return "", body, err
	}
	m := driveSession.FindStringSubmatch(p.Path)
	if m == nil {
		return "", nil, errDrivePath
	}
	session, rest := m[1], m[2]
	switch p.Method {
	case http.MethodDelete:
		if rest == "" && !hasBody(p.Body) {
			return session, nil, nil
		}
	case http.MethodGet:
		if slices.Contains(driveGets, rest) && !hasBody(p.Body) {
			return session, nil, nil
		}
	case http.MethodPost:
		if e := driveElement.FindStringSubmatch(rest); e != nil {
			rest = "/element/" + e[1]
		} else if strings.HasPrefix(rest, "/element/") {
			return "", nil, errDrivePath
		}
		fields, ok := drivePosts[rest]
		if !ok {
			return "", nil, errDrivePath
		}
		doc := map[string]any{}
		if hasBody(p.Body) && (strictly(p.Body, &doc) != nil || doc == nil) {
			return "", nil, errDriveBody
		}
		if !takes(doc, fields) {
			return "", nil, errDriveBody
		}
		body, err = json.Marshal(doc)
		return session, body, err
	}
	return "", nil, errDrivePath
}

func hasBody(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// driveCreate keeps a run on this computer's own simulators and emulators, off
// a phone that happens to be plugged in, and to the capabilities it needs.
func driveCreate(raw json.RawMessage) ([]byte, error) {
	refused := errors.New("a session is for one of this computer's simulators or emulators, with nothing else asked for")
	var doc, inner map[string]json.RawMessage
	var caps map[string]any
	if strictly(raw, &doc) != nil || len(doc) != 1 || strictly(doc["capabilities"], &inner) != nil ||
		len(inner) != 1 || strictly(inner["alwaysMatch"], &caps) != nil {
		return nil, refused
	}
	if caps["appium:udid"] == nil || !takes(caps, driveCaps) {
		return nil, refused
	}
	return json.Marshal(map[string]any{"capabilities": map[string]any{"alwaysMatch": caps}})
}

func (s *state) devicesAllowed() bool { return s != nil && s.devices.isAllowed() }
