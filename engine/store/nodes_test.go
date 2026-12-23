package store_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/ir"
	"github.com/EarthBuild/earthbuild/engine/layer"
	"github.com/EarthBuild/earthbuild/engine/store"
)

// A store says which nodes it does not have, so only those are sent.
//
// **This is the subtree skipping, and it is the smaller answer.** StoreHas
// reports what a store holds, which is right for layers because a build asks
// about a handful. A tree has a node per directory and a peer usually holds
// almost all of them, so the useful reply is the few it lacks - that is the set
// the caller acts on, and it is what a sender puts on the wire.
func TestAStoreReportsTheNodesItLacks(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	st := store.DirStore(root)

	tree := treeOfFiles(t, map[string]string{
		"src/main.go":   "one",
		"src/sub/a.go":  "two",
		"vendor/dep.go": "three",
	})

	ids := make([]ir.NodeID, 0, len(tree.Nodes()))
	for d := range tree.Nodes() {
		ids = append(ids, d)
	}

	// Nothing stored: every node is missing.
	if got := st.MissingNodes(ids); len(got) != len(ids) {
		t.Fatalf("an empty store lacks %d of %d nodes, want all", len(got), len(ids))
	}

	if err := st.NoteNodes(tree); err != nil {
		t.Fatal(err)
	}

	if got := st.MissingNodes(ids); len(got) != 0 {
		t.Errorf("after storing the tree, %d nodes are still reported missing", len(got))
	}

	// A node from somewhere else is missing, and named.
	other := ir.NodeID{0xaa, 0xbb}

	got := st.MissingNodes(append([]ir.NodeID{other}, ids...))
	if len(got) != 1 || got[0] != other {
		t.Errorf("reported %v missing, want exactly %v", got, other)
	}
}

// Two trees sharing a subtree share its node, so the second sends only what
// differs.
//
// **The payoff, stated as a number.** A base rebuilt with one directory changed
// has every other directory already present, so the transfer is that directory
// and the chain above it rather than the tree.
func TestASecondTreeSendsOnlyWhatChanged(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	st := store.DirStore(root)

	before := treeOfFiles(t, map[string]string{
		"src/main.go": "one", "src/util.go": "two",
		"docs/a.md": "a", "docs/b.md": "b",
		"vendor/x/dep.go": "dep", "vendor/y/dep.go": "dep2",
	})

	if err := st.NoteNodes(before); err != nil {
		t.Fatal(err)
	}

	after := treeOfFiles(t, map[string]string{
		"src/main.go": "EDITED", "src/util.go": "two",
		"docs/a.md": "a", "docs/b.md": "b",
		"vendor/x/dep.go": "dep", "vendor/y/dep.go": "dep2",
	})

	ids := make([]ir.NodeID, 0, len(after.Nodes()))
	for d := range after.Nodes() {
		ids = append(ids, d)
	}

	missing := st.MissingNodes(ids)

	// `src` changed and the root above it; docs, vendor, vendor/x, vendor/y
	// are untouched and already held.
	if len(missing) != 2 {
		t.Errorf("%d of %d nodes must be sent after a one-file edit, want 2"+
			"\n  the directories the edit did not reach were re-sent, which is"+
			"\n  the whole cost the tree exists to avoid", len(missing), len(ids))
	}
}

// A node handed back verifies against the name it was asked for.
//
// A receiver that trusted the sender would accept bytes under any name, and a
// content-addressed store that does not check is a store of whatever arrived.
func TestAStoredNodeVerifiesAgainstItsName(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	st := store.DirStore(root)

	tree := treeOfFiles(t, map[string]string{"a/b.txt": "one"})

	if err := st.NoteNodes(tree); err != nil {
		t.Fatal(err)
	}

	for want := range tree.Nodes() {
		b, err := st.Node(want)
		if err != nil {
			t.Fatalf("node %v: %v", want, err)
		}

		if got := ir.DigestOf(b); got != want {
			t.Errorf("node filed as %v holds bytes naming %v", want, got)
		}
	}
}

