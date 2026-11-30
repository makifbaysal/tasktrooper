package embeddedpg

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"
)

const setPasswordTimeout = 60 * time.Second

// sessionPassword is the password this run of the cluster answers to. The
// cluster listens on loopback, where everything an agent starts can reach it,
// so it is random and held in this process's memory only. It is set while the
// cluster is stopped, through a single-user backend that asks for none, so a
// password a killed server took with it is never needed again.
//
// The source's own password stands in where that cannot be done: no binaries
// yet, or Windows, whose postgres.exe refuses to run directly from an elevated
// account. A cluster whose password cannot be replaced must never be given a
// random one, or a crash would lock the person out of their own data.
func sessionPassword(ctx context.Context, cacheDir, pgData string, fresh, binariesReady bool) string {
	if runtime.GOOS == "windows" || !fresh && !binariesReady {
		return password
	}
	raw := make([]byte, 24)
	_, _ = rand.Read(raw)
	pass := hex.EncodeToString(raw)
	if fresh {
		return pass
	}
	if err := setPasswordOffline(ctx, cacheDir, pgData, pass); err != nil {
		log.Warn().Err(err).Msg("could not give the embedded postgres a password of this run's own; it keeps the default one")
		return password
	}
	return pass
}

// setPasswordOffline never returns the backend's output: it echoes the statement.
func setPasswordOffline(ctx context.Context, cacheDir, pgData, pass string) error {
	ctx, cancel := context.WithTimeout(ctx, setPasswordTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(cacheDir, "bin", "postgres"),
		"--single", "-D", pgData, "-c", "exit_on_error=on", "postgres")
	cmd.Stdin = strings.NewReader(alterPassword(pass) + "\n")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the single-user backend failed: %w", err)
	}
	if bytes.Contains(out.Bytes(), []byte("ERROR:")) {
		return fmt.Errorf("the single-user backend refused the statement")
	}
	return nil
}

// restorePassword leaves a stopping cluster with the default password, the
// only one an older build knows.
func restorePassword(port uint32, pass string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn(port, pass))
	if err == nil {
		_, err = conn.Exec(ctx, alterPassword(password))
		_ = conn.Close(ctx)
	}
	if err != nil {
		log.Warn().Err(err).Msg("could not restore the embedded postgres password; only this build or a newer one can start the cluster")
	}
}

// alterPassword takes hex or the constant, so there is nothing to escape.
func alterPassword(pass string) string {
	return fmt.Sprintf("ALTER ROLE %s PASSWORD '%s'", user, pass)
}

func accepts(ctx context.Context, port uint32, pass string) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn(port, pass))
	if err != nil {
		return false
	}
	_ = conn.Close(ctx)
	return true
}
