// Package layer captures a filesystem tree as a layer identity.
//
// A layer's digest is what the action cache stores and what a fleet worker
// transfers, so two properties are load-bearing. It must be **deterministic** -
// the same tree on two machines yields the same digest, or the cache is a
// lottery (I1). And it must be **complete** with respect to green paper §3.3 -
// anything a step can observe about a file and that this function ignores is a
// difference two layers can carry while claiming to be the same, which is a
// false cache hit rather than a rounding error.
package layer

import (
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/ir"
)

// Capture is what a tree yielded: two digests over the same walk.
//
// The pair exists because "what do I restore?" and "did this step behave
// deterministically?" are different questions, and one digest cannot answer
// both. Creating a directory stamps it with the wall clock, so two runs of an
// identical step produce different identities - faithful, and useless as a
// determinism screen.
type Capture struct {
	// ID is the layer's identity: every field of green paper §3.3, timestamps
	// included. This is what 𝔄 stores and what a restore must reproduce.
	ID ir.NodeID
	// Content answers "the same bytes and structure?" - identical to ID except
	// that mtimes are excluded. Determinism screening (§6) compares this, so a
	// step is judged on what it produced rather than on when it ran.
	Content ir.NodeID

	// Sockets is how many socket inodes the walk left out.
	//
	// **Counted rather than dropped in silence.** A socket is not a member of a
	// layer (see the walk), and a capture that quietly discards what it was
	// given is a capture that lies about what it saw. Nothing acts on this; it
	// exists so a build that somehow depended on one can be told.
	Sockets int
	// Bytes is the total size of file contents, for the scheduler's cost model:
	// a fleet scheduler that estimates time but not bytes places work as though
	// transfers were free.
	Bytes int64
	// Marked says the tree carries whiteout markers - a deletion recorded as a
	// `.wh.` entry rather than as an absence.
	//
	// **Answered by the walk that was happening anyway.** Materialising a layer
	// has to know this, and the only way to find out is to look at every entry;
	// a layer that has just been captured has *been* looked at, so asking again
	// later is a second walk of a tree whose answer has not changed. The cost of
	// not carrying it was 7.1 seconds of an 8 second build, in 36 scans of
	// layers that had each been walked once already (E561).
	Marked bool
}

// Take captures the tree at root.
func Take(root string) (Capture, error) { return TakeIn(root, IDMap{}, IDMap{}) }

// TakeIn is Take with ownership translated as a namespace sees it.
//
// A layer's identity is always in **store terms**, whoever computes it. Two
// places do: the guest, which captures a step's delta inside its user
// namespace, and `LayerStore.Verify`, which recomputes the digest on the host
// to authenticate a layer arriving from outside the trust domain (§5.3).
//
// Ownership is part of what a layer records (§3.3, E92), and the two read the
// same bytes through different mappings - a file a step made as root is uid 0
// to the guest and the invoking user to the host. Without translating, the host
// recomputes a different digest and **rejects every honest layer**: latent
// today because `Verify` has no caller until the fleet transport exists, and
// fires on S6's first day (E135).
//
// The zero maps are the identity, which is what a host-side capture wants.
func TakeIn(root string, uids, gids IDMap) (Capture, error) {
	return TakeOwnedIn(root, uids, gids, nil)
}

// TakeOwnedIn is TakeIn with ownership taken from a declaration, not the disk.
//
// **For a tree this machine restored rather than made.** An unprivileged unpack
// cannot chown, so every file lands owned by whoever ran it - and a capture that
// stats the result names a layer nobody sent. `UnpackOwned` reports what the
// stream declared and this hashes that instead, which is what makes a base
// transferable between two machines with different users at all (E313).
//
// A nil map is a tree this machine made, where the disk *is* the authority. A
// path the map does not mention falls back the same way: a declaration that
// covers some of a tree is a declaration about those paths, not a licence to
// invent ownership for the rest.
//
// The IDMap translation still applies on top, and in that order: the
// declaration is in the sender's store terms, and the maps say how this
// namespace's terms relate to the store's.
func TakeOwnedIn(
	root string, uids, gids IDMap, own map[string]Owner,
) (Capture, error) {
	return TakeOwnedKnowing(root, uids, gids, own, nil)
}

