package exec

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

// A sandbox nobody has used for a fortnight goes, with its volume.
//
// **The case neither existing reap covers.** reapOrphans takes pid-named VMs
// whose process exited; reapStranded takes content-named VMs whose mounted
// directories have gone. A VM superseded by a new image, memory size or scratch
// setting still mounts directories that exist, so it was kept for ever: one
// development machine held ten of them, 64G of volumes, beside the one in use.
func TestOnlyStoppedIdleSandboxesAreTaken(t *testing.T) {
	t.Parallel()

	now := time.Now()
	old := now.Add(-(sandboxIdleAfter + time.Hour))
	recent := now.Add(-time.Hour)

	containers := map[string]string{
		"earthbuild-aaaa":       "stopped",
		"earthbuild-bbbb":       "running",
		"earthbuild-cccc":       "stopped",
		"earthbuild-mine":       "stopped",
		"earthbuild-dddd":       "stopping",
		"earthbuild-12345-1":    "stopped", // pid-named: reapOrphans' business
		"someone-elses-machine": "stopped",
	}
	volumes := []string{"earthbuild-aaaa", "earthbuild-eeee", "earthbuild-ffff"}
	used := map[string]time.Time{
		"earthbuild-aaaa":    old,
		"earthbuild-bbbb":    old,
		"earthbuild-cccc":    recent,
		"earthbuild-mine":    old,
		"earthbuild-dddd":    old,
		"earthbuild-12345-1": old,
		"earthbuild-eeee":    old, // a volume with no machine
		"earthbuild-ffff":    recent,
	}

	got := idleSandboxes(containers, volumes, used, now, "earthbuild-mine")
	want := []string{"earthbuild-aaaa", "earthbuild-eeee"}

	if !slices.Equal(got, want) {
		t.Errorf("idleSandboxes = %q, wanted %q", got, want)
	}
}

// A sandbox with no record of use is never taken: absence is not age.
func TestAnUnrecordedSandboxIsKept(t *testing.T) {
	t.Parallel()

	got := idleSandboxes(map[string]string{"earthbuild-aaaa": "stopped"},
		nil, map[string]time.Time{}, time.Now(), "")
	if len(got) != 0 {
		t.Errorf("a sandbox with no recorded use was taken: %q", got)
	}
}

// Last use is the newest evidence, and a sandbox first seen is recorded now.
//
// **First sight starts the clock rather than reading as ancient.** A sandbox
// that predates this record has no stamp; dating it to the epoch would take
// every machine on the first run, including one another project is about to
// wake.
func TestLastUseIsRecordedOnFirstSight(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)

	got := lastUsed(dir, "earthbuild-aaaa", time.Time{}, now)
	if !got.Equal(now) {
		t.Errorf("first sight gave %v, wanted now (%v)", got, now)
	}

	_, err := os.Stat(filepath.Join(dir, "earthbuild-aaaa"))
	if err != nil {
		t.Errorf("first sight left no record: %v", err)
	}

	later := now.Add(48 * time.Hour)
	if got := lastUsed(dir, "earthbuild-aaaa", time.Time{}, later); !got.Equal(now) {
		t.Errorf("a recorded sandbox gave %v on a later look, wanted the record (%v)", got, now)
	}

	// Newer evidence from elsewhere - the volume being written - wins.
	written := now.Add(24 * time.Hour)
	if got := lastUsed(dir, "earthbuild-aaaa", written, later); !got.Equal(written) {
		t.Errorf("newer evidence gave %v, wanted %v", got, written)
	}
}

// Recording a use moves the clock forward.
func TestUsingASandboxRecordsIt(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	then := time.Now().Add(-30 * 24 * time.Hour).Truncate(time.Second)

	_ = lastUsed(dir, "earthbuild-aaaa", time.Time{}, then)

	recordUse(dir, "earthbuild-aaaa")

	now := time.Now()
	if got := lastUsed(dir, "earthbuild-aaaa", time.Time{}, now); now.Sub(got) > time.Minute {
		t.Errorf("a sandbox used just now reads as last used at %v", got)
	}
}

