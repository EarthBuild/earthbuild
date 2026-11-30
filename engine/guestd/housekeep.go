package guestd

import (
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strconv"
	"syscall"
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

// hostShortFrom reads EnvHostShort. Nonsense is no shortfall: a typo must not
// be read as an instruction to empty the store.
func hostShortFrom(v string) uint64 {
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return 0
	}

	return n
}

// targetFree is how much the store should have free once collected.
//
// The guest's own target, or the host's shortfall on top of what is already
// free, whichever asks for more. The shortfall only reaches the host once the
// freed blocks are trimmed - see trimAfterCollecting.
func targetFree(want, free, hostShort uint64) uint64 {
	if hostShort == 0 {
		return want
	}

	return max(want, free+hostShort)
}

// trimStamp records the last trim, in the store's root.
const trimStamp = ".trimmed"

// trimEvery is the least time between trims.
//
// A trim walks only free space and took 0.26s on an empty 512G image, but a
// build starts an agent and builds arrive dozens a minute while iterating.
const trimEvery = time.Hour

func trimDue(stamp string, now time.Time) bool {
	info, err := os.Stat(stamp)

	return err != nil || now.Sub(info.ModTime()) >= trimEvery
}

// trimTargets is one existing path per filesystem, in the order given.
func trimTargets(paths []string) []string {
	var (
		out  []string
		seen = map[uint64]bool{}
	)

	for _, p := range paths {
		var st syscall.Stat_t

		if syscall.Stat(p, &st) != nil {
			continue
		}

		dev := uint64(st.Dev) //nolint:unconvert // int32 on darwin, uint64 on linux

		if seen[dev] {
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
	if !guest.OwnsMachine() || len(paths) == 0 {
		return
	}

	stamp := filepath.Join(paths[0], trimStamp)
	if !trimDue(stamp, time.Now()) {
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
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

		err := cmd.Start()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: could not start a trim of %s, so space freed there"+
				" stays held on the host until a later one: %v\n", label(), p, err)

			continue
		}

		_ = cmd.Process.Release()
	}
}
