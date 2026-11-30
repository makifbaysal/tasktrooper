package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrOutsideRoot is a path under a root whose file, once every link in it is
// followed, lies outside that root.
var ErrOutsideRoot = errors.New("path leads outside the root")

// OpenContained opens root/rel for reading, only when the file really is under
// root. A repository's content decides what its links point at, so a reader
// that joins a listed path onto the root and opens it reads whatever file of
// this computer a link names.
//
// root may be anywhere and may itself be a link. Links that stay inside it are
// followed, absolute ones and Windows junctions included.
func OpenContained(root, rel string) (*os.File, error) {
	return contained(root, rel, evalExisting, (*os.Root).Open)
}

func ReadFileContained(root, rel string) ([]byte, error) {
	return contained(root, rel, evalExisting, (*os.Root).ReadFile)
}

func StatContained(root, rel string) (os.FileInfo, error) {
	return contained(root, rel, evalExisting, (*os.Root).Stat)
}

// LstatContained describes the entry itself; a link in its last segment is not
// followed, one before it must stay inside the root.
func LstatContained(root, rel string) (os.FileInfo, error) {
	return contained(root, rel, evalParent, (*os.Root).Lstat)
}

func contained[T any](root, rel string, eval func(string) (string, error), op func(*os.Root, string) (T, error)) (T, error) {
	var none T
	name := filepath.FromSlash(rel)
	if !filepath.IsLocal(name) {
		return none, fmt.Errorf("%q: %w", rel, ErrOutsideRoot)
	}
	dir, err := os.OpenRoot(root) //
	if err != nil {
		return none, err
	}
	defer dir.Close()

	out, err := op(dir, name) //
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return out, err
	}
	// os.Root refuses every absolute link and junction, also one that stays
	// inside the root, so those are resolved first. The second attempt is still
	// confined by os.Root.
	realRoot, rootErr := evalExisting(root)
	target, targetErr := eval(filepath.Join(root, name)) //
	if rootErr != nil || targetErr != nil { //
		return none, err
	}
	inside, relErr := filepath.Rel(realRoot, target) //
	if relErr != nil || !filepath.IsLocal(inside) {
		return none, fmt.Errorf("%q: %w", rel, ErrOutsideRoot)
	}
	return op(dir, inside) //
}

func evalParent(path string) (string, error) {
	parent, err := evalExisting(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}