// TakeOwnedKnowing is TakeOwnedIn with some files' content digests already in
// hand, keyed by slash-separated path relative to root.
//
// **A shortcut, never a definition.** A path the map does not name is read, and
// the identity is the same either way - which is the whole of what makes this
// safe, and what `TestASuppliedDigestGivesTheSameIdentityAsReadingTheFile`
// pins. The green paper's I3 says a cache hit is never false; two ways of
// deciding what a layer contains is exactly how that stops being true, so the
// fold below is untouched and only the source of one field moves.
//
// It exists because the unpacker has the bytes. Placing a pulled image re-read
// the whole tree to digest it - 0.958s of a cold `golang:1.26-alpine` pull,
// every byte of it already hashed on the way in.
func TakeOwnedKnowing(
	root string, uids, gids IDMap, own map[string]Owner, known map[string]ir.NodeID,
) (Capture, error) {
	entries, size, sockets, err := walkKnowing(root, known)
	if err != nil {
		return Capture{}, err
	}

	return capture(declared(entries, own), size, sockets, uids, gids), nil
}

// declared applies a layer's own account of who owns it.
//
// **One place, because there are three walks and they must agree.** The
// capture, the pack and the manifest all hash ownership, and a store whose
// three disagreed would file a layer under a digest it could not reproduce and
// prove a fragment against a layer nobody has.
//
// A path the declaration does not mention keeps what the disk says. A partial
// declaration is a statement about the paths it names, not a licence to invent
// ownership for the rest - which is what a fragment's is: it covers the files
// that came with it and nothing else.
func declared(entries []entry, own map[string]Owner) []entry {
	if len(own) == 0 {
		return entries
	}

	for i := range entries {
		if o, ok := own[entries[i].path]; ok {
			entries[i].uid, entries[i].gid = o.UID, o.GID
		}
	}

	return entries
}

// capture hashes a walked tree, which is the half TakeIn and TakeExcluding
// share.
//
// One function, because a second place that sorted and hashed entries would be a
// second definition of what a layer *is* - and the two would agree until
// somebody edited one. Content goes through treeOf for that reason: Fold.Digest
// folds a whole stack and must land on this value for a stack of one layer.
func capture(entries []entry, size int64, sockets int, uids, gids IDMap) Capture {
	// Sorted, because directory iteration order is a property of the filesystem
	// and must not reach the digest. Paths are compared as byte strings, which
	// is locale-independent - a collation-aware sort would make identity depend
	// on the machine's locale.
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })

	full := ir.NewHasher()
	full.Count(len(entries))

	// **ID is the sequence and Content is the tree**, which is the whole
	// difference between the two tiers. A layer's identity is what this machine
	// captured, mtimes and all (I8); its content is what a stack of it
	// materialises to, which any machine holding the same filesystem derives.
	merged := make(map[string]entry, len(entries))

	for _, e := range entries {
		// Translated before hashing, so the digest is the one the store would
		// produce rather than the one this namespace happens to see.
		e.uid = uids.Outside(e.uid)
		e.gid = gids.Outside(e.gid)

		e.hash(&full.Encoder, withTimes)

		merged[e.path] = e
	}

	return Capture{
		ID: full.Sum(), Content: rootDigestOf(merged), Bytes: size,
		Marked: marked(entries), Sockets: sockets,
	}
}

// whPrefix is how a deletion is carried between machines: an entry whose name
// says the path it names is gone.
//
// The OCI spelling, and the one this engine's own packing uses. A layer with
// none of these can be mounted as it stands, which is the question `Marked`
// exists to answer without a second walk.
const whPrefix = ".wh."

