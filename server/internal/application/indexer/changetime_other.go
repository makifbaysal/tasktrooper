//go:build !darwin && !linux

package indexer

import (
	"os"
	"time"
)

func changeTime(os.FileInfo) (time.Time, bool) { return time.Time{}, false }
