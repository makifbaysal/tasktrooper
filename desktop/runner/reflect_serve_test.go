package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
)

// reflectServeEnv makes this test binary the runner a test of the agent-server
// talks to (internal/application/reflection/runner_test.go): the real handler
// on loopback, its address on stdout. Its value is the control plane's URL.
const reflectServeEnv = "TT_TEST_SERVE_REFLECT"

func serveReflect(controlPlane string) int {
	cfg := config{
		runnerURL: controlPlane + "/internal/runner/", runnerToken: "runner-token", tenantID: os.Getenv("TT_TEST_TENANT"),
		memberUID: "owner", claudeBin: os.Getenv("TT_TEST_CLAUDE"), runnerDataDir: os.Getenv("TT_TEST_DATA"), workspaceDir: os.TempDir(),
	}
	st := newState()
	st.reflection.setAccepted(os.Getenv("TT_TEST_ACCEPTED") == "1")
	st.setPreflight([]byte(`{"ready":true,"items":[]}`))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 1
	}
	fmt.Println("http://" + ln.Addr().String())
	_ = http.Serve(ln, newRunnerServer(cfg, st).handler())
	return 0
}
