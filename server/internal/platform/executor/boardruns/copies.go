package boardruns

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
)

// CopiesDir is where the copies are kept, under the data directory. The app
// deletes it when this computer signs out or is turned away.
const CopiesDir = "board-config"

// copyTTL is how long a configuration is kept that no run was claimed under.
const copyTTL = 30 * 24 * time.Hour

const (
	partsDir  = "parts"
	rootsFile = "roots.json"
)

var partName = regexp.MustCompile(`^[0-9a-f]{64}$`)

// copies is this computer's copies of companies' configurations: one directory
// per server, company and member, in which every part is a file named by its
// hash. The cloud names the parts a run is made from; nothing is ever taken
// from here by any other name, so what was changed, cut short or forged on
// disk is a part this computer does not have.
type copies struct {
	dir string
	mu  sync.Mutex
	// pins is the configurations runs go on under, whatever has changed since.
	pins map[string]pinned
	// left counts the times a copy was forgotten: a claim that was going on
	// then does not bring it back.
	left map[string]int
}

type pinned struct{ dir, root string }

// configCopy is one copy while a claim is made: what is on disk as it was read
// and checked, so nothing that happens to the disk meanwhile matters.
type configCopy struct {
	c     *copies
	dir   string
	roots map[string]keptRoot
	parts map[string][]byte
	fresh map[string]bool
	left  int
}

// keptRoot is the latest configuration of one kind of run.
type keptRoot struct {
	Root       string    `json:"root"`
	Agent      uuid.UUID `json:"agent"`
	Repository uuid.UUID `json:"repository"`
	UsedAt     time.Time `json:"used_at"`
}

type keptRoots struct {
	V     int                 `json:"v"`
	Roots map[string]keptRoot `json:"roots"`
}

func newCopies(dataDir string) (*copies, error) {
	dir := filepath.Join(dataDir, CopiesDir)
	if err := private(dir); err != nil {
		return nil, err
	}
	return &copies{dir: dir, pins: map[string]pinned{}, left: map[string]int{}}, nil
}