// marked reports whether any entry records a deletion.
//
// Over the entries the capture already collected, so it costs a pass over a
// slice rather than a pass over a filesystem - which on a shared store is the
// difference between microseconds and a fifth of a second (E561).
func marked(entries []entry) bool {
	for _, e := range entries {
		if strings.HasPrefix(path.Base(e.path), whPrefix) {
			return true
		}
	}

	return false
}

// Digest returns just the layer identity and size.
func Digest(root string) (ir.NodeID, int64, error) {
	c, err := Take(root)

	return c.ID, c.Bytes, err
}

// entry is one path's captured metadata: green paper §3.3, in full.
//
// Deliberately absent: atime and ctime. Reading a file changes its atime, so
// including it would make a layer's identity depend on who last read the source
// tree - a cache that misses because something looked at it.
// Ordered for size rather than for reading: one of these exists per file in a
// layer, so the eight bytes of padding the old order carried were eight bytes a
// hundred thousand times on a real base. The four `uint32`s sit together and
// fill two words exactly; scattering them among the 64-bit fields is what paid
// for the padding. TestAnEntryHasNoPaddingToSpare pins it.
type entry struct {
	path     string
	link     string // symlinks only
	hardlink string // the first path sharing this inode, if any
	xattrs   []xattr
	content  ir.NodeID // regular files only
	mtimeSec int64
	size     int64
	rdev     uint64 // device nodes only
	mode     uint32
	uid, gid uint32
	mtimeNs  uint32
}

type xattr struct{ name, value string }

// hash writes the entry into the injective encoding of green paper §1.4.
//
// Fixed-width fields go in raw; variable-width ones are length-prefixed. The
// kind byte comes first so that a symlink named "x" and a regular file named
// "x" cannot produce the same bytes by coincidence of their other fields.
// times selects whether mtimes enter a digest. See Capture.
type times bool

const (
	withTimes    times = true
	withoutTimes times = false
)

func (e entry) hash(h *ir.Encoder, t times) { e.hashAs(h, e.path, t) }

// hashAs writes the entry under a name that is not its own path.
//
// **A tree node names its members by base name**, because a subtree that
// carried its full path would be a different blob in every base that held it -
// and sharing subtrees is the whole reason for having them (see Tree).
func (e entry) hashAs(h *ir.Encoder, name string, t times) {
	h.Str(name)
	h.Byte(kindOf(e.mode))

	var fixed [4 + 4 + 4 + 8 + 4 + 8 + 8]byte

	binary.BigEndian.PutUint32(fixed[0:], hashedMode(e.mode))
	binary.BigEndian.PutUint32(fixed[4:], e.uid)
	binary.BigEndian.PutUint32(fixed[8:], e.gid)
	if t == withTimes {
		binary.BigEndian.PutUint64(fixed[12:], uint64(e.mtimeSec)) //nolint:gosec // two's complement round-trips
		binary.BigEndian.PutUint32(fixed[20:], e.mtimeNs)
	}
	binary.BigEndian.PutUint64(fixed[24:], uint64(e.size)) //nolint:gosec // never negative
	binary.BigEndian.PutUint64(fixed[32:], e.rdev)
	h.Fixed(fixed[:])

	// A digest is fixed-width by §3.1, so it needs no prefix. The variable
	// fields around it do.
	h.Fixed(e.content[:])
	h.Str(e.link)
	h.Str(e.hardlink)

	h.Count(len(e.xattrs))

	for _, x := range e.xattrs {
		h.Str(x.name)
		h.Str(x.value)
	}
}

