//go:build windows

package embeddedpg

import "time"

var lockWait time.Duration

// No cluster has a password of its own here, so none is ever restarted.
func lockCluster(string) (func(), error) { return func() {}, nil }
