package guest

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/EarthBuild/earthbuild/engine/core"
	"github.com/EarthBuild/earthbuild/engine/ir"
	"github.com/EarthBuild/earthbuild/engine/layer"
	"github.com/EarthBuild/earthbuild/engine/timing"
	"github.com/EarthBuild/earthbuild/engine/trace"
)

// recordSightings turns what a step was seen to look at into an observation.
//
// The same shape as observeDest and for the same reasons. A path the step named
// is digested *in the mount* - so the value is the one the store would produce
// rather than the one this namespace sees - and a path that is not there is a
// negative lookup rather than an omission: the step behaved as it did **because**
// nothing was there, and a base where something is would build differently
// (§3.4, I3).
func (s *Server) recordSightings(
	h core.Handle, root string, seen trace.Sightings, provided []string,
	own func(string) bool,
) {
	w := s.watcherFor(h)

	if seen.Incomplete {
		// The tracer's own reasons, not a fresh one: it knows whether a call was
		// in another architecture's numbering or a path could not be read, and
		// that is the difference between a fixable gap and a permanent one.
		w.lose(seen.Why...)
	}

	uids, gids := OwnIDMaps()

	opened := make(map[string]bool, len(seen.Opened))
	for _, p := range seen.Opened {
		opened[p] = true
	}

	var wanted []sighted

	for _, p := range seen.Paths {
		// The name the tracer used, kept because `Opened` is keyed on it and p
		// is renamed below to the name the base holds. Checking the renamed one
		// would match nothing for exactly the paths that get renamed, which is
		// every path inside the step's own root - so the narrowing would look
		// like it worked and quietly record no listing at all.
		outside := p

		// The tracer resolves a path as *it* sees it, outside the step's root,
		// so some arrive by their outside name:
		// `/var/lib/earthbuild/scratch/mounts/h-3452187907/merged/usr/lib/...`.
		//
		// Two different things wear that prefix, and they need opposite
		// treatment (E497, E498):
		//
		//   - the root itself is this engine's machinery and is not part of any
		//     base. Recorded as a negative it claims a path was absent from a
		//     base it does not belong to.
		//   - anything *under* it is a real file, named from outside. Dropping
		//     it loses a genuine input; keeping the outside name stores a path
		//     with a per-build id in it, which can match nothing on a later
		//     build. In a real profile that was half the entries: the same
		//     files twice, once each way.
		//
		// So the root is dropped and the rest is renamed to what the step calls
		// it - which is what the base holds it under, and the only name a later
		// build can compare.
		kept, worth := worthRecording(p, root, provided)
		if !worth {
			continue
		}

		p = kept

		at := filepath.Join(root, filepath.Clean("/"+p))
		wanted = append(wanted, sighted{p: p, abs: at, list: opened[outside]})
	}

	endRead := timing.Phase("guest:sightings:read", strconv.Itoa(len(wanted))+" paths, "+
		strconv.Itoa(sightReaders(len(wanted)))+" readers")
	digests := sightAll(wanted, own, uids, gids)
	endRead()

	// Applied in the order sighted, whatever order the digests finished in: an
	// observation is a key, and a key that varied with scheduling is not one.
	for i, sight := range wanted {
		p, got := sight.p, digests[i]
		id, err := got.id, got.err

		// **A file the step made is not a file it read.** `printf > f && cat f`
		// is a real read of a path the base cannot hold, so recording it as an
		// input makes the prediction stale on every later build (E696). A path
		// the step *edited* is a different thing and is kept: the read was of
		// the base, and dropping it would be a false hit (I3).
		//
		// Asked of the name the base would hold it under, and asked with the
		// reads, because it is a filesystem question too.
		if got.own {
			continue
		}

		switch {
		case err == nil:
			w.read(p, id)

			// **A symlink is a gap this cannot close**, exactly as it is for a
			// copy's destination - see observeDest, which has always said so.
			// `PathDigestIn` digests the entry *at* the path, and for a link
			// that is its mode, ownership and target string, never the bytes
			// it leads to. Two bases agreeing about the link and differing
			// about its target then satisfy one prediction: I3 by omission.
			//
			// The kernel resolves the link inside a single `openat`, so the
			// tracer sees one path and never the target - there is no second
			// sighting to save this, and the shape is ordinary rather than
			// contrived: `/usr/bin/cc`, an `/etc/alternatives` entry, a
			// `libfoo.so.1` beside the real `libfoo.so.1.2.3`, all of which a
			// base bump changes behind an identical link.
			//
			// Followed, and declared lossy only where it cannot be. See
			// followLink: both the link and what it bottoms out to are
			// recorded, so a repoint and an edit are each caught, and every
			// way of not reaching the bottom - an escape, a loop, a depth -
			// falls back to declaring the gap.
			if got.link {
				// followLink says why on every path it fails, so nothing is
				// added here: a gap with a reason is the one a reader can act
				// on, and a bare second call would bury it.
				_ = s.followLink(w, root, p, uids, gids)
			}

			// **A directory is also enumerated, and the read cannot say so.**
			// PathDigestIn digests the entry at the path - for a directory its
			// own mode and ownership - which is unchanged by a file appearing
			// inside it. So a step that lists rather than reads (`find`, `ls`,
			// a shell glob, every compiler that scans a source directory) was
			// keyed on nothing that moves when the directory's contents do, and
			// took an L2 hit against a base holding different files: I3, the
			// one failure this design exists to prevent.
			//
			// **Only a directory the step opened.** `getdents` needs a
			// descriptor and a descriptor needs an open, so an opened directory
			// is a sound over-approximation of an enumerated one - while a
			// directory merely stat'ed is one the step walked *past*, which
			// every step does to every ancestor of everything it reads.
			// Recording those too was the first version of this fix and it
			// re-ran `RUN cat /c/f.txt` whenever any sibling of `f.txt`
			// appeared. A tracer that lost the distinction would have to keep
			// the wide rule, since erring is only allowed in one direction; this
			// one keeps it.
			if got.listed {
				w.list(p, got.listing)
			}

		case errors.Is(err, fs.ErrNotExist):
			w.absent(p)

		default:
			// Neither a read nor an absence. A permission failure says nothing
			// about what is there, and recording it as either would be a claim
			// the guest cannot make.
			w.lose()
		}
	}
}

