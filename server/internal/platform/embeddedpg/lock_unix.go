//go:build unix

package embeddedpg

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// lockWait outlasts a server that is on its way out: one being replaced is
// often still stopping when its successor starts.
var lockWait = 10 * time.Second

// lockCluster is what makes stopping a running cluster safe: the kernel drops
// the lock with its process, so holding it means no other server of this build
// is serving that data directory.
func lockCluster(dataDir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dataDir, "postgres.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("lock the postgres data directory: %w", err)
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	for deadline := time.Now().Add(lockWait); errors.Is(err, syscall.EWOULDBLOCK) && time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("another TaskTrooper server is running on %s", dataDir)
		}
		// A filesystem without locks (some network mounts) ran before.
		return func() {}, nil
	}
	return func() { _ = f.Close() }, nil
}