// The sweep runs about once a day, not every build.
func TestHousekeepingIsDaily(t *testing.T) {
	t.Parallel()

	stamp := filepath.Join(t.TempDir(), "housekeep")
	now := time.Now()

	if !housekeepingDue(stamp, now) {
		t.Error("never swept was not due")
	}

	err := os.WriteFile(stamp, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if housekeepingDue(stamp, now) {
		t.Error("swept just now was due again")
	}

	old := now.Add(-25 * time.Hour)

	err = os.Chtimes(stamp, old, old)
	if err != nil {
		t.Fatal(err)
	}

	if !housekeepingDue(stamp, now) {
		t.Error("swept a day ago was not due")
	}
}

// `container volume ls` names this engine's volumes by the sandbox they serve.
func TestParseVolumes(t *testing.T) {
	t.Parallel()

	out := []byte("NAME                              TYPE   DRIVER  OPTIONS\n" +
		"earthbuild-aa48f43684354d74-fast  named  local   \n" +
		"eb-persist                        named  local   \n" +
		"earthbuild-c9892ae423caa4b7-fast  named  local   \n" +
		"garbage\n")

	got := ParseVolumes(out)
	want := []string{"earthbuild-aa48f43684354d74", "earthbuild-c9892ae423caa4b7"}

	if !slices.Equal(got, want) {
		t.Errorf("ParseVolumes = %q, wanted %q", got, want)
	}
}

// The host's reserve is a twentieth of its disk, and never less than 20G.
func TestHostShortfall(t *testing.T) {
	t.Parallel()

	const g = 1 << 30

	cases := []struct {
		name              string
		avail, size, want uint64
	}{
		{"plenty", 428 * g, 3700 * g, 0},
		{"the day it ran out", g / 4, 3700 * g, 185*g - g/4},
		{"small disk, floor applies", 10 * g, 200 * g, 10 * g},
		{"unmeasured", 0, 0, 0},
	}

	for _, c := range cases {
		if got := HostShortfall(c.avail, c.size); got != c.want {
			t.Errorf("%s: HostShortfall(%d, %d) = %d, wanted %d", c.name, c.avail, c.size, got, c.want)
		}
	}
}

// A sandbox being booted cannot be swept.
//
// **The recheck before removal is not a lease** (Codex review). A sweep could
// find a fortnight-idle sandbox, a build could then wake it, and the sweep's
// `container rm` would land between the build's check and its `container
// start`. Once the VM runs, `rm` without `-f` is refused and the volume is held
// attached, so the window is the boot: the build holds the name shared for it,
// and the sweep takes it exclusively or not at all.
func TestASandboxBeingBootedCannotBeSwept(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	release := holdSandboxName(dir, "earthbuild-aaaa")

	if took := trySweepName(dir, "earthbuild-aaaa", func() {}); took {
		t.Error("the sweep took a sandbox a build was booting")
	}

	release()

	ran := false
	if took := trySweepName(dir, "earthbuild-aaaa", func() { ran = true }); !took || !ran {
		t.Error("the sweep could not take a sandbox nobody was booting")
	}
}

// The store's ceiling is a quarter of the host's disk, at most 200G, unless the
// operator says otherwise; 0 is no ceiling.
func TestStoreCeiling(t *testing.T) {
	t.Parallel()

	const g = 1 << 30

	cases := []struct {
		name    string
		setting string
		size    uint64
		want    string
	}{
		{"big disk", "", 3700 * g, "214748364800"},
		{"small disk", "", 400 * g, "107374182400"},
		{"operator's size", "50G", 3700 * g, "53687091200"},
		{"operator says none", "0", 3700 * g, "0"},
		{"nonsense is the default", "banana", 3700 * g, "214748364800"},
		{"unmeasured disk", "", 0, "0"},
	}

	for _, c := range cases {
		if got, _ := storeCeiling(true, c.setting, c.size, unmeasured); got != c.want {
			t.Errorf("%s: storeCeiling(%q, %d) = %s, wanted %s", c.name, c.setting, c.size, got, c.want)
		}
	}
}

// A store shared from the host has no disk of its own to cap.
//
// **The guest measures the filesystem the store is on.** Shared over virtiofs,
// that is the whole host disk - 3.0T used of 3.7T on the machine this was found
// on - so a 200G ceiling told the guest to collect every layer it had, and the
// VM-booting tests failed with layers missing from their own fresh stores.
func TestASharedStoreIsNotCapped(t *testing.T) {
	t.Parallel()

	for _, setting := range []string{"", "50G"} {
		if got, _ := storeCeiling(false, setting, 3700<<30, room{at: 1 << 30, measured: true}); got != "0" {
			t.Errorf("a store on the host's disk got ceiling %s with setting %q, wanted 0", got, setting)
		}
	}
}

// A ceiling the host's disk cannot reach is lowered to what it can.
//
// **Found the hard way**: `EARTH_STORE_MAX=450G` on a disk with less than that
// free let the store's sparse image grow until the host's disk was full, and
// the sandbox stopped mid-build - tearing what it had not synced.
func TestStoreCeilingIsWhatTheDiskCanGive(t *testing.T) {
	t.Parallel()

	const g = 1 << 30

	cases := []struct {
		name    string
		setting string
		room    room
		want    uint64
		lowered bool
	}{
		{"operator's size above the room", "450G", room{100 * g, true}, 100 * g, true},
		{"the default above the room", "", room{50 * g, true}, 50 * g, true},
		{"no ceiling on a disk with an end", "0", room{50 * g, true}, 50 * g, true},
		{"room enough", "50G", room{100 * g, true}, 50 * g, false},
		{"unmeasured room is not a guess", "450G", unmeasured, 450 * g, false},
	}

	for _, c := range cases {
		got, lowered := storeCeiling(true, c.setting, 3700*g, c.room)
		if got != strconv.FormatUint(c.want, 10) || lowered != c.lowered {
			t.Errorf("%s: storeCeiling(%q, %+v) = %s, %v; want %d, %v",
				c.name, c.setting, c.room, got, lowered, c.want, c.lowered)
		}
	}
}

// The room is what the store holds now plus what the host has free above its
// reserve: the image can grow by that much and no more.
func TestStoreRoom(t *testing.T) {
	t.Parallel()

	const g = 1 << 30

	cases := []struct {
		name                    string
		held, avail, size, want uint64
	}{
		{"free above the reserve", 30 * g, 300 * g, 1000 * g, 30*g + 250*g},
		{"free below the reserve", 30 * g, 10 * g, 1000 * g, 30 * g},
		{"small disk, 20G reserve", 0, 100 * g, 200 * g, 80 * g},
	}

	for _, c := range cases {
		if got := storeRoom(c.held, c.avail, c.size); got.at != c.want || !got.measured {
			t.Errorf("%s: storeRoom = %+v, want %d", c.name, got, c.want)
		}
	}

	if got := storeRoom(30*g, 300*g, 0); got.measured {
		t.Errorf("an unmeasured disk gave a room: %+v", got)
	}
}
