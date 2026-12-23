//go:build darwin

package exec

import (
	"errors"
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/EarthBuild/earthbuild/engine/guest"
	"github.com/EarthBuild/earthbuild/engine/guestd"
	"golang.org/x/sys/unix"
)

// HousekeepCommand is the argument that makes this binary the sweeper rather
// than the CLI. Dispatched in main before flag parsing, beside the guest agent.
const HousekeepCommand = "__earth-housekeep"

// housekeepDir holds the sweep's stamp, lock and log, and a record per sandbox
// of when it was last used.
func housekeepDir() string {
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}

	return filepath.Join(cache, "earthbuild", "sandboxes")
}

// containerData is where the container service keeps its volumes. Read only
// for evidence of use; a layout that moves gives no evidence, which keeps a
// sandbox longer rather than taking it sooner.
func containerData() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}

	return filepath.Join(home, "Library", "Application Support", "com.apple.container")
}

// noteUseAndMaybeSweep records this build's sandbox as used, and once a day
// starts a sweep in a process of its own.
//
// **Detached, so no build waits on it and none can cut it short.** Removing a
// machine and then its volume is two commands, and a build exiting between them
// leaks the volume with nothing left that could reuse it - which is why
// reapStranded runs on the critical path. A sweep of idle machines can take
// seconds, so it gets its own session instead.
//
// Returns the release of a shared claim on the name, to be held until the
// sandbox is running: see holdSandboxName.
func noteUseAndMaybeSweep(name string) (release func()) {
	// A test's sandboxes are its own to remove, and a test binary re-executed
	// with HousekeepCommand would run the test suite.
	if testing.Testing() {
		return func() {}
	}

	dir := housekeepDir()
	release = holdSandboxName(dir, name)
	recordUse(dir, name)

	if !housekeepingDue(filepath.Join(dir, ".swept"), time.Now()) {
		return release
	}

	self, err := os.Executable()
	if err != nil {
		return
	}

	cmd := osexec.Command(self, HousekeepCommand) //nolint:gosec,noctx // this binary, detached on purpose
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}

	return release
}

