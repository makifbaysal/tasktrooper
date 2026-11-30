package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
)

const (
	secretsOnStdinVar = "SECRETS_ON_STDIN"
	maxSecretsLine    = 64 << 10
)

// bootSecrets is the one JSON line a parent writes on stdin when it sets
// SECRETS_ON_STDIN=1. Any process of the same user can read another's initial
// environment and argv, and unsetting a variable afterwards does not change
// that; what comes through the pipe is in neither.
type bootSecrets struct {
	ServerAPIKey  string `json:"server_api_key"`
	MCPSecretsKey string `json:"mcp_secrets_key"`
	DatabaseURL   string `json:"database_url,omitempty"`
}

// bootGetenv is getenv, with the secrets taken from stdin when the parent says
// they are there: from the line alone then, so a variable exported in the shell
// that launched the parent cannot stand in for one.
func bootGetenv(getenv func(string) string, stdin *bufio.Reader) (func(string) string, error) {
	if getenv(secretsOnStdinVar) != "1" {
		return getenv, nil
	}
	s, err := readBootSecrets(stdin)
	if err != nil {
		return nil, err
	}
	return func(name string) string {
		switch name {
		case "SERVER_API_KEY":
			return s.ServerAPIKey
		case "MCP_SECRETS_KEY":
			return s.MCPSecretsKey
		case "DATABASE_URL":
			return s.DatabaseURL
		}
		return getenv(name)
	}, nil
}

// readBootSecrets never wraps the decoder's error: it may quote the line.
func readBootSecrets(r *bufio.Reader) (bootSecrets, error) {
	line, err := r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return bootSecrets{}, errors.New("the secrets line on stdin is too long")
	}
	if len(bytes.TrimSpace(line)) == 0 {
		return bootSecrets{}, errors.New(secretsOnStdinVar + "=1 but stdin closed without the secrets line")
	}
	var s bootSecrets
	if json.Unmarshal(line, &s) != nil {
		return bootSecrets{}, errors.New("the secrets line on stdin is not a JSON object of strings")
	}
	return s, nil
}

func bootConfig(stdin *bufio.Reader) (localConfig, error) {
	getenv, err := bootGetenv(os.Getenv, stdin)
	if err != nil {
		return localConfig{}, err
	}
	cfg, err := optionsFromEnv(getenv)
	if err != nil {
		return localConfig{}, err
	}
	dropBootEnv()
	return cfg, nil
}

// dropBootEnv removes what only this process was meant to read, before it
// starts a child: the embedded Postgres comes first and lives as long as the
// server does.
func dropBootEnv() {
	for _, name := range []string{"SERVER_API_KEY", "MCP_SECRETS_KEY", secretsOnStdinVar} {
		_ = os.Unsetenv(name)
	}
}

func stdinClosed(enabled bool, r io.Reader) <-chan struct{} {
	if !enabled {
		return nil
	}
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, r)
		close(done)
	}()
	return done
}
