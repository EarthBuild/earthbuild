package overlay_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/EarthBuild/earthbuild/engine/ir"
	"github.com/EarthBuild/earthbuild/engine/mat/overlay"
	"github.com/EarthBuild/earthbuild/engine/nstest"
)

// eventuallyEmpty waits for a directory to be empty or gone.
func eventuallyEmpty(t *testing.T, dir string) {
	t.Helper()

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		left, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) || err == nil && len(left) == 0 {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	left, _ := os.ReadDir(dir)
	t.Fatalf("%s still holds %d entries", dir, len(left))
}

// What a run was still deleting when it ended is deleted by the next.
//
// A released step's directory is renamed aside and removed in the background,
// because removing it in line was 0.49s of the OpenTelemetry catalog build - a
// compile's whole Go build cache, file by file, on the critical path. A process
// that exits first leaves the rest, and nobody else will ever look there.
func TestWhatAPreviousRunLeftToDiscardIsRemoved(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	left := filepath.Join(dir, "mounts", ".discard", "h-123", "upper", "deep")

	err := os.MkdirAll(left, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(left, "f"), []byte("x"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = overlay.New(dir)
	if err != nil {
		t.Fatal(err)
	}

	eventuallyEmpty(t, filepath.Join(dir, "mounts", ".discard"))
}

// A released handle leaves nothing behind, in line or in the background.
func TestAReleasedHandleLeavesNothing(t *testing.T) {
	t.Parallel()

	if !nstest.In(t) {
		return
	}

	root, done, err := overlay.Mountable(t.TempDir())
	if err != nil {
		if errors.Is(err, overlay.ErrUnavailable) {
			t.Skipf("overlayfs cannot be mounted anywhere here: %v", err)
		}

		t.Fatal(err)
	}

	t.Cleanup(done)

	m, err := overlay.New(root)
	if err != nil {
		t.Fatal(err)
	}

	base := ir.NodeID{1}

	err = m.WriteLayer(base, map[string]string{"etc/x": "x"})
	if err != nil {
		t.Fatal(err)
	}

	h, err := m.Materialise(context.Background(), []ir.NodeID{base})
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(h.Root(), "written"), []byte("by the step"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = h.Release()
	if err != nil {
		t.Fatal(err)
	}

	mounts, err := os.ReadDir(filepath.Join(root, "mounts"))
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range mounts {
		if e.Name() != ".discard" {
			t.Errorf("a released handle left %s in the mounts directory", e.Name())
		}
	}

	eventuallyEmpty(t, filepath.Join(root, "mounts", ".discard"))
}
