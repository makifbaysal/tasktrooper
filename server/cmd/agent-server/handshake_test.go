package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

const (
	handshakeProbe = "AGENT_SERVER_HANDSHAKE_PROBE"
	probeKey       = "probe-api-key-7d1f"
	probeCipherKey = "probe-cipher-key-90ab"
	probeDSN       = "postgres://u:probe-dsn-password@127.0.0.1:1/x"
)

// HandshakeSuite looks at a process booted over stdin from outside, the way
// any other program of the same user can.
type HandshakeSuite struct {
	suite.Suite
}

func TestHandshakeSuite(t *testing.T) {
	suite.Run(t, new(HandshakeSuite))
}

func probeLine() string {
	return fmt.Sprintf(`{"server_api_key":%q,"mcp_secrets_key":%q,"database_url":%q}`, probeKey, probeCipherKey, probeDSN)
}

// TestHandshakeProbeHelper is the subprocess body: the server's own boot, then
// a child that inherits everything, as the embedded Postgres does.
func TestHandshakeProbeHelper(t *testing.T) {
	if os.Getenv(handshakeProbe) == "" {
		t.Skip("subprocess body for HandshakeSuite")
	}
	stdin := bufio.NewReaderSize(os.Stdin, maxSecretsLine)
	cfg, err := bootConfig(stdin)
	if err != nil {
		fmt.Println("CONFIG_ERROR", err)
		os.Exit(1)
	}
	got := cfg.Options
	fmt.Println("CONFIG_OK", got.APIKey == probeKey && got.SecretsKey == probeCipherKey && got.PostgresDSN == probeDSN)
	child := exec.Command(os.Args[0], "-test.run=TestPrintEnvHelper")
	child.Env = append(os.Environ(), "PRINT_ENV_HELPER=1")
	out, err := child.Output()
	fmt.Println("CHILD_ENV_OK", err == nil && bytes.Contains(out, []byte("PRINT_ENV_HELPER=1")) && !containsSecret(string(out)))
	fmt.Println("READY")
	<-stdinClosed(true, stdin)
	fmt.Println("STDIN_CLOSED")
	os.Exit(0)
}

func TestPrintEnvHelper(t *testing.T) {
	if os.Getenv("PRINT_ENV_HELPER") == "" {
		t.Skip("subprocess body for HandshakeSuite")
	}
	for _, entry := range os.Environ() {
		fmt.Println(entry)
	}
	os.Exit(0)
}

func containsSecret(s string) bool {
	return strings.Contains(s, probeKey) || strings.Contains(s, probeCipherKey) || strings.Contains(s, "probe-dsn-password")
}

// whatOthersSee is a process's argv and environment as the OS shows them to
// another process of the same user.
func whatOthersSee(pid int) (string, error) {
	if runtime.GOOS == "linux" {
		env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
		if err != nil {
			return "", err
		}
		argv, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		return string(env) + string(argv), err
	}
	out, err := exec.Command("ps", "eww", "-p", strconv.Itoa(pid)).Output()
	return string(out), err
}

func (s *HandshakeSuite) TestNeitherTheProcessNorItsChildShowsASecret() {
	if runtime.GOOS == "windows" {
		s.T().Skip("no command here prints another process's environment")
	}
	cmd := exec.Command(os.Args[0], "-test.run=TestHandshakeProbeHelper")
	cmd.Env = append(os.Environ(), handshakeProbe+"=1", secretsOnStdinVar+"=1")
	stdin, err := cmd.StdinPipe()
	s.Require().NoError(err)
	stdout, err := cmd.StdoutPipe()
	s.Require().NoError(err)
	s.Require().NoError(cmd.Start())
	defer func() { _ = cmd.Process.Kill() }()

	_, err = stdin.Write([]byte(probeLine() + "\n"))
	s.Require().NoError(err)
	lines := bufio.NewScanner(stdout)
	seen := map[string]bool{}
	for lines.Scan() && lines.Text() != "READY" {
		seen[lines.Text()] = true
	}
	s.True(seen["CONFIG_OK true"], "the secrets did not arrive: %v", seen)
	s.True(seen["CHILD_ENV_OK true"], "a child inherited a secret")

	visible, err := whatOthersSee(cmd.Process.Pid)
	s.Require().NoError(err)
	if !strings.Contains(visible, handshakeProbe+"=1") {
		s.T().Skip("this OS does not show the environment block, so it proves nothing here")
	}
	s.False(containsSecret(visible), "a secret is readable from outside the process")

	s.Require().NoError(stdin.Close())
	closed := false
	for lines.Scan() {
		closed = closed || lines.Text() == "STDIN_CLOSED"
	}
	s.NoError(cmd.Wait())
	s.True(closed, "the pipe must keep telling the server that its parent is gone")
}