// A node whose bytes were corrupted on disk is not handed back.
func TestACorruptNodeIsRefused(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	st := store.DirStore(root)

	tree := treeOfFiles(t, map[string]string{"a/b.txt": "one"})

	if err := st.NoteNodes(tree); err != nil {
		t.Fatal(err)
	}

	id := tree.Root()

	if err := os.WriteFile(store.NodePath(root, id), []byte("not the node"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := st.Node(id); err == nil {
		t.Error("a node whose bytes do not name it was handed back, so a peer" +
			" would build a tree out of something nobody wrote")
	}
}

// A corrupt node heals: refused once, then written again by the next caller
// that has the bytes, rather than refused for as long as the store lives.
func TestACorruptNodeIsWrittenAgain(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	st := store.DirStore(root)

	tree := treeOfFiles(t, map[string]string{"a/b.txt": "one"})

	if err := st.NoteNodes(tree); err != nil {
		t.Fatal(err)
	}

	id := tree.Root()

	if err := os.WriteFile(store.NodePath(root, id), []byte("torn"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := st.Node(id); err == nil {
		t.Fatal("a corrupt node was handed back")
	}

	if err := st.NoteNodes(tree); err != nil {
		t.Fatal(err)
	}

	if _, err := st.Node(id); err != nil {
		t.Errorf("the node is still refused after its bytes were offered again: %v"+
			"\n  a node torn by a crash then fails every build that reads it,"+
			" because a present file is taken to be the right one", err)
	}
}

// treeOfFiles is the Merkle tree of a one-layer stack holding these files.
func treeOfFiles(t *testing.T, files map[string]string) layer.Tree {
	t.Helper()

	root := t.TempDir()
	writeFiles(t, root, files)

	m, err := layer.Manifest(root)
	if err != nil {
		t.Fatal(err)
	}

	f := layer.NewFold()
	if !f.Add(m) {
		t.Fatal("the manifest did not fold")
	}

	return f.Tree()
}

// What storing the nodes costs, beside what the store already keeps.
//
// Reported rather than asserted: the number decides whether nodes are written
// eagerly or derived, and a threshold guessed at now would be a test that fails
// for being right.
func TestReportNodeStorageCost(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	files := map[string]string{}

	for i := range 4000 {
		files[fmt.Sprintf("d%02d/s%02d/f%d.txt", i%20, (i/20)%10, i)] = fmt.Sprintf("body %d", i)
	}

	writeFiles(t, root, files)

	m, err := layer.Manifest(root)
	if err != nil {
		t.Fatal(err)
	}

	f := layer.NewFold()
	if !f.Add(m) {
		t.Fatal("did not fold")
	}

	tree := f.Tree()

	var nodeBytes int
	for _, b := range tree.Nodes() {
		nodeBytes += len(b)
	}

	took, err := layer.Take(root)
	if err != nil {
		t.Fatal(err)
	}

	t.Logf("entries %d  nodes %d  node-bytes %d  manifest %d  layer %d"+
		"  (nodes are %.0f%% of the manifest, %.1f%% of the layer)",
		len(files), len(tree.Nodes()), nodeBytes, len(m), took.Bytes,
		100*float64(nodeBytes)/float64(len(m)),
		100*float64(nodeBytes)/float64(took.Bytes))
}

// Two stores, one holding an older base: only the changed subtree crosses.
//
// **The payoff, end to end.** A peer that built the base yesterday holds every
// directory the edit did not reach, so what it needs is the directory that
// changed and the chain above it - not the base.
func TestAPeerNeedsOnlyTheChangedSubtree(t *testing.T) {
	t.Parallel()

	peer := t.TempDir()

	// What the peer already has.
	old := captureInto(t, peer, map[string]string{
		"src/main.go": "one", "src/util.go": "two",
		"docs/a.md": "a", "vendor/x/dep.go": "dep", "vendor/y/dep.go": "dep2",
	})

	// Filed explicitly: a capture does not write nodes, for the reason
	// NoteManifest states. Whatever ships subtrees is what calls this.
	if err := store.DirStore(peer).NoteNodes(treeOfManifest(t, old)); err != nil {
		t.Fatal(err)
	}

	// What the sender now has: one file different.
	mine := t.TempDir()
	fresh := captureInto(t, mine, map[string]string{
		"src/main.go": "EDITED", "src/util.go": "two",
		"docs/a.md": "a", "vendor/x/dep.go": "dep", "vendor/y/dep.go": "dep2",
	})

	tree := treeOfManifest(t, fresh)

	ids := make([]ir.NodeID, 0, len(tree.Nodes()))
	for d := range tree.Nodes() {
		ids = append(ids, d)
	}

	missing := store.DirStore(peer).MissingNodes(ids)

	if len(missing) != 2 {
		t.Errorf("the peer needs %d of %d subtrees, want 2 (src, and the root)"+
			"\n  everything the edit did not reach is already there", len(missing), len(ids))
	}

	// And what it asks for, it can verify.
	for _, id := range missing {
		if got := ir.DigestOf(tree.Nodes()[id]); got != id {
			t.Errorf("node %v would be sent as bytes naming %v", id, got)
		}
	}
}

// layerIn captures a tree into a store and returns its manifest.
func captureInto(t *testing.T, storeRoot string, files map[string]string) []byte {
	t.Helper()

	dir := t.TempDir()
	writeFiles(t, dir, files)

	took, err := layer.Take(dir)
	if err != nil {
		t.Fatal(err)
	}

	m, err := layer.Manifest(dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Dir(store.ManifestPath(storeRoot, took.ID)), 0o750); err != nil {
		t.Fatal(err)
	}

	store.NoteManifest(storeRoot, took.ID, m)

	return m
}

// treeOfManifest is the Merkle tree of a one-layer stack.
func treeOfManifest(t *testing.T, m []byte) layer.Tree {
	t.Helper()

	f := layer.NewFold()
	if !f.Add(m) {
		t.Fatal("did not fold")
	}

	return f.Tree()
}

// A blob whose bytes do not name it is refused.
//
// **The one rule a content-addressed store has.** Filing it would tell every
// later reader that these bytes are the ones it asked for - and the reader has
// no way to know otherwise, because the name is all it has.
func TestABlobIsVerifiedBeforeItIsKept(t *testing.T) {
	t.Parallel()

	st := store.DirStore(t.TempDir())

	body := []byte("the real bytes")
	right := ir.DigestOf(body)
	wrong := ir.NodeID{0xba, 0xd0}

	if err := st.Accept(wrong, body); err == nil {
		t.Error("a blob was filed under a name its bytes do not have")
	}

	if got := st.MissingNodes([]ir.NodeID{wrong}); len(got) != 1 {
		t.Error("the refused blob was kept anyway")
	}

	if err := st.Accept(right, body); err != nil {
		t.Fatalf("a blob that names itself was refused: %v", err)
	}

	back, err := st.Node(right)
	if err != nil {
		t.Fatal(err)
	}

	if string(back) != string(body) {
		t.Errorf("read back %q, sent %q", back, body)
	}

	// Sent twice is not an error: the name is ℋ over the bytes, so what is
	// there is what would go.
	if err := st.Accept(right, body); err != nil {
		t.Errorf("sending a blob twice failed: %v", err)
	}
}
