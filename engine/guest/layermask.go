package guest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A copy out of a stack replays its layers oldest first (copyIn), so it has to
// apply the deletions a newer layer records the way overlayfs would have: an
// entry an older layer holds and a newer one deleted is not in the source, and
// a directory a newer layer made opaque holds nothing from below it.
//
// **The deletion is the source's, never the destination's.** It is applied by
// not copying what it hides - a marker is never replayed onto the destination,
// where it would remove a file the destination had of its own, or (as a device
// node through an overlay mount) fail `file exists` on the entry an older
// layer had just placed. That failure is how this was found: buildkit's
// Dockerfile copies `/out/` from a stage whose last step was `RUN rm`.

// layerMarks is what one layer deletes, relative to the copied path.
type layerMarks struct {
	deleted map[string]bool // an entry and everything under it
	opaque  map[string]bool // everything under a directory, not the directory
}

// marker reports whether a walked entry is a deletion record rather than
// content: a `.wh.` file, the opaque marker file, or a whiteout device.
func marker(fi os.FileInfo) bool {
	return strings.HasPrefix(fi.Name(), whPrefix) || deviceWhiteout(fi)
}

// marksIn collects the deletions a layer records under root.
func marksIn(root string) (layerMarks, error) {
	m := layerMarks{deleted: map[string]bool{}, opaque: map[string]bool{}}

	err := filepath.Walk(root, func(p string, fi os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		rel, err := filepath.Rel(root, p)
		if err != nil {
			return fmt.Errorf("relative path: %w", err)
		}

		dir, name := filepath.Dir(rel), fi.Name()

		switch {
		case fi.IsDir():
			if rel != "." && dirIsOpaque(p) {
				m.opaque[rel] = true
			}
		case name == whOpaque:
			m.opaque[dir] = true
		case strings.HasPrefix(name, whPrefix):
			m.deleted[filepath.Join(dir, strings.TrimPrefix(name, whPrefix))] = true
		case deviceWhiteout(fi):
			m.deleted[rel] = true
		}

		return nil
	})
	if err != nil {
		return layerMarks{}, fmt.Errorf("read the deletions in %s: %w", root, err)
	}

	return m, nil
}

// hidesFor returns, for each of roots (oldest first), what the layers newer
// than it delete - as a predicate on a path relative to that root. The newest
// layer's is nil: nothing above it can hide anything.
func hidesFor(roots []string) ([]func(rel string) bool, error) {
	hides := make([]func(string) bool, len(roots))

	var above []layerMarks

	for i := len(roots) - 1; i >= 0; i-- {
		if len(above) > 0 {
			marks := append([]layerMarks(nil), above...)
			hides[i] = func(rel string) bool { return hidden(marks, rel) }
		}

		m, err := marksIn(roots[i])
		if err != nil {
			return nil, err
		}

		if len(m.deleted)+len(m.opaque) > 0 {
			above = append(above, m)
		}
	}

	return hides, nil
}

// hidden reports whether rel, or a directory it is under, is deleted by any of
// marks - or sits under a directory one of them made opaque.
func hidden(marks []layerMarks, rel string) bool {
	for _, m := range marks {
		if m.deleted[rel] {
			return true
		}

		for d := filepath.Dir(rel); ; d = filepath.Dir(d) {
			if m.deleted[d] || m.opaque[d] {
				return true
			}

			if d == "." || d == "/" {
				break
			}
		}
	}

	return false
}