// under reports whether a path is at or inside one of these mount points.
//
// On path components, not on characters: `/etc/resolv.conf.bak` is a file in the
// base and starts with `/etc/resolv.conf`. A prefix match would drop it, and the
// mistake is silent in the safe direction - a lost read is a miss - which is
// exactly why it would never be found.
func under(path string, points []string) bool {
	clean := filepath.Clean("/" + strings.TrimPrefix(path, "/"))

	for _, m := range points {
		at := filepath.Clean("/" + strings.TrimPrefix(m, "/"))

		if clean == at || strings.HasPrefix(clean, at+"/") {
			return true
		}
	}

	return false
}

// insideRoot renames a path the tracer saw from outside to what the step calls
// it, and reports whether it is worth recording at all.
//
// A path that is not under the root is already an inside path and is returned
// unchanged: the tracer reports both forms, depending on how the step named the
// file.
func insideRoot(p, root, mounts string) (string, bool) {
	clean := filepath.Clean(p)
	at := filepath.Clean(root)

	if clean == at {
		// The root itself: this engine's own directory, not a path in a base.
		return "", false
	}

	if rel, under := strings.CutPrefix(clean, at+string(filepath.Separator)); under {
		return filepath.Clean("/" + rel), true
	}

	// Under *another* handle's root, which is a different materialisation.
	//
	// Dropped rather than renamed. The digest is taken from this step's own
	// root, so renaming would record what *this* base holds at a path the step
	// read somewhere else - and if the two differ that is a hit the rebuild
	// would not reproduce (I3). Losing the read costs a miss; keeping it wrong
	// costs a wrong build, and the asymmetry decides it.
	//
	// 125 of one profile's entries, all `/app/package.json` and npm's own
	// files: genuine reads, resolved through a handle that was not this step's
	// (E498). What would recover them is knowing the two roots hold the same
	// bytes, which is the question the digest was going to answer anyway.
	if mounts != "" && under(clean, []string{mounts}) {
		return "", false
	}

	return p, true
}

