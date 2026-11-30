package indexer

import (
	"errors"
	"io"
	"path/filepath"
	"strings"

	"github.com/makifbaysal/tasktrooper/server/internal/application/mapper"
	"github.com/makifbaysal/tasktrooper/server/internal/application/workspace"
)

var indexableExtensions = map[string]struct{}{
	".go":    {},
	".ts":    {},
	".tsx":   {},
	".mts":   {},
	".cts":   {},
	".js":    {},
	".jsx":   {},
	".mjs":   {},
	".cjs":   {},
	".py":    {},
	".java":  {},
	".kt":    {},
	".kts":   {},
	".swift": {},
}

const IgnoreFileName = ".tasktrooperignore"

type IndexWalkOptions struct {
	IncludeGenerated bool
}

func WalkIndexableFiles(root string, opts IndexWalkOptions) ([]string, error) {
	paths, err := mapper.Walk(root, mapper.WalkOptions{
		UseGitignore:     true,
		ExtraIgnoreFiles: []string{IgnoreFileName},
	})
	if err != nil {
		return nil, err
	}
	filtered := make([]string, 0, len(paths))
	for _, rel := range paths { //
		if !isIndexableExt(rel) {
			continue
		}
		if !opts.IncludeGenerated && IsGeneratedOrMockPath(rel) {
			continue
		}
		generated, err := hasGeneratedHead(root, rel)
		if errors.Is(err, workspace.ErrOutsideRoot) {
			continue
		}
		if !opts.IncludeGenerated && generated {
			continue
		}
		filtered = append(filtered, rel)
	}
	return filtered, nil
}

func hasGeneratedHead(root, rel string) (bool, error) {
	f, err := workspace.OpenContained(root, rel) //
	if err != nil {
		return false, err
	}
	defer f.Close()
	buf := make([]byte, generatedHeadBytes)
	n, _ := io.ReadFull(f, buf)
	return HasGeneratedMarker(buf[:n]), nil
}

func isIndexableExt(path string) bool {
	_, ok := indexableExtensions[strings.ToLower(filepath.Ext(path))]
	return ok
}

// IsIndexablePath has no config access, so it always treats generated code and
// mocks as not indexable even when indexer.index_generated is on.
func IsIndexablePath(path string) bool {
	return isIndexableExt(path) && !IsGeneratedOrMockPath(path)
}