// hashedMode is the mode a layer records, applied where an entry is built so
// that the digest, the manifest and the pack cannot come to disagree - the pack
// is a wire format and writes the mode too, so normalising only at the digest
// left a fragment whose bytes differed across platforms while its name did not.
//
// **A symlink's permission bits are an invention, and the platforms invent
// different ones.** Linux reports every symlink as 0777 and consults the bits
// for nothing; macOS reports 0755 and has an `lchmod` to change them. So the
// same layer had two names depending on which machine unpacked it, and every
// base image contains symlinks - a developer on a Mac and CI on Linux could
// share no cache entry for any of them.
//
// Fixed at 0777, which is Linux's answer and the one a tar carries. Nothing else
// is touched: a file's executable bit and a directory's mode are real properties
// of real objects and §3.3 counts them.
func hashedMode(mode uint32) uint32 {
	if fs.FileMode(mode)&fs.ModeSymlink == 0 {
		return mode
	}

	return uint32(fs.FileMode(mode)&^fs.ModePerm | 0o777)
}

// kindOf reduces the mode to its type, so the type is hashed even where a
// platform reports mode bits differently.
func kindOf(mode uint32) byte {
	switch {
	case fs.FileMode(mode)&fs.ModeSymlink != 0:
		return 'l'
	case fs.FileMode(mode).IsDir():
		return 'd'
	case fs.FileMode(mode)&fs.ModeDevice != 0:
		return 'b'
	case fs.FileMode(mode)&fs.ModeNamedPipe != 0:
		return 'p'
	case fs.FileMode(mode)&fs.ModeSocket != 0:
		return 's'
	default:
		return 'f'
	}
}

func walk(root string) ([]entry, int64, int, error) { return walkNeeding(root, true, nil) }

// walkKnowing is walk with some content digests supplied rather than read.
func walkKnowing(root string, known map[string]ir.NodeID) ([]entry, int64, int, error) {
	if len(known) == 0 {
		return walk(root)
	}

	fi, err := os.Lstat(root)
	if err == nil && !fi.IsDir() {
		return walkOne(root)
	}

	entries, size, sockets, err := walkMetadata(root, nil)
	if err != nil {
		return entries, size, sockets, err
	}

	err = fillContentsKnowing(root, entries, known)
	if err != nil {
		return nil, 0, 0, err
	}

	return entries, size, sockets, nil
}

// Excluder decides which paths a walk leaves out, relative to its root and
// slash-separated.
//
// An interface rather than the matcher itself, because `engine/ignore` knows
// about ignore files and this package knows about trees, and neither needs the
// other's vocabulary.
type Excluder interface {
	Excludes(rel string) bool
}

// TakeIgnoring captures a tree, leaving out what the excluder names.
//
// **What a build context does not include.** Everything else here digests what
// is there; a context digests what the build *said* is there, and the
// difference is untracked local files - a `node_modules` somebody installed, a
// build directory - which otherwise put the machine into the key and stop two
// checkouts of one commit sharing anything (E562).
func TakeIgnoring(root string, ex Excluder) (Capture, error) {
	return TakeIgnoringIn(root, ex, IDMap{}, IDMap{})
}

// TakeIgnoringIn is TakeIgnoring with ownership translated as TakeIn does.
//
// **A capture and its manifest have to be taken the same way.** They describe
// one tree: the digest names it and the manifest attests to it, so translating
// ownership in one and not the other produces a manifest for a layer that is
// not the one stored - which presents as a fold landing where the entry does
// not point, and makes the layer unservable to a peer. A build context has no
// maps to pass and is why the untranslated form exists; a step's capture always
// has them.
func TakeIgnoringIn(root string, ex Excluder, uids, gids IDMap) (Capture, error) {
	entries, size, sockets, err := walkNeeding(root, true, ex)
	if err != nil {
		return Capture{}, err
	}

	return capture(entries, size, sockets, uids, gids), nil
}

