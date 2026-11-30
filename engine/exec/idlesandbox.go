package exec

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/EarthBuild/earthbuild/engine/store"
)

// sandboxIdleAfter is how long a sandbox may go unused before it is taken.
//
// A fortnight: long enough that a project picked up after a holiday finds its
// warm store, short enough that a superseded sandbox - a new image, memory size
// or scratch setting gives a new name - does not hold its volume for ever.
const sandboxIdleAfter = 14 * 24 * time.Hour

// housekeepEvery is the least time between sweeps.
const housekeepEvery = 24 * time.Hour

// sandboxPrefixVM is the prefix every VM this engine names carries.
const sandboxPrefixVM = "earthbuild-"

// idleSandboxes names the sandboxes to take, sorted.
//
// A candidate is any `earthbuild-` machine or volume. Kept: this build's own;
// the old pid-named ones (reapOrphans decides those); anything not stopped,
// because `stopping` and `created` are a machine in someone's hands; anything
// with no recorded use, because absence is not age; and anything used within
// sandboxIdleAfter. A volume whose machine has gone is a candidate on the same
// terms - the machine is the only thing that could have used it.
func idleSandboxes(containers map[string]string, volumes []string,
	used map[string]time.Time, now time.Time, mine string,
) []string {
	names := map[string]bool{}

	for name := range containers {
		names[name] = true
	}

	for _, name := range volumes {
		names[name] = true
	}

	var out []string

	for name := range names {
		if name == mine || !strings.HasPrefix(name, sandboxPrefixVM) || IsPidNamed(name) {
			continue
		}

		if state, ok := containers[name]; ok && state != "stopped" {
			continue
		}

		last, ok := used[name]
		if !ok || last.IsZero() || now.Sub(last) < sandboxIdleAfter {
			continue
		}

		out = append(out, name)
	}

	slices.Sort(out)

	return out
}

// IsPidNamed reports whether a name has the old `earthbuild-<pid>-<n>` shape,
// whatever the state of that process.
func IsPidNamed(name string) bool {
	rest, ok := strings.CutPrefix(name, sandboxPrefixVM)
	if !ok {
		return false
	}

	pid, _, ok := strings.Cut(rest, "-")
	if !ok || pid == "" {
		return false
	}

	for _, r := range pid {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}

// lastUsed is when a sandbox was last used, recorded in dir.
//
// The newer of the record and `evidence` (when its volume was last written,
// where that can be read). A sandbox with neither is recorded as used now:
// first sight starts the clock, so one that predates the record is given its
// full fortnight rather than read as ancient.
func lastUsed(dir, name string, evidence, now time.Time) time.Time {
	stamp := filepath.Join(dir, name)

	info, err := os.Stat(stamp)
	if err != nil {
		if !evidence.IsZero() {
			return evidence
		}

		if os.MkdirAll(dir, 0o700) == nil && os.WriteFile(stamp, nil, 0o600) == nil {
			_ = os.Chtimes(stamp, now, now)
		}

		return now
	}

	if evidence.After(info.ModTime()) {
		return evidence
	}

	return info.ModTime()
}

// recordUse notes that a sandbox was used now. Best effort: a missing record
// only gives the sandbox a fresh fortnight on its next sighting.
func recordUse(dir, name string) {
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}

	stamp := filepath.Join(dir, name)
	now := time.Now()

	if os.Chtimes(stamp, now, now) != nil {
		_ = os.WriteFile(stamp, nil, 0o600)
	}
}

// housekeepingDue reports whether a sweep is due, by its stamp's age.
func housekeepingDue(stamp string, now time.Time) bool {
	info, err := os.Stat(stamp)

	return err != nil || now.Sub(info.ModTime()) >= housekeepEvery
}

// ParseVolumes reads `container volume ls` into the sandbox names this
// engine's volumes serve, sorted. Other volumes and non-listing lines yield
// nothing.
func ParseVolumes(out []byte) []string {
	var names []string

	for line := range strings.SplitSeq(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}

		name, ok := strings.CutSuffix(f[0], "-fast")
		if !ok || !strings.HasPrefix(name, sandboxPrefixVM) {
			continue
		}

		names = append(names, name)
	}

	slices.Sort(names)

	return names
}

// HostShortfall is how far the host's free space is below its reserve.
//
// The reserve is a twentieth of the disk, and never less than 20G: what a
// developer needs to keep working - an editor saving, a compiler linking -
// while a build's store grows. Zero when the disk could not be measured.
func HostShortfall(avail, size uint64) uint64 {
	if size == 0 {
		return 0
	}

	reserve := max(size/20, 20<<30)
	if avail >= reserve {
		return 0
	}

	return reserve - avail
}

// nameLock opens the lock file for a sandbox name, under dir/locks.
func nameLock(dir, name string) (*os.File, error) {
	locks := filepath.Join(dir, "locks")

	err := os.MkdirAll(locks, 0o700)
	if err != nil {
		return nil, err
	}

	return os.OpenFile(filepath.Join(locks, name), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // our own directory
}

// holdSandboxName claims a sandbox name, shared, while a build boots it.
//
// Waits while a sweep holds it, which is the length of two `container`
// commands. Best effort: a lock that cannot be taken leaves the build
// unprotected for the ~fortnight-idle case only, which is no worse than before
// the sweep existed.
func holdSandboxName(dir, name string) (release func()) {
	f, err := nameLock(dir, name)
	if err != nil {
		return func() {}
	}

	if sharedFlock(f) != nil {
		_ = f.Close()

		return func() {}
	}

	return func() { _ = f.Close() }
}

// trySweepName runs take under an exclusive claim on a name, if nobody holds
// it, and says whether it ran.
func trySweepName(dir, name string, take func()) bool {
	f, err := nameLock(dir, name)
	if err != nil {
		return false
	}
	defer f.Close()

	if tryFlock(f) != nil {
		return false
	}

	take()

	return true
}

// storeCeilingCap is the most the default ceiling ever is.
const storeCeilingCap = 200 << 30

// storeCeiling is EARTH_STORE_MAX's value for the guest, in bytes.
//
// The operator's size if they gave one, `0` meaning no ceiling; otherwise the
// smaller of a quarter of the host's disk and 200G. A store is a cache: past
// that it is keeping layers worth less than the disk they hold. Nonsense is the
// default rather than no ceiling, and an unmeasured disk is no ceiling rather
// than a guess.
//
// **Only for a store on its own disk.** The guest caps the filesystem the store
// is on, and a store shared from the host is on the host's whole disk: 3.0T used
// read as 2.8T over a 200G ceiling, and the guest collected every layer.
func storeCeiling(ownDisk bool, setting string, hostSize uint64) string {
	if !ownDisk {
		return "0"
	}

	if setting != "" {
		n, err := store.ParseSize(setting)
		if err == nil {
			return strconv.FormatUint(n, 10)
		}
	}

	if hostSize == 0 {
		return "0"
	}

	return strconv.FormatUint(min(hostSize/4, storeCeilingCap), 10)
}