func (s *HandshakeSuite) TestTheLineWinsOverAnExportedVariable() {
	env := fakeEnv(map[string]string{
		secretsOnStdinVar: "1", "SERVER_API_KEY": "exported", "MCP_SECRETS_KEY": "exported",
		"DATABASE_URL": "postgres://elsewhere", "PORT": "0",
	})
	getenv, err := bootGetenv(env, bufio.NewReader(strings.NewReader(`{"server_api_key":"a","mcp_secrets_key":"b"}`+"\n")))
	s.Require().NoError(err)

	s.Equal("a", getenv("SERVER_API_KEY"))
	s.Equal("b", getenv("MCP_SECRETS_KEY"))
	s.Empty(getenv("DATABASE_URL"))
	s.Equal("0", getenv("PORT"))
}

func (s *HandshakeSuite) TestWithoutTheSwitchTheEnvironmentStillWorksAndStdinIsUntouched() {
	stdin := bufio.NewReader(strings.NewReader("not for us\n"))

	getenv, err := bootGetenv(fakeEnv(validEnv()), stdin)

	s.Require().NoError(err)
	s.Equal("local-dev-key", getenv("SERVER_API_KEY"))
	s.Zero(stdin.Buffered())
}

func (s *HandshakeSuite) TestAnOldParentThatWritesNoLineGetsAClearError() {
	_, err := bootGetenv(fakeEnv(map[string]string{secretsOnStdinVar: "1"}), bufio.NewReader(strings.NewReader("")))

	s.ErrorContains(err, secretsOnStdinVar)
}

func (s *HandshakeSuite) TestABrokenLineIsRefusedWithoutBeingQuoted() {
	for _, line := range []string{"topsecret", `{"server_api_key": topsecret}`, strings.Repeat("topsecret", maxSecretsLine)} {
		_, err := bootGetenv(fakeEnv(map[string]string{secretsOnStdinVar: "1"}),
			bufio.NewReaderSize(strings.NewReader(line+"\n"), maxSecretsLine))

		s.Require().Error(err)
		s.NotContains(err.Error(), "topsecret")
	}
}

func (s *HandshakeSuite) TestMissingKeysOnTheLineAreRefused() {
	getenv, err := bootGetenv(fakeEnv(map[string]string{secretsOnStdinVar: "1", "SERVER_API_KEY": "exported"}),
		bufio.NewReader(strings.NewReader("{}\n")))
	s.Require().NoError(err)

	_, err = optionsFromEnv(getenv)

	s.ErrorContains(err, "SERVER_API_KEY")
}

// A server started with the keys in its environment must not hand them to the
// embedded Postgres, which outlives the rest of the boot.
func (s *HandshakeSuite) TestKeysFromTheEnvironmentAreDroppedBeforeAnyChild() {
	for name, value := range validEnv() {
		s.T().Setenv(name, value)
	}

	cfg, err := bootConfig(bufio.NewReader(strings.NewReader("")))

	s.Require().NoError(err)
	s.Equal("local-dev-key", cfg.Options.APIKey)
	s.NotEmpty(cfg.Options.SecretsKey)
	for name := range validEnv() {
		s.Empty(os.Getenv(name), name)
	}
}
