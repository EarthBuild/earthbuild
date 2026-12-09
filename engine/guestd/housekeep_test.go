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

// A host short of disk, or a store over its cap, makes the guest collect more
// than its own free-space target asks.
//
// **The guest's free space is the wrong question on a sparse image.** "Keep 8G
// free" on a 512G image means "grow to 504G of the host's disk", whatever the
// host has left. Two limits come from the host: how far short of its reserve it
// is, and a ceiling on the disk's used space - the smaller of a quarter of the
// host's disk and 200G. Whichever asks for most wins.
func TestTheHostLimitsRaiseTheTarget(t *testing.T) {
	t.Parallel()

	const g = 1 << 30

	cases := []struct {
		name                                string
		want, size, free, short, ceil, out uint64
	}{
		{"nothing to do", 8 * g, 512 * g, 400 * g, 0, 200 * g, 8 * g},
		{"guest tight", 8 * g, 512 * g, 2 * g, 0, 0, 8 * g},
		{"host short", 8 * g, 512 * g, 100 * g, 50 * g, 0, 150 * g},
		{"host short, guest tight", 8 * g, 512 * g, 2 * g, 50 * g, 0, 52 * g},
		// The day this was written: 495G used of 504G, capped at 200G.
		{"over the cap", 8 * g, 504 * g, 9 * g, 0, 200 * g, 304 * g},
		{"over the cap and host short", 8 * g, 504 * g, 9 * g, 400 * g, 200 * g, 409 * g},
		{"no cap", 8 * g, 504 * g, 9 * g, 0, 0, 8 * g},
	}

	for _, c := range cases {
		if got := targetFree(c.want, c.size, c.free, c.short, c.ceil); got != c.out {
			t.Errorf("%s: targetFree = %dG, wanted %dG", c.name, got/g, c.out/g)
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