// walkNeeding is walk, optionally without reading any file's contents.
//
// **A pack of part of a layer does not need the rest of it read.** Every caller
// but one wants the digests: a capture is the layer's identity and a manifest
// describes every path, so both need all of them. A pack given a path list needs
// the contents of what it is sending and the metadata of what it is scaffolding,
// and hashing the remainder made a fragment cost the size of its layer - twenty
// times over, for one file of a 400-file tree (E338).
//
// The contents of what survives the filter are filled in afterwards, by
// `fillContents`, which is the only place that knows what survived.
func walkNeeding(root string, contents bool, ex Excluder) ([]entry, int64, int, error) {
	// A root that is itself a file is handled whole by walkOne, contents
	// included, and its entry is named by its basename rather than by a path
	// under the root - so filling it again would look for `f/f`. The single-file
	// case is the one where the split below does not apply.
	fi, err := os.Lstat(root)
	if err == nil && !fi.IsDir() {
		return walkOne(root)
	}

	entries, size, sockets, err := walkMetadata(root, ex)
	if err != nil || !contents {
		return entries, size, sockets, err
	}

	err = fillContents(root, entries)
	if err != nil {
		return nil, 0, 0, err
	}

	return entries, size, sockets, nil
}

// walkMetadata is the ordered half: every entry, without any file's contents.
func walkMetadata(root string, ex Excluder) ([]entry, int64, int, error) {
	// A root that is itself a file is digested as one entry named by its base.
	// The walk below skips its own root - correct for a directory, where the root
	// is the layer rather than a member of it - which for a file meant hashing
	// nothing at all, so every file shared one identity.
	fi, err := os.Lstat(root)
	if err == nil && !fi.IsDir() {
		return walkOne(root)
	}

	var (
		entries []entry
		size    int64
		sockets int
		// inodes maps an inode to the first path that claimed it, which is how
		// hardlink identity is captured: two paths sharing an inode are not two
		// independent copies, and a layer that recorded them as such would lose
		// the link on restore.
		inodes = map[uint64]string{}
	)

	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return fmt.Errorf("relative path of %s: %w", p, relErr)
		}

		if rel == "." {
			return nil // the root itself is the layer, not a member of it
		}

		// **Whole subtrees, not entry by entry.** An excluded directory is not
		// descended into, which is the difference between skipping a
		// `node_modules` and walking it to discard every file - 958MB and three
		// seconds on this repository's own examples (E562).
		if ex != nil && ex.Excludes(filepath.ToSlash(rel)) {
			if d.IsDir() {
				return fs.SkipDir
			}

			return nil
		}

		info, relErr := d.Info()
		if relErr != nil {
			return fmt.Errorf("stat %s: %w", p, relErr)
		}

		// **A socket is a live process's address, and no process crosses a step
		// boundary.** `connect` with nothing listening is ECONNREFUSED, so a
		// captured socket can never be connected to by anything - it is a
		// zero-byte file of a type nothing can use.
		//
		// A FIFO is the opposite and is kept: a named pipe with no reader or
		// writer still works, and a later step that opens it gets a pipe. tar
		// draws the same line, having `TypeFifo` and no socket typeflag at all.
		//
		// Keeping one cost three ways. The guest cannot recreate a socket and
		// substituted a FIFO, so capture, materialise and recapture did not
		// agree and a Φ-squash (4.8) of a range holding one disagreed with the
		// range it flattened. tar cannot carry one, so the same layer exported
		// and re-read lost it. And whether one exists at all depends on whether
		// a daemon ran during the step and unlinked on exit - cache-key noise
		// for no function.
		if info.Mode()&fs.ModeSocket != 0 {
			sockets++

			return nil
		}

		e := entry{
			path:     filepath.ToSlash(rel),
			mode:     hashedMode(uint32(info.Mode())),
			mtimeSec: info.ModTime().Unix(),
			mtimeNs:  uint32(info.ModTime().Nanosecond()), //nolint:gosec // < 1e9
		}

		platformMeta(&e, info, inodes)

		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, linkErr := os.Readlink(p)
			if linkErr != nil {
				return fmt.Errorf("read symlink %s: %w", p, linkErr)
			}

			// The target string, never what it points at: following it would
			// make this layer's identity depend on a tree outside it.
			e.link = target

		case info.Mode().IsRegular():
			e.size = info.Size()
			size += info.Size()

			// Contents are not read here even when they are wanted. The walk is
			// ordered and one file at a time; hashing is neither, and it is
			// where the time goes - a capture of a 267MB base image spent 1.98s
			// of its 2s in this one line, on one core of however many the
			// machine has. See fillContents.
		}

		xs, relErr := readXattrs(p)
		if relErr == nil {
			e.xattrs = xs
		}

		entries = append(entries, e)

		return nil
	})
	if err != nil {
		return nil, 0, 0, fmt.Errorf("capture %s: %w", root, err)
	}

	return entries, size, sockets, nil
}

