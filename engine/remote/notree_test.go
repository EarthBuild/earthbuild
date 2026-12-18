package remote_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/core"
	"github.com/EarthBuild/earthbuild/engine/ir"
	"github.com/EarthBuild/earthbuild/engine/layer"
	"github.com/EarthBuild/earthbuild/engine/remote"
	"github.com/EarthBuild/earthbuild/engine/store"
)

// A hit whose Tree cannot be built is a miss.
//
// **The root node can outlive the manifest.** Its size is answered from the
// node alone, so the entry looked servable - and was served with an output
// directory carrying no `tree_digest`, which Buck2 refuses outright ("Tree
// digest not defined"), failing the build where a miss would have re-run the
// action.
func TestAHitWithoutATreeIsAMiss(t *testing.T) {
	restore := ir.SelectHashForTest(t, ir.HashSHA256)
	defer restore()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "out.txt"), []byte("built"), 0o600); err != nil {
		t.Fatal(err)
	}

	took, err := layer.Take(dir)
	if err != nil {
		t.Fatal(err)
	}

	m, err := layer.Manifest(dir)
	if err != nil {
		t.Fatal(err)
	}

	// The nodes, worked out in a store that has the manifest...
	full := t.TempDir()
	if err := os.MkdirAll(store.LayerStore(full).Path(took.ID), 0o750); err != nil {
		t.Fatal(err)
	}

	store.NoteManifest(full, took.ID, m)

	if _, err := store.DirStore(full).TreeNodes(took.ID, took.Content); err != nil {
		t.Fatal(err)
	}

	rootNode, err := store.DirStore(full).Node(took.Content)
	if err != nil {
		t.Fatal(err)
	}

	// ...and served from one that kept the root node and lost the manifest.
	lost := store.DirStore(t.TempDir())
	if err := lost.Accept(took.Content, rootNode); err != nil {
		t.Fatal(err)
	}

	key := core.Key{0xab, 0xcd}
	c := &remote.Cache{
		Store:   lost,
		Actions: oneEntry{key: key, e: core.Entry{Layer: took.ID, Content: took.Content}},
	}

	if _, ok := c.ActionResult(ir.NodeID(key)); ok {
		t.Error("an entry whose Tree cannot be built was served as a hit")
	}
}
