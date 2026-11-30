package boardruns

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
)

// heldRun is one run as it is kept on disk: enough to pick it up after a
// restart, and no secret but its own token.
type heldRun struct {
	Offer   localrun.Offer `json:"offer"`
	Claimed bool           `json:"claimed,omitempty"`
	Session string         `json:"session,omitempty"`
	CallID  string         `json:"call_id,omitempty"`
	Starts  int            `json:"starts,omitempty"`
	// Member is whose run it is; the runner is told when a call is stopped.
	Member string `json:"member,omitempty"`
	// Ended is how the run ended, before the hand-offs that follow were made.
	Ended  *localrun.FinishRequest `json:"ended,omitempty"`
	Result *localrun.FinishRequest `json:"result,omitempty"`
	// Config is the configuration the run was claimed under (copies.go).
	Config string `json:"config,omitempty"`
}

// heldRuns is the directory the runs are kept in, one 0600 file each.
type heldRuns struct {
	dir string
	mu  sync.Mutex
}

func newHeldRuns(dataDir string) (*heldRuns, error) {
	dir := filepath.Join(dataDir, "board-runs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &heldRuns{dir: dir}, nil
}

func (h *heldRuns) path(runID string) (string, error) {
	id, err := uuid.Parse(runID)
	if err != nil {
		return "", err
	}
	return filepath.Join(h.dir, id.String()+".json"), nil
}

func (h *heldRuns) save(run heldRun) error {
	path, err := h.path(run.Offer.RunID)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(run)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (h *heldRuns) remove(runID string) {
	path, err := h.path(runID)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warn().Err(err).Str("run_id", runID).Msg("a finished board run's file could not be removed")
	}
}

func (h *heldRuns) load() []heldRun {
	entries, err := os.ReadDir(h.dir)
	if err != nil {
		log.Error().Err(err).Msg("the board runs this computer holds could not be read")
		return nil
	}
	var out []heldRun
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(h.dir, entry.Name()))
		if err != nil {
			continue
		}
		var run heldRun
		if json.Unmarshal(raw, &run) != nil || validOffer(run.Offer) != nil {
			log.Warn().Str("file", entry.Name()).Msg("a kept board run could not be read; it is left out")
			continue
		}
		out = append(out, run)
	}
	return out
}