// walkOne captures a single file as a one-entry layer.
//
// A root that is itself a socket captures to nothing, for the reason the walk
// gives: it is an address for a process that no longer exists.
func walkOne(p string) ([]entry, int64, int, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("stat %s: %w", p, err)
	}

	if fi.Mode()&fs.ModeSocket != 0 {
		return nil, 0, 1, nil
	}

	e := entry{
		path:     filepath.Base(p),
		mode:     hashedMode(uint32(fi.Mode())),
		mtimeSec: fi.ModTime().Unix(),
		mtimeNs:  uint32(fi.ModTime().Nanosecond()), //nolint:gosec // < 1e9
	}

	platformMeta(&e, fi, map[uint64]string{})

	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		target, linkErr := os.Readlink(p)
		if linkErr != nil {
			return nil, 0, 0, fmt.Errorf("read symlink %s: %w", p, linkErr)
		}

		e.link = target

	case fi.Mode().IsRegular():
		e.size = fi.Size()

		e.content, err = contentDigest(p)
		if err != nil {
			return nil, 0, 0, err
		}
	}

	xs, err := readXattrs(p)
	if err == nil {
		e.xattrs = xs
	}

	return []entry{e}, e.size, 0, nil
}

// digested counts the files whose contents have been read.
//
// **Because the property is how many files are read, not how long that takes.**
// The first test of E338 compared the time to pack one file out of a small layer
// against the same file out of a large one - which is a ratio of two clocks, and
// tripped its own bound under load while being a factor of five clear when run
// alone. A count is exact, fast, and says the thing (E350).
var digested atomic.Int64

// DigestedForTest is how many files this package has read the contents of.
//
// Exported for a test in this package's own directory rather than a seam a
// caller could set: nothing is injected, so nothing can be got wrong by it.
func DigestedForTest() int64 { return digested.Load() }

func contentDigest(p string) (ir.NodeID, error) {
	digested.Add(1)

	f, err := os.Open(p) //nolint:gosec // the path came from walking the tree
	if err != nil {
		return ir.NodeID{}, fmt.Errorf("open %s: %w", p, err)
	}

	defer f.Close()

	// Unframed: a file's contents are the whole message, so there are no fields
	// to stage and NewHasher's buffer would only add a copy per file.
	h := ir.NewStreamHasher()

	// Streamed rather than read whole: a layer may contain a file larger than
	// the machine's memory, and a capture that dies on one is a capture that
	// works until it matters.
	//
	// **Through our own buffer, not io.Copy.** *os.File is a WriterTo, so
	// io.Copy hands it the copy and it writes 32 KiB at a time - and BLAKE3
	// only reaches its SIMD width given more than that: 1.05 GB/s against
	// 4.3 GB/s at 1 MiB on the x86 box. The four Go toolchain binaries a `go
	// build` executes are 58 MB, and hashing them was the tail of every traced
	// Go step. A plain Read loop, because io.CopyBuffer would take the same
	// WriterTo shortcut and ignore the buffer.
	bp := contentBuffers.Get().(*[]byte) //nolint:forcetypeassert // the pool holds nothing else
	defer contentBuffers.Put(bp)

	buf := *bp

	for {
		n, readErr := f.Read(buf)
		_, _ = h.Write(buf[:n]) // a hash never fails a write

		if readErr == io.EOF {
			break
		}

		if readErr != nil {
			return ir.NodeID{}, fmt.Errorf("read %s: %w", p, readErr)
		}
	}

	return h.Sum(), nil
}

