package guest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/layer"
)

// A layer narrowed to an action's declared outputs is stored narrowed.
//
// The digest and manifest of an action's layer cover only its outputs, but
// the delta also holds the input root materialised over the base. Storing the
// whole delta under the narrowed name put every action's inputs in the store
// again: a cold midnight-node build under bargo filled 500G, a layer named
// for three files holding 3.2G.
func TestACommitStoresOnlyTheDeclaredOutputs(t *testing.T) {
	t.Parallel()

	delta := t.TempDir()

	for _, p := range []string{
		"buck-out/art/unit/out/lib.rlib", // the action's output
		"buck-out/art/dep/out/dep.rlib",  // an input it was given
		"dev/null-ish",                   // the runtime's own
	} {
		full := filepath.Join(delta, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(full, []byte(p), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	root := t.TempDir()
	s := &Server{LayerDir: root}
	id := idFor("declared")

	_, err := s.commit(delta, id, layer.Only([]string{"buck-out/art/unit/out"}))
	if err != nil {
		t.Fatal(err)
	}

	stored := filepath.Join(root, "layers", id.String())

	if _, err := os.Stat(filepath.Join(stored, "buck-out/art/unit/out/lib.rlib")); err != nil {
		t.Errorf("the declared output is not in the stored layer: %v", err)
	}

	for _, p := range []string{"buck-out/art/dep", "dev"} {
		if _, err := os.Stat(filepath.Join(stored, p)); err == nil {
			t.Errorf("%s was stored in a layer named for its outputs alone"+
				"\n  every action then stores its inputs again, and the store grows"+
				" with the square of the build", p)
		}
	}
}
