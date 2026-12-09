//go:build unix

package store_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/store"
)

// Two guests on one store see each other; one that has gone, by a release or
// by a crash that left its marker, is not seen.
func TestAGuestSeesAnotherOnTheStoreAndNotOneThatHasGone(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	a, err := store.ClaimGuest(root)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Release()

	if a.OthersLive() {
		t.Fatal("a guest alone on the store sees another")
	}

	b, err := store.ClaimGuest(root)
	if err != nil {
		t.Fatal(err)
	}

	if !a.OthersLive() {
		t.Error("a guest does not see another holding the store")
	}

	b.Release()

	if a.OthersLive() {
		t.Error("a guest still sees one that released the store")
	}

	// What a crash leaves: a marker nobody holds the lock on.
	crashed := filepath.Join(root, "guests", "1-crashed")

	err = os.WriteFile(crashed, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if a.OthersLive() {
		t.Error("a guest sees one that crashed")
	}

	if _, err := os.Stat(crashed); err == nil {
		t.Error("the crashed guest's marker was left behind")
	}
}