// worthRecording is two questions asked of one path: what would the base hold
// it under, and is it the base's to describe at all.
//
// **The order is the whole of it.** The exclusion is written in the names a step
// uses from inside, so asking it first only ever saw the paths that arrived that
// way. One reported by its outside name is not under `/proc` - it is under the
// root - so it walked past the exclusion and was recorded a few lines later
// under its inside name. `/proc/10/mounts` carries a pid no later build has, so
// those steps were stale for ever: found in 4 of 12 profiles written during half
// an hour of Rust builds. The `own` check at the call site was already asked
// after the rename, for exactly this reason, and says so.
//
// What is excluded is what this engine mounted into the step - the resolver,
// `/proc`, `/dev`, a cache directory. Those are regenerated or shared, so
// recording one makes the step stale on every later build whatever it actually
// read (E222).
func worthRecording(p, root string, provided []string) (string, bool) {
	if root != "" {
		// The directory handles live in, derived from the root rather than
		// asked of the Server: `mountStore()` answers where the *host* side
		// puts them, which is not where this guest's materialiser does - 125
		// entries went on being recorded while that was the question being
		// asked (E498).
		//
		// A root is `<mounts>/h-1234/merged`, so its grandparent is `<mounts>`.
		// Structural, and the structure is this package's own.
		inside, ok := insideRoot(p, root, filepath.Dir(filepath.Dir(root)))
		if !ok {
			return "", false
		}

		p = inside
	}

	if under(p, provided) {
		return "", false
	}

	return p, true
}

// sighted is a path worth recording.
type sighted struct {
	p    string // as the base holds it
	abs  string // where it is read
	list bool   // opened, so possibly enumerated: its listing is an input too
}

// digested is what reading one sighted path found.
type digested struct {
	own     bool // made by the step, so neither read nor recorded
	id      ir.NodeID
	err     error
	link    bool // a symlink, whose target has to be followed
	listing ir.NodeID
	listed  bool
}

// sightReaders is how many paths are read at once: the CPUs this process may
// use, at most 16, and never more than there are paths.
func sightReaders(paths int) int { return min(runtime.GOMAXPROCS(0), 16, paths) }

// sightAll reads every sighted path, answered in the order given.
//
// **Concurrently, because the cost is calls.** Each path is an lstat, an open, a
// read, an xattr listing and a close, and a `go build` names thousands: 5362
// in one edit-rebuild, 0.30s of a 0.66s step when done one after another, on
// the critical path of every traced build. Bounded by the CPUs, so a step that
// names a hundred thousand paths does not hold a hundred thousand descriptors.
//
// Only reads happen here. What is recorded, and in what order, stays with the
// caller's single loop - an observation is a key, and one that varied with
// scheduling would not be.
func sightAll(paths []sighted, own func(string) bool, uids, gids layer.IDMap) []digested {
	out := make([]digested, len(paths))

	one := func(i int) {
		d := &out[i]

		if own != nil && own(paths[i].p) {
			d.own = true

			return
		}

		d.id, d.err = layer.PathDigestIn(paths[i].abs, uids, gids)
		if d.err != nil {
			return
		}

		fi, err := os.Lstat(paths[i].abs)
		d.link = err == nil && fi.Mode()&fs.ModeSymlink != 0

		if paths[i].list {
			d.listing, err = layer.ListingDigestAt(paths[i].abs)
			d.listed = err == nil
		}
	}

	workers := sightReaders(len(paths))

	var (
		next atomic.Int64
		wg   sync.WaitGroup
	)

	for range workers {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(paths); i = int(next.Add(1)) - 1 {
				one(i)
			}
		})
	}

	wg.Wait()

	return out
}
