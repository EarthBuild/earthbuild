package guest

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EarthBuild/earthbuild/engine/ir"
	"github.com/EarthBuild/earthbuild/engine/store"
)

// **A store that runs short mid-build is collected mid-build.** The guest
// collected once, as it came up, to leave EARTH_STORE_FREE; a build writing
// more than that then died capturing a layer with `no space left on device`,
// on a store holding hundreds of gigabytes of other builds' layers it would
// never read (`+aeneas-tools`, 100+ GiB written against 8 GiB of headroom).
//
// Nothing collected during a build because nothing said which layers the build
// was using. Every layer a build writes, is told the store has, or mounts is
// marked used, so one last used before the oldest connected build began is one
// no step in flight can be standing on.

// midBuildFixture is a store holding two layers an earlier build left, and a
// server that has since committed one of its own.
func midBuildFixture(t *testing.T) (s *Server, old []ir.NodeID, used ir.NodeID) {
	t.Helper()

	root := t.TempDir()

	// Left by an earlier guest: a server of their own, so this one has not
	// seen them.
	for _, name := range []string{"old-a", "old-b"} {
		id := idFor(name)

		err := ExportCommit(t.Context(), root, deltaWith(t, name), id)
		if err != nil {
			t.Fatal(err)
		}

		old = append(old, id)
	}

	// An hour ago, so nothing rests on the clock's resolution.
	hourAgo := time.Now().Add(-time.Hour)

	for _, name := range []string{"old-a", "old-b"} {
		entry := filepath.Join(root, "index", idFor(name).String())

		err := os.Chtimes(entry, hourAgo, hourAgo)
		if err != nil {
			t.Fatalf("the store index has no entry for a committed layer: %v", err)
		}
	}

	// A host connects: the build this guest protects begins here.
	s = &Server{LayerDir: root}
	t.Cleanup(s.openSession())
	used = idFor("used")

	_, err := s.commit(deltaWith(t, "used"), used, nil)
	if err != nil {
		t.Fatal(err)
	}

	return s, old, used
}

func TestACommitOnAShortStoreCollectsWhatNoStepIsUsing(t *testing.T) {
	t.Parallel()

	s, old, used := midBuildFixture(t)

	const want = 1 << 30

	// Short by exactly the earlier build's layers: room appears as they go.
	s.StoreFree = want
	s.free = func(root string) (uint64, error) {
		left := 0

		for _, id := range old {
			if store.LayerStore(root).Has(id) {
				left++
			}
		}

		return want - uint64(left), nil
	}

	fresh := idFor("fresh")

	_, err := s.commit(deltaWith(t, "fresh"), fresh, nil)
	if err != nil {
		t.Fatalf("the commit failed on a store that could have been collected: %v", err)
	}

	for _, id := range old {
		if store.LayerStore(s.LayerDir).Has(id) {
			t.Errorf("layer %s, which nothing in this build uses, was kept on a short store", id)
		}
	}

	for _, id := range []ir.NodeID{used, fresh} {
		if !store.LayerStore(s.LayerDir).Has(id) {
			t.Errorf("layer %s, which this build wrote, is gone", id)
		}
	}
}

// What the build is using stays even when collecting everything else does not
// make the room: a short store is a slower build, a layer taken from under a
// step is a wrong one.
func TestACollectionMidBuildNeverTakesALayerTheBuildIsUsing(t *testing.T) {
	t.Parallel()

	s, _, used := midBuildFixture(t)

	// The asked-about layer: a step told it is in the store will read it.
	asked := idFor("asked")

	err := ExportCommit(t.Context(), s.LayerDir, deltaWith(t, "asked"), asked)
	if err != nil {
		t.Fatal(err)
	}

	if !s.storeHas(asked) {
		t.Fatal("the store does not have a layer just committed to it")
	}

	// Never enough room, whatever is removed.
	s.StoreFree = 1 << 30
	s.free = func(string) (uint64, error) { return 0, nil }

	_, err = s.commit(deltaWith(t, "fresh"), idFor("fresh"), nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []ir.NodeID{used, asked} {
		if !store.LayerStore(s.LayerDir).Has(id) {
			t.Errorf("layer %s was collected while the build was using it", id)
		}
	}
}

func idFor(name string) ir.NodeID {
	h := ir.NewHasher()
	h.Fixed([]byte(name))

	return h.Sum()
}

func deltaWith(t *testing.T, name string) string {
	t.Helper()

	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	return dir
}