// contentBuffer is how much of a file is handed to ℋ at once.
const contentBuffer = 1 << 20

// contentBuffers are pooled: a capture digests files on many goroutines at once,
// and a mebibyte allocated per file would be most of a small file's cost.
var contentBuffers = sync.Pool{New: func() any {
	b := make([]byte, contentBuffer)

	return &b
}}

// ObservedOwnerForTest makes a walk report ownership other than the disk's, and
// puts it back when the test ends.
//
// In a normal file rather than an `_test.go` one because the tests that need it
// are in `engine/fleet`: E313 is a fault of the *store*, and reproducing it
// where it bit is the point. Named as this repo names its other seams.
//
// A test that swaps this cannot be parallel - it is a package variable, and what
// it races against is every other test that captures a tree. Enforced below.
func ObservedOwnerForTest(t *testing.T, fn func(uid, gid uint32) (uint32, uint32)) {
	t.Helper()

	// **The rule, enforced rather than written down.** `t.Setenv` fails a test
	// that has called `t.Parallel`, which is exactly the condition a package
	// variable cannot survive - and saying so in a comment was not enough: two
	// of the first three tests to use this seam were parallel, and one of them
	// corrupted an unrelated symlink test that only failed in a full run.
	t.Setenv("EARTHBUILD_LAYER_SEAM", "1")

	was := observedOwner
	observedOwner = fn

	t.Cleanup(func() { observedOwner = was })
}

// fillContents reads the files these entries name.
//
// The second half of a walk that skipped them. Only regular files have contents;
// a directory carried along to scaffold a fragment has none, and asking for one
// would read a directory as a file.
func fillContents(root string, entries []entry) error {
	return fillContentsKnowing(root, entries, nil)
}

// fillContentsKnowing is fillContents with some digests already in hand. A path
// the map does not name is read exactly as before; see TakeOwnedKnowing for why
// that fallback is the point rather than a convenience.
func fillContentsKnowing(root string, entries []entry, known map[string]ir.NodeID) error {
	// Hashing is CPU-bound and every file is independent of every other: each
	// worker writes to its own index of a slice that is already the right
	// length, so nothing is shared and nothing needs ordering. A capture of a
	// 267MB base image spent 1.98 seconds reading files on a single core, and
	// every RUN in every build pays a capture.
	//
	// Bounded by CPU count. The work is hashing rather than waiting, so more
	// goroutines than cores buys nothing and costs scheduling.
	workers := min(runtime.NumCPU(), len(entries))
	if workers < 2 {
		return fillRange(root, entries, 0, len(entries), known)
	}

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		bad  error
		next atomic.Int64
	)

	for range workers {
		wg.Go(func() {
			// Claimed one at a time rather than sliced into equal parts: a
			// layer's files vary in size by orders of magnitude, and a fixed
			// split leaves one worker holding every large file while the rest
			// finish early.
			for {
				i := int(next.Add(1)) - 1
				if i >= len(entries) {
					return
				}

				err := fillRange(root, entries, i, i+1, known)
				if err != nil {
					mu.Lock()

					if bad == nil {
						bad = err
					}

					mu.Unlock()

					return
				}
			}
		})
	}

	wg.Wait()

	return bad
}

// fillRange reads the contents of entries[from:to].
func fillRange(root string, entries []entry, from, to int, known map[string]ir.NodeID) error {
	for i := from; i < to; i++ {
		if !fs.FileMode(entries[i].mode).IsRegular() {
			continue
		}

		// Already hashed by whoever wrote the bytes. The digest is the same
		// function over the same bytes, so this is the read being skipped and
		// not a different answer being accepted.
		d, ok := known[entries[i].path]
		if ok {
			entries[i].content = d

			continue
		}

		d, err := contentDigest(filepath.Join(root, filepath.FromSlash(entries[i].path)))
		if err != nil {
			return err
		}

		entries[i].content = d
	}

	return nil
}