// HousekeepMain sweeps sandboxes nobody has used for sandboxIdleAfter.
//
// One sweeper at a time, by flock; the stamp is written first so a sweep that
// fails is not retried by every build that day. What it takes is logged to
// `sweep.log` beside the records, the only place anybody will look for it.
func HousekeepMain() {
	dir := housekeepDir()

	err := os.MkdirAll(dir, 0o700)
	if err != nil {
		return
	}

	lock, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return
	}
	defer lock.Close()

	if tryFlock(lock) != nil {
		return
	}

	_ = os.WriteFile(filepath.Join(dir, ".swept"), nil, 0o600)

	logf, err := os.OpenFile(filepath.Join(dir, "sweep.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer logf.Close()

	sweepIdle(dir, logf)
}

func sweepIdle(dir string, log *os.File) {
	containers := listContainers()
	if containers == nil {
		return
	}

	ctx, cancel := briefly()
	out, err := osexec.CommandContext(ctx, "container", "volume", "ls").Output()

	cancel()

	if err != nil {
		return
	}

	volumes := ParseVolumes(out)
	now := time.Now()
	used := map[string]time.Time{}

	// Only this engine's names are recorded: anything else in the listing is
	// someone else's machine, and idleSandboxes would not take it anyway.
	for name := range containers {
		if strings.HasPrefix(name, sandboxPrefixVM) {
			used[name] = lastUsed(dir, name, volumeWritten(name), now)
		}
	}

	for _, name := range volumes {
		used[name] = lastUsed(dir, name, volumeWritten(name), now)
	}

	for _, name := range idleSandboxes(containers, volumes, used, now, "") {
		// Under an exclusive claim, so a build booting this name waits or is
		// waited for; see holdSandboxName.
		took := trySweepName(dir, name, func() { takeIdle(dir, name, containers, used, now, log) })
		if !took {
			fmt.Fprintf(log, "%s keep %s: a build is starting it\n", stampNow(), name)
		}
	}
}

// takeIdle removes one idle sandbox and its volume, under its name's claim.
func takeIdle(dir, name string, containers map[string]string, used map[string]time.Time,
	now time.Time, log *os.File,
) {
	// Asked again under the claim: a build may have used it since the listing.
	// Not `rm -f`, so a machine that is running is refused.
	if now.Sub(lastUsed(dir, name, volumeWritten(name), now)) < sandboxIdleAfter {
		return
	}

	if _, ok := containers[name]; ok {
		rmCtx, rmCancel := briefly()
		rmOut, err := osexec.CommandContext(rmCtx, "container", "rm", name).CombinedOutput() //nolint:gosec // fixed argv

		rmCancel()

		if err != nil {
			fmt.Fprintf(log, "%s keep %s: remove refused: %v: %s\n", stampNow(), name, err, rmOut)

			return
		}
	}

	size := volumeAllocated(name)

	volCtx, volCancel := briefly()
	volOut, err := osexec.CommandContext(volCtx, "container", "volume", "rm", volumeFor(name)).CombinedOutput() //nolint:gosec // fixed argv

	volCancel()

	if err != nil {
		fmt.Fprintf(log, "%s took %s, volume kept: %v: %s\n", stampNow(), name, err, volOut)

		return
	}

	_ = os.Remove(filepath.Join(dir, name))

	fmt.Fprintf(log, "%s took %s, unused since %s, freeing %dM\n",
		stampNow(), name, used[name].UTC().Format(time.DateOnly), size>>20)
}

func stampNow() string { return time.Now().UTC().Format(time.RFC3339) }

// volumeImage is the host file behind a sandbox's volume.
func volumeImage(name string) string {
	data := containerData()
	if data == "" {
		return ""
	}

	return filepath.Join(data, "volumes", volumeFor(name), "volume.img")
}

// volumeWritten is when a sandbox's volume was last written, or zero.
func volumeWritten(name string) time.Time {
	p := volumeImage(name)
	if p == "" {
		return time.Time{}
	}

	info, err := os.Stat(p)
	if err != nil {
		return time.Time{}
	}

	return info.ModTime()
}

// volumeAllocated is the host disk a volume holds, for the log. Sparse, so the
// file's length says nothing.
func volumeAllocated(name string) uint64 {
	var st unix.Stat_t

	if unix.Stat(volumeImage(name), &st) != nil {
		return 0
	}

	return uint64(st.Blocks) * 512 //nolint:gosec // a block count is never negative
}

// hostDisk is the free space and size of the disk holding the container
// service's images, or zeros if it cannot be measured.
func hostDisk() (avail, size uint64) {
	path := containerData()
	if path == "" {
		return 0, 0
	}

	var st unix.Statfs_t

	if unix.Statfs(path, &st) != nil {
		return 0, 0
	}

	bsize := uint64(st.Bsize)

	return st.Bavail * bsize, st.Blocks * bsize
}

// hostShortSetting is EnvHostShort's value for this host: how far the disk
// holding the container service's images is below its reserve.
func hostShortSetting() string {
	return strconv.FormatUint(HostShortfall(hostDisk()), 10)
}

// storeMaxSetting is EnvStoreMax's value for this host, said in one line when
// the disk cannot give what was asked.
func storeMaxSetting(name string) string {
	avail, size := hostDisk()
	reserve := hostReserve(size)
	free := avail - min(avail, reserve)

	r := unmeasured
	held, known := volumeHeld(name)

	if known {
		r = storeRoom(held, avail, size)
	}

	asked := os.Getenv(guestd.EnvStoreMax)

	ceiling, lowered := storeCeiling(guest.StoreInVM(), asked, size, r)
	if lowered {
		switch asked {
		case "":
			asked = "the default"
		case "0":
			asked = "none"
		}

		fmt.Fprintf(os.Stderr, "the store's ceiling is %dG, not %s: the store holds %dG"+
			" and the host's disk has %dG free above its %dG reserve\n",
			r.at>>30, asked, held>>30, free>>30, reserve>>30)
	}

	return ceiling
}

// volumeHeld is the host disk a volume holds, and whether that is known. A
// volume not made yet holds nothing; one that cannot be read is unknown.
func volumeHeld(name string) (uint64, bool) {
	img := volumeImage(name)
	if img == "" {
		return 0, false
	}

	var st unix.Stat_t

	err := unix.Stat(img, &st)
	if errors.Is(err, unix.ENOENT) {
		return 0, true
	}

	if err != nil {
		return 0, false
	}

	return uint64(st.Blocks) * 512, true //nolint:gosec // a block count is never negative
}
