package localrun

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/makifbaysal/tasktrooper/server/internal/application/board"
	"github.com/makifbaysal/tasktrooper/server/internal/domain"
)

// ConfigVersion is the shape of the configuration a computer keeps. A claim
// that names another, or none, is answered with the whole bundle. It goes up
// when a computer that does not know a new part would prompt an agent without
// it; a new field of a part it does know needs nothing.
const ConfigVersion = 1

// hashPrefix is how much of a hash the computer sends of what it has.
const hashPrefix = 16

// ConfigHave is what the computer says it has kept. It decides only what is
// left out of the answer.
type ConfigHave struct {
	V    int      `json:"v"`
	Have []string `json:"have,omitempty"`
	// Agents and Repositories are whose configuration is kept.
	Agents       []uuid.UUID `json:"agents,omitempty"`
	Repositories []uuid.UUID `json:"repositories,omitempty"`
}

// ConfigAnswer is a run's configuration: the hash of its manifest, and every
// part (the manifest too) the computer does not have, by hash.
type ConfigAnswer struct {
	Root  string            `json:"root"`
	Parts map[string]string `json:"parts,omitempty"`
	// Gone is the named agents and repositories that are no more.
	Gone []uuid.UUID `json:"gone,omitempty"`
}

// RunConfig is a run's configuration and the tools it is served.
type RunConfig struct {
	board.LocalConfig
	Tools     []domain.ToolDefinition
	ToolNames []string
}

// manifest lists the hashes of a configuration's parts in their order.
type manifest struct {
	Agent      string   `json:"agent"`
	Repository string   `json:"repository"`
	Workflow   string   `json:"workflow"`
	Settings   string   `json:"settings"`
	Commands   string   `json:"commands"`
	Design     string   `json:"design,omitempty"`
	ToolNames  string   `json:"tool_names"`
	Skills     []string `json:"skills,omitempty"`
	TechStacks []string `json:"tech_stacks,omitempty"`
	Rules      []string `json:"rules,omitempty"`
	KPIs       []string `json:"kpis,omitempty"`
	Tools      []string `json:"tools,omitempty"`
}

// each is every part the manifest names.
func (m manifest) each(visit func(hash string)) {
	for _, h := range []string{m.Agent, m.Repository, m.Workflow, m.Settings, m.Commands, m.Design, m.ToolNames} {
		if h != "" {
			visit(h)
		}
	}
	for _, list := range [][]string{m.Skills, m.TechStacks, m.Rules, m.KPIs, m.Tools} {
		for _, h := range list {
			visit(h)
		}
	}
}

// ErrConfigIncomplete is a kept configuration that cannot be used: a part is
// missing, or is not what its hash says.
var ErrConfigIncomplete = errors.New("the kept configuration is not complete")

// HashOf names a part.
func HashOf(part []byte) string {
	sum := sha256.Sum256(part)
	return hex.EncodeToString(sum[:])
}

// EncodeConfig is c in parts, and the hash of the manifest that names them.
func EncodeConfig(c RunConfig) (root string, parts map[string]string, err error) {
	parts = map[string]string{}
	put := func(v any) string {
		raw, mErr := json.Marshal(v)
		if mErr != nil {
			err = errors.Join(err, mErr)
			return ""
		}
		h := HashOf(raw)
		parts[h] = string(raw)
		return h
	}
	m := manifest{
		Agent: put(c.Agent), Repository: put(c.Repository), Workflow: put(c.Workflow),
		Settings: put(c.Settings), Commands: put(c.Commands), ToolNames: put(c.ToolNames),
		Skills: putAll(c.Skills, put), TechStacks: putAll(c.TechStacks, put), Rules: putAll(c.Rules, put),
		KPIs: putAll(c.KPIs, put), Tools: putAll(c.Tools, put),
	}
	if c.Design != nil {
		m.Design = put(c.Design)
	}
	root = put(m)
	return root, parts, err
}

func putAll[T any](items []T, put func(any) string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, put(item))
	}
	return out
}

// DecodeConfig is the configuration root names, from parts that are what their
// hashes say; anything else is ErrConfigIncomplete.
func DecodeConfig(root string, get func(hash string) ([]byte, bool)) (RunConfig, error) {
	var c RunConfig
	var m manifest
	var err error
	read := func(h string, into any) {
		if err != nil {
			return
		}
		raw, ok := get(h)
		if !ok || HashOf(raw) != h {
			err = fmt.Errorf("%w: %.12s", ErrConfigIncomplete, h)
		} else if uErr := json.Unmarshal(raw, into); uErr != nil {
			err = fmt.Errorf("%w: %.12s: %w", ErrConfigIncomplete, h, uErr)
		}
	}
	read(root, &m)
	read(m.Agent, &c.Agent)
	read(m.Repository, &c.Repository)
	read(m.Workflow, &c.Workflow)
	read(m.Settings, &c.Settings)
	read(m.Commands, &c.Commands)
	read(m.ToolNames, &c.ToolNames)
	if m.Design != "" {
		c.Design = &domain.DesignNote{}
		read(m.Design, c.Design)
	}
	readAll(m.Skills, &c.Skills, read)
	readAll(m.TechStacks, &c.TechStacks, read)
	readAll(m.Rules, &c.Rules, read)
	readAll(m.KPIs, &c.KPIs, read)
	readAll(m.Tools, &c.Tools, read)
	if err != nil {
		return RunConfig{}, err
	}
	return c, nil
}

func readAll[T any](hashes []string, into *[]T, read func(string, any)) {
	for _, h := range hashes {
		var item T
		read(h, &item)
		*into = append(*into, item)
	}
}

// PartsOf is every hash a kept manifest reaches, itself included; none when it
// is not what its hash says.
func PartsOf(root string, raw []byte) []string {
	var m manifest
	if HashOf(raw) != root || json.Unmarshal(raw, &m) != nil {
		return nil
	}
	out := []string{root}
	m.each(func(h string) { out = append(out, h) })
	return out
}

// Short is how a hash is named in ConfigHave.
func Short(hash string) string { return hash[:min(len(hash), hashPrefix)] }
