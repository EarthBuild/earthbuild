package guestd

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A trim is what hands a deleted layer's blocks back to the host.
//
// **Without it collection frees nothing the host can see.** The VM's disks are
// sparse images on the host; ext4 deleting a file frees blocks in the guest and
// leaves the image at its high-water mark for ever. One development machine
// held a 508G store image and a 201G scratch image for a sandbox whose store had
// been collected, and the host disk ran out with 235M left. Measured: 1G
// written, deleted and trimmed took the image from 1.1G back to 35M in 0.26s.
//
// Hourly rather than every build: a build starts an agent, and builds come in
// runs of dozens a minute when iterating.
func TestTrimRunsAtMostHourly(t *testing.T) {
	t.Parallel()

	stamp := filepath.Join(t.TempDir(), trimStamp)
	now := time.Now()

	if !trimDue(stamp, now) {
		t.Error("a store never trimmed was not due a trim")
	}

	err := os.WriteFile(stamp, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	recent := now.Add(-10 * time.Minute)

	err = os.Chtimes(stamp, recent, recent)
	if err != nil {
		t.Fatal(err)
	}

	if trimDue(stamp, now) {
		t.Error("a store trimmed ten minutes ago was due again")
	}

	old := now.Add(-2 * time.Hour)

	err = os.Chtimes(stamp, old, old)
	if err != nil {
		t.Fatal(err)
	}

	if !trimDue(stamp, now) {
		t.Error("a store trimmed two hours ago was not due a trim")
	}
}

// Each filesystem is trimmed once, and a path that is not there is skipped.
//
// The store and the scratch are separate disks on the Apple backend and one
// disk elsewhere; trimming a filesystem twice walks its free space twice.
func TestTrimTargetsEachFilesystemOnce(t *testing.T) {
	t.Parallel()

	a, b := t.TempDir(), t.TempDir()
	gone := filepath.Join(a, "missing")

	got := trimTargets([]string{a, gone, b})
	if len(got) != 1 || got[0] != a {
		t.Errorf("two directories on one filesystem and a missing one gave %q, wanted [%q]", got, a)
	}
}

// A host short of disk makes the guest collect more than its own target asks.
//
// **The guest's free space is the wrong question on a sparse image.** "Keep 8G
// free" on a 512G image means "grow to 504G of the host's disk", whatever the
// host has left. The host says how far short of its reserve it is, and the
// guest collects that much beyond what it has free.
func TestAHostShortOfDiskRaisesTheTarget(t *testing.T) {
	t.Parallel()

	const g = 1 << 30

	cases := []struct {
		name                   string
		want, free, short, out uint64
	}{
		{"host fine, guest fine", 8 * g, 100 * g, 0, 8 * g},
		{"host fine, guest tight", 8 * g, 2 * g, 0, 8 * g},
		{"host short, guest roomy", 8 * g, 100 * g, 50 * g, 150 * g},
		{"host short, guest tight", 8 * g, 2 * g, 50 * g, 52 * g},
	}

	for _, c := range cases {
		if got := targetFree(c.want, c.free, c.short); got != c.out {
			t.Errorf("%s: targetFree(%dG, %dG, %dG) = %dG, wanted %dG",
				c.name, c.want/g, c.free/g, c.short/g, got/g, c.out/g)
		}
	}
}

// The setting the host sends is a byte count, and nonsense is no shortfall.
func TestHostShortfallSettingParses(t *testing.T) {
	t.Parallel()

	if got := hostShortFrom(""); got != 0 {
		t.Errorf("unset gave %d", got)
	}

	if got := hostShortFrom("1073741824"); got != 1<<30 {
		t.Errorf("1073741824 gave %d", got)
	}

	if got := hostShortFrom("banana"); got != 0 {
		t.Errorf("nonsense gave %d, wanted 0: a typo must not empty the store", got)
	}
}