// private makes a directory only this user can look into, whatever it was.
func private(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// dirOf is the copy an offer's run is made from. "" when the offer does not
// say whose it is.
func (c *copies) dirOf(o localrun.Offer) string {
	if o.MemberUID == "" {
		return ""
	}
	key := strings.TrimRight(o.BaseURL, "/") + "\x00" + strings.ToLower(o.TenantID) + "\x00" + o.MemberUID
	return filepath.Join(c.dir, localrun.HashOf([]byte(key))[:32])
}

// open reads the copy an offer's run is made from; nil when there is none to
// keep.
func (c *copies) open(o localrun.Offer) *configCopy {
	dir := c.dirOf(o)
	if dir == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	k := &configCopy{c: c, dir: dir, roots: readRoots(dir), parts: map[string][]byte{}, fresh: map[string]bool{}, left: c.left[dir]}
	entries, _ := os.ReadDir(filepath.Join(dir, partsDir))
	for _, e := range entries {
		path := filepath.Join(dir, partsDir, e.Name())
		if raw, err := os.ReadFile(path); err == nil && e.Type().IsRegular() && localrun.HashOf(raw) == e.Name() {
			k.parts[e.Name()] = raw
			continue
		}
		log.Warn().Str("part", e.Name()).Msg("a part of the kept configuration is damaged; it is asked for again")
		_ = os.RemoveAll(path)
	}
	return k
}

func readRoots(dir string) map[string]keptRoot {
	var doc keptRoots
	raw, err := os.ReadFile(filepath.Join(dir, rootsFile))
	if err != nil || json.Unmarshal(raw, &doc) != nil || doc.V != localrun.ConfigVersion {
		return map[string]keptRoot{}
	}
	for key, r := range doc.Roots {
		if !partName.MatchString(r.Root) {
			delete(doc.Roots, key)
		}
	}
	if doc.Roots == nil {
		doc.Roots = map[string]keptRoot{}
	}
	return doc.Roots
}

// have is what the copy tells the cloud it holds.
func (k *configCopy) have() *localrun.ConfigHave {
	h := &localrun.ConfigHave{V: localrun.ConfigVersion}
	for hash := range k.parts {
		h.Have = append(h.Have, localrun.Short(hash))
	}
	slices.Sort(h.Have)
	for _, r := range k.roots {
		if !slices.Contains(h.Agents, r.Agent) {
			h.Agents = append(h.Agents, r.Agent)
		}
		if !slices.Contains(h.Repositories, r.Repository) {
			h.Repositories = append(h.Repositories, r.Repository)
		}
	}
	return h
}

func (k *configCopy) get(hash string) ([]byte, bool) {
	raw, ok := k.parts[hash]
	return raw, ok
}

// take is the configuration an answer names, from what came with it and what
// was held.
func (k *configCopy) take(a localrun.ConfigAnswer) (localrun.RunConfig, error) {
	for hash, part := range a.Parts {
		if !partName.MatchString(hash) || localrun.HashOf([]byte(part)) != hash {
			return localrun.RunConfig{}, localrun.ErrConfigIncomplete
		}
		if _, held := k.parts[hash]; !held {
			k.parts[hash], k.fresh[hash] = []byte(part), true
		}
	}
	return localrun.DecodeConfig(a.Root, k.get)
}

// keep writes the answer down as the latest of its kind of run, and deletes
// what nothing leads to any more: what was changed, and what was deleted. A
// copy that cannot be written is asked for again next time.
func (k *configCopy) keep(kind string, agent, repository uuid.UUID, a localrun.ConfigAnswer) {
	k.c.mu.Lock()
	defer k.c.mu.Unlock()
	if k.left != k.c.left[k.dir] {
		return
	}
	now := time.Now()
	maps.DeleteFunc(k.roots, func(_ string, r keptRoot) bool {
		return slices.Contains(a.Gone, r.Agent) || slices.Contains(a.Gone, r.Repository) || now.Sub(r.UsedAt) > copyTTL
	})
	k.roots[kind] = keptRoot{Root: a.Root, Agent: agent, Repository: repository, UsedAt: now}
	if err := k.write(); err != nil {
		log.Warn().Err(err).Msg("the configuration could not be kept on this computer; it is asked for again next time")
	}
}

func (k *configCopy) write() error {
	parts := filepath.Join(k.dir, partsDir)
	for _, dir := range []string{k.dir, parts} {
		if err := private(dir); err != nil {
			return err
		}
	}
	live := map[string]bool{}
	mark := func(root string) {
		for _, h := range localrun.PartsOf(root, k.parts[root]) {
			live[h] = true
		}
	}
	for _, r := range k.roots {
		mark(r.Root)
	}
	for _, p := range k.c.pins {
		mark(p.root)
	}
	for hash, raw := range k.parts {
		if !k.fresh[hash] || !live[hash] {
			continue
		}
		if err := replace(filepath.Join(parts, hash), raw); err != nil {
			return err
		}
	}
	doc, err := json.Marshal(keptRoots{V: localrun.ConfigVersion, Roots: k.roots})
	if err != nil {
		return err
	}
	if err := replace(filepath.Join(k.dir, rootsFile), doc); err != nil {
		return err
	}
	for hash := range k.parts {
		if !live[hash] {
			delete(k.parts, hash)
			if err := os.Remove(filepath.Join(parts, hash)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// replace writes a file all or nothing.
func replace(path string, raw []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// pin keeps root for a run until it is unpinned.
func (c *copies) pin(o localrun.Offer, root string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if root == "" {
		delete(c.pins, o.RunID)
	} else {
		c.pins[o.RunID] = pinned{c.dirOf(o), root}
	}
}

// forget deletes the copy of a member who is no longer on the team.
func (c *copies) forget(o localrun.Offer) {
	dir := c.dirOf(o)
	if dir == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.left[dir]++
	if err := os.RemoveAll(dir); err != nil {
		log.Error().Err(err).Msg("the configuration of a company this computer left could not be deleted")
	}
}

// expire deletes the copies nothing was claimed from in a long time and no held
// run goes on under.
func (c *copies) expire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	inUse := map[string]bool{}
	for _, p := range c.pins {
		inUse[p.dir] = true
	}
	entries, _ := os.ReadDir(c.dir)
	for _, e := range entries {
		path := filepath.Join(c.dir, e.Name())
		if inUse[path] {
			continue
		}
		info, err := os.Stat(filepath.Join(path, rootsFile))
		if err != nil {
			info, err = e.Info()
		}
		if err != nil || time.Since(info.ModTime()) <= copyTTL {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			log.Warn().Err(err).Msg("an unused copy of a company's configuration could not be deleted")
		}
	}
}
