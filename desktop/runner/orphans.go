package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/rs/zerolog/log"
)

// Where the CLIs this runner started are written down, so the runner after a
// crash ends those that outlived it. On Windows the job object does that.
const cliRecordsDir = "cli"

var cliRecordName = regexp.MustCompile(`^[0-9]+\.json$`)

type cliRecord struct {
	PID int `json:"pid"`
	// Started tells the process from a later one under the same pid.
	Started string `json:"started"`
}

// recordCLI writes a started CLI down until the answer is called.
func (reg *runRegistry) recordCLI(pid int) func() {
	if reg == nil || reg.dir == "" {
		return func() {}
	}
	started := processStarted(pid)
	if started == "" {
		return func() {}
	}
	dir := filepath.Join(reg.dir, cliRecordsDir)
	path := filepath.Join(dir, strconv.Itoa(pid)+".json")
	raw, _ := json.Marshal(cliRecord{PID: pid, Started: started})
	err := os.MkdirAll(dir, 0o700)
	if err == nil {
		err = os.WriteFile(path, raw, 0o600)
	}
	if err != nil {
		log.Warn().Err(err).Int("pid", pid).Msg("a session could not be written down; a crash of this runner would leave it running")
	}
	return func() { _ = os.Remove(path) }
}

// endOrphanCLIs ends the process groups of the CLIs an earlier runner left. It
// runs before this one takes a call, so no two write in one workspace.
func endOrphanCLIs(runs string) {
	dir := filepath.Join(runs, cliRecordsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var left []int
	for _, e := range entries {
		if !cliRecordName.MatchString(e.Name()) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(path)
		_ = os.Remove(path)
		var rec cliRecord
		if err != nil || json.Unmarshal(raw, &rec) != nil || rec.PID <= 1 || rec.Started == "" || processStarted(rec.PID) != rec.Started {
			continue
		}
		log.Warn().Int("pid", rec.PID).Msg("ending a session an earlier runner left running")
		termGroup(rec.PID)
		left = append(left, rec.PID)
	}
	deadline := time.Now().Add(claudeGrace)
	for _, pid := range left {
		endGroup(pid, time.Until(deadline))
	}
}
