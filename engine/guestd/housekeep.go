package guestd

import (
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/EarthBuild/earthbuild/engine/guest"
)

// EnvHostShort is how many bytes the host is short of its own reserve.
//
// Set by a backend whose store is a sparse image on the host's disk. The guest
// cannot see that disk, and its own free space says nothing about it: "keep 8G
// free" on a 512G image is "grow to 504G of the host". Zero or unset is no
// shortfall.
const EnvHostShort = "EARTH_HOST_SHORT"

// hostShortFrom reads EnvHostShort or EnvStoreMax, both byte counts from the
// host. Nonsense is zero - no shortfall, no cap: a typo must not be read as an
// instruction to empty the store.
func hostShortFrom(v string) uint64 {
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return 0
	}

	return n
}

// EnvStoreMax caps the used space of the store's disk, in bytes.
//
// Set by the host, which knows how big its own disk is: by default the smaller
// of a quarter of it and 200G, or what the operator asked for. Zero or unset is
// no cap. Measured on the filesystem, so cache mounts on the same disk count -
// it is the size the host sees the image grow to.
const EnvStoreMax = "EARTH_STORE_MAX"

// targetFree is how much the store's disk should have free once collected.
//
// The most any of three limits asks for: the guest's own target; the host's
// shortfall on top of what is free; and, where the disk's used space is over
// ceil, that excess on top of what is free. Freed space only reaches the host
// once trimmed - see trimAfterCollecting.
func targetFree(want, size, free, hostShort, ceil uint64) uint64 {
	out := want

	if hostShort > 0 {
		out = max(out, free+hostShort)
	}

	if used := size - min(free, size); ceil > 0 && used > ceil {
		out = max(out, free+used-ceil)
	}

	return out
}

// trimStamp records the last trim, in the store's root.
const trimStamp = ".trimmed"

// trimEvery is the least time between trims.
//
// A trim walks only free space and took 0.26s on an empty 512G image, but a
// build starts an agent and builds arrive dozens a minute while iterating.
const trimEvery = time.Hour

// trimServingEvery is the least time between trims while an agent serves.
//
// One agent serves a whole build, and a cold midnight-node build freed 150G of
// blocks in 24 minutes while the guest used 22G. ext4 walks only the groups
// freed in since the last trim, so a trim this often is cheap.
const trimServingEvery = 3 * time.Minute

func trimDue(stamp string, now time.Time) bool {
	return trimDueAfter(stamp, now, trimEvery)
}

func trimDueAfter(stamp string, now time.Time, every time.Duration) bool {
	info, err := os.Stat(stamp)

	return err != nil || now.Sub(info.ModTime()) >= every
}

// trimWhileServing calls trim every interval until done closes.
func trimWhileServing(done <-chan struct{}, every time.Duration, trim func()) {
	tick := time.NewTicker(every)
	defer tick.Stop()

	for {
		select {
		case <-done:
			return
		case <-tick.C:
			trim()
		}
	}
}

// trimTargets is one existing path per filesystem, in the order given.
func trimTargets(paths []string) []string {
	var (
		out  []string
		seen = map[uint64]bool{}
	)

	for _, p := range paths {
		dev, ok := deviceOf(p)
		if !ok || seen[dev] {
			continue
		}

		seen[dev] = true

		out = append(out, p)
	}

	return out
}

// trimAfterCollecting hands freed blocks back to the host.
//
// **Collection alone frees nothing the host can see.** The VM's disks are
// sparse images; deleting a file frees blocks in the guest and leaves the image
// at its high-water mark. One sandbox held a 508G store image and a 201G scratch
// image while its guest used 495G and 5G of them, on a host that had run out of
// disk. A trim discards the free blocks and the host punches them out of the
// image: that scratch image went from 201G to 6.4G in 42s.
//
// **Detached, because the agent does not live that long.** It exits when its
// build's session closes, and a three-second build ends long before a 42-second
// trim; run as a child, the trim died with it and freed nothing. Each fstrim
// gets a session of its own and outlives the agent in a VM that stays up.
// Output goes to a log beside the stamp, where nothing reads it on every build.
//
// Only where this guest owns its machine: on the namespace backend the store is
// a directory on the host's own disk, and trimming that is the host's business.
func trimAfterCollecting(paths ...string) {
	trimIfDue(trimEvery, paths...)
}

// trimIfDue is [trimAfterCollecting] with every as the least time between
// trims, shared through the stamp by every agent in the VM.
func trimIfDue(every time.Duration, paths ...string) {
	if !guest.OwnsMachine() || len(paths) == 0 {
		return
	}

	stamp := filepath.Join(paths[0], trimStamp)
	if !trimDueAfter(stamp, time.Now(), every) {
		return
	}

	// Stamped before trimming, so two agents starting together do not both
	// walk the disk.
	err := os.WriteFile(stamp, nil, 0o600)
	if err != nil {
		return
	}

	logf, err := os.OpenFile(stamp+".log", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	defer logf.Close()

	for _, p := range trimTargets(paths) {
		cmd := osexec.Command("fstrim", "-v", p) //nolint:gosec,noctx // our own paths, detached on purpose
		cmd.Stdout, cmd.Stderr = logf, logf
		cmd.SysProcAttr = detached()

		err := cmd.Start()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: could not start a trim of %s, so space freed there"+
				" stays held on the host until a later one: %v\n", label(), p, err)

			continue
		}

		_ = cmd.Process.Release()
	}
}
