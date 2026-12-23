package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EarthBuild/earthbuild/engine/ir"
)

// placedLayer writes a placed layer and returns its directory.
func placedLayer(t *testing.T, root string, id ir.NodeID) string {
	t.Helper()

	dir := LayerStore(root).Path(id)

	err := os.MkdirAll(dir, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	return dir
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// After a machine crash, a layer written since the last sync is dropped, and
// one written before it is kept.
//
// Step uppers are mounted `volatile`: nothing syncs them, because the unmount's
// syncfs was 0.4s of the OpenTelemetry catalog build on bare metal. A layer the
// store recorded may then be torn by a power cut - which is a wrong build, not
// a slow one (I5). The marker says since when nothing has been synced and under
// which kernel; a different kernel means the page cache did not survive.
func TestACrashDropsWhatWasNotSynced(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	old := placedLayer(t, root, ir.NodeID{1})

	time.Sleep(2 * sinceMargin)

	_, err := recoverUnsynced(root, "boot-a", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	time.Sleep(2 * sinceMargin)

	fresh := placedLayer(t, root, ir.NodeID{2})

	dropped, err := recoverUnsynced(root, "boot-b", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	if exists(fresh) {
		t.Error("a layer written after the last sync survived a crash: it may be torn")
	}

	if !exists(old) {
		t.Error("a layer written before the marker was dropped")
	}

	if dropped != 1 {
		t.Errorf("dropped %d layers, want 1", dropped)
	}
}

// A process that ended without syncing, on a machine that did not, lost
// nothing: the page cache still holds it and the kernel will write it.
func TestTheSameBootDropsNothing(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	_, err := recoverUnsynced(root, "boot-a", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	fresh := placedLayer(t, root, ir.NodeID{2})

	dropped, err := recoverUnsynced(root, "boot-a", time.Now())
	if err != nil || dropped != 0 || !exists(fresh) {
		t.Errorf("the same boot dropped %d layers (%v)", dropped, err)
	}
}

// A sync moves the marker forward, so a crash after it spares what it wrote.
func TestASyncSparesWhatItWrote(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	_, err := recoverUnsynced(root, "boot-a", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	synced := placedLayer(t, root, ir.NodeID{3})

	time.Sleep(2 * sinceMargin)

	err = syncedAt(root, "boot-a", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	_, err = recoverUnsynced(root, "boot-b", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	if !exists(synced) {
		t.Error("a layer synced before the crash was dropped")
	}
}

// A clean stop that synced leaves no marker, so the next boot - a VM's always
// differs - drops nothing.
func TestACleanStopDropsNothingOnTheNextBoot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	_, err := recoverUnsynced(root, "boot-a", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	kept := placedLayer(t, root, ir.NodeID{4})

	err = ClearUnsynced(root)
	if err != nil {
		t.Fatal(err)
	}

	dropped, err := recoverUnsynced(root, "boot-b", time.Now())
	if err != nil || dropped != 0 || !exists(kept) {
		t.Errorf("a cleanly stopped store dropped %d layers (%v)", dropped, err)
	}
}

// A layer that cannot be removed does not stop the drop, and is moved out of
// the store so it is never served.
//
// **Found on a real crash**: `os.RemoveAll` failed with ENOTEMPTY on a
// buck-out directory inside one layer, the drop returned, and every layer after
// it was left unchecked - each possibly torn, each still served.
func TestACrashDropsEveryTornLayerPastOneThatResists(t *testing.T) {
	t.Parallel()

	if os.Geteuid() == 0 {
		t.Skip("root removes a read-only directory anyway, so no layer resists")
	}

	root := t.TempDir()

	_, err := recoverUnsynced(root, "boot-a", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	time.Sleep(2 * sinceMargin)

	before := placedLayer(t, root, ir.NodeID{2})
	stuck := placedLayer(t, root, ir.NodeID{3})
	after := placedLayer(t, root, ir.NodeID{4})

	locked := filepath.Join(stuck, "ro")
	if err := os.MkdirAll(filepath.Join(locked, "d"), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, _ error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(p, 0o700)
			}

			return nil
		})
	})

	dropped, err := recoverUnsynced(root, "boot-b", time.Now())
	if err != nil {
		t.Errorf("a layer that could be moved out was reported as a failure: %v", err)
	}

	for _, p := range []string{before, stuck, after} {
		if exists(p) {
			t.Errorf("%s is still in the store after a crash: it may be torn", p)
		}
	}

	if dropped != 3 {
		t.Errorf("dropped %d layers, want 3", dropped)
	}
}

// What a previous recovery could only move aside is gone by the next one.
func TestTheNextRecoveryEmptiesWhatWasMovedAside(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	aside := filepath.Join(root, tornName, "old")

	if err := os.MkdirAll(aside, 0o750); err != nil {
		t.Fatal(err)
	}

	if _, err := recoverUnsynced(root, "boot-a", time.Now()); err != nil {
		t.Fatal(err)
	}

	if exists(aside) {
		t.Error("a layer moved aside by an earlier recovery is still on disk")
	}
}
