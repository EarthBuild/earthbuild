package exec

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/EarthBuild/earthbuild/engine/core"
	"github.com/EarthBuild/earthbuild/engine/guest"
	"github.com/EarthBuild/earthbuild/engine/image"
	"github.com/EarthBuild/earthbuild/engine/ir"
	"github.com/EarthBuild/earthbuild/engine/store"
)

// EnvUnpackInGuest has the guest unpack an image's layers rather than the host.
//
// **The host cannot grant what an archive declares.** An unprivileged unpack
// tolerates a refused chown, cannot create a device node, and cannot set an
// attribute in the `security.` namespace - so three mechanisms exist to paper
// over the difference between the layer an image describes and the one that
// lands. Unpacking as root inside the guest removes all three questions.
//
// It is also where the store is going, for a reason that has nothing to do with
// privilege: measured from inside the guest, unpacking one layer into the shared
// store takes 4.67s against 2.18s into the block device it owns, and reading it
// back 6.04s against 1.47s - 0.31ms per file a step opens (E511, E676, E677).
//
// This switch moves the unpack. It does not yet move the store, so with the
// layers still on the shared mount it is *slower* than doing nothing - which is
// the point of separating them: the wiring can be exercised before the move it
// is for.
const EnvUnpackInGuest = "EARTH_UNPACK_IN_GUEST"

// UnpacksInGuest reports whether an image's layers are unpacked inside the
// sandbox rather than by this machine.
//
// **A store on the guest's device implies the guest unpacks**, because the host
// cannot write a block device it does not have - so the two switches are one
// question and this is where it is asked. It was asked inline where the unpack
// is routed, which was fine while there was one reader; the case-sensitivity
// note is a second, and two spellings of one rule is the divergence this engine
// keeps finding.
//
// What it decides for that reader: a host directory that nothing is unpacked
// into cannot be the reason a build failed on a name's case, and advice about it
// is true and irrelevant - which is the shape E491 exists to keep out of a
// failure's output.
func UnpacksInGuest() bool {
	return os.Getenv(EnvUnpackInGuest) != "" || guest.StoreInVM()
}

// unpacksInGuest is UnpacksInGuest for a sandbox that can be asked.
//
// **Asked of the sandbox, because the platform gives one answer and Linux needs
// two.** `guest.StoreInVM()` is true on darwin and false everywhere else, so a
// microVM on Linux had its images unpacked by the host into the host's own
// store - a place the guest, whose layers live on a block device the host
// cannot write, could never read them from. `FROM alpine:3.24.1` on an empty
// guest store failed every time, and every corpus figure the microVM has
// produced was against a store filled by something else.
//
// The comment above already stated the rule - "a store on the guest's device
// implies the guest unpacks, because the host cannot write a block device it
// does not have". It was right; it asked the wrong thing.
func (e *Executor) unpacksInGuest() bool {
	return os.Getenv(EnvUnpackInGuest) != "" || StoreIsInGuest(e.sb)
}

// materialiseImageInGuest fetches an image's layers and has the guest unpack
// them.
//
// The division follows what each side has. The host has the network, the
// credentials and the manifest; the guest has a filesystem that can hold what
// the archive says and, shortly, the store itself. So the blobs are fetched
// here and unpacked there.
func (e *Executor) materialiseImageInGuest(
	ctx context.Context, n *ir.Node, platform, imageRoot, root, shared string,
) (core.Result, error) {
	c, err := e.client()
	if err != nil {
		return core.Result{}, fmt.Errorf("FROM %s (%s): %w", n.Op.Args[0], n.Meta.Source, err)
	}

	if held, ok := heldImage(ctx, shared, c.StoreHas); ok {
		held.Captured = e.sb.Confines()

		return held, nil
	}

	// Beside the layers rather than in the image cache: this is where a blob
	// already goes when one is kept, and it is a directory the guest can read.
	blobs := filepath.Join(root, "blobs")

	endFetch := phase("image:fetch", n.Op.Args[0])

	// **Unpacked as each blob lands, not after all of them have.** Fetching and
	// unpacking are independent per layer and the two sides are different
	// machines, so leaving them serial gives up the whole overlap - which is
	// what `Stream` buys the host path and what this buys for a guest one.
	//
	// The configuration is not known until the manifest's own blob is read,
	// which happens after the layers, so the topmost layer's config is filed by
	// a second, cheap request rather than by holding every unpack back for it.
	var (
		unpacking sync.WaitGroup
		started   int
		ids       []ir.NodeID
		failed    []error
		idsMu     sync.Mutex
	)

	endUnpack := phase("image:unpack:guest", n.Op.Args[0])

	// **One of the two, never both.** `Fetching` announces a layer before its
	// bytes are there and `Fetched` once they have landed; the guest starts an
	// unpack either way, and starting one twice would place the same layer
	// twice and count it once.
	start := func(i int, l image.FetchedLayer) {
		// Deferred into the goroutine below: placing a blob on a sandbox with
		// no shared filesystem sends its bytes, and doing that here would send
		// each layer in turn - which is the whole overlap this function exists
		// to keep.
		host := filepath.Join(blobs, l.At)

		// Zero unless the blob is still being written, which is what tells the
		// guest to read it as it grows rather than to the end (Request.Growing).
		// **Zero for a sandbox that is sent its blobs**, whatever the setting
		// says: a growing blob is one the guest reads as the host writes it,
		// which needs a file both can see. What travels here is a copy, sent
		// once and whole, so there is nothing to grow into.
		growing := int64(0)
		if streamToGuest() && sharesBlobs(e.sb) {
			growing = l.Size
		}

		idsMu.Lock()
		for len(ids) <= i {
			ids = append(ids, ir.NodeID{})
			failed = append(failed, nil)
		}
		idsMu.Unlock()

		started++

		unpacking.Add(1)

		go func(i int, host, media string, growing int64) {
			defer unpacking.Done()

			at, perr := placeBlob(ctx, e.sb, host)
			if perr != nil {
				idsMu.Lock()
				failed[i] = perr
				idsMu.Unlock()

				return
			}

			id, _, uerr := c.UnpackLayerGrowing(ctx, at, media, nil, growing)

			idsMu.Lock()
			if uerr != nil {
				failed[i] = e.lostGuest(fmt.Errorf("unpack layer %s of %s: %w",
					l.Digest, n.Op.Args[0], uerr))
			} else {
				ids[i] = id
			}
			idsMu.Unlock()
		}(i, host, l.MediaType, growing)
	}

	opts := image.Options{
		Platform: platform, Challenges: imageRoot, Mirrors: image.MirrorsFromEnv(),
		Local: e.SavedImages,
	}
	// **Only where the guest reads the host's own file.** Streaming announces a
	// layer before its bytes have landed, so the guest can unpack it as it
	// arrives; a sandbox that is *sent* its blobs has nothing to read until the
	// send happens, and sending a blob that is still being fetched sends a
	// fraction of it.
	if streamToGuest() && sharesBlobs(e.sb) {
		opts.Fetching = start

		// **Per build, and taken back when it ends.** The answers come from the
		// fetch running now; a sandbox is reused by name and outlives any one
		// of them, so a stale answerer would field the next build's questions
		// with this build's fetch.
		ledger := image.NewLedger()
		opts.Ledger = ledger

		if teller, ok := e.sb.(interface {
			SetProgress(func(string, int64) (int64, error))
		}); ok {
			teller.SetProgress(func(blob string, have int64) (int64, error) {
				return ledger.Await(blob, have, blobPatience)
			})

			defer teller.SetProgress(nil)
		}
	} else {
		opts.Fetched = start
	}

	fetched, cfg, err := image.FetchApart(ctx, n.Op.Args[0], blobs, opts)

	endFetch()

	unpacking.Wait()
	endUnpack()

	if err != nil {
		return core.Result{}, fmt.Errorf("FROM %s (%s): %w", n.Op.Args[0], n.Meta.Source, err)
	}

	if len(fetched) == 0 || started == 0 {
		return core.Result{}, fmt.Errorf("%s has no layers", n.Op.Args[0])
	}

	for _, ferr := range failed {
		if ferr != nil {
			return core.Result{}, fmt.Errorf("FROM %s (%s): %w",
				n.Op.Args[0], n.Meta.Source, ferr)
		}
	}

	// The configuration belongs to the image and a declaration applies to what
	// comes after it, so it travels with the topmost layer - the one a later
	// step stands on. Filed by a second request, because it is not known until
	// the manifest's own blob has been read and holding every unpack back for
	// it would give up the overlap above.
	raw, err := json.Marshal(cfg)
	if err != nil {
		raw = nil
	}

	declared, err := c.FileConfig(ctx, ids[len(ids)-1], raw)
	if err != nil {
		return core.Result{}, fmt.Errorf("FROM %s (%s): %w", n.Op.Args[0], n.Meta.Source, err)
	}

	// **The guest's answer, because only the guest could write it.** A
	// declaration is a stack element (§3.2a), so naming it is not enough - a
	// base built on an element nobody wrote fails at materialise with the store
	// saying it holds neither a layer nor a declaration for it, which is how
	// this was found.
	//
	// `store.DeclarationOf` derives the same identity from the configuration
	// the host already has, and a test pins the two equal. It is the check
	// rather than the source.
	declares := declared

	if want := store.DeclarationOf(cfg); want != declares {
		return core.Result{}, fmt.Errorf(
			"FROM %s (%s): the guest wrote declaration %v and the configuration"+
				" says %v\n  a stack element named one way and looked up the"+
				" other is two elements for one image",
			n.Op.Args[0], n.Meta.Source, declares, want)
	}

	rememberImageStack(shared, ids)
	rememberDeclaration(shared, declares)

	return core.Result{
		Layers: ids, Captured: e.sb.Confines(), Declares: declares,
	}, nil
}

// storeHas is the guest's answer to which of these stack elements it holds.
type storeHas func(ctx context.Context, ids []ir.NodeID) ([]ir.NodeID, error)

// heldImage is the image's remembered stack, where the guest holds all of it.
//
// **Asked, not stated.** A store on a device the guest owns is not on the
// host's filesystem, so a host that stats it reads an empty answer and
// rebuilds everything it already had.
//
// **The declaration too, where the image has one.** A declaration is a stack
// element only the guest writes; a stack named here whose declaration the guest
// did not hold would fail at materialise, saying the store holds neither a layer
// nor a declaration for it. Asking only about layers, this refused every image
// that declared anything - nearly all of them - and each was fetched from its
// registry again on every build. A guest too old to answer for declarations
// says it does not hold one, and the image is fetched as before.
func heldImage(ctx context.Context, shared string, has storeHas) (core.Result, bool) {
	ids, ok := imageStackNamed(shared)
	if !ok {
		return core.Result{}, false
	}

	declares := declarationRemembered(shared)

	ask := ids
	if declares != (ir.NodeID{}) {
		ask = append(append([]ir.NodeID(nil), ids...), declares)
	}

	held, err := has(ctx, ask)
	if err != nil || len(held) != len(ask) {
		return core.Result{}, false
	}

	return core.Result{Layers: ids, Declares: declares}, true
}

// declarationSuffix names what an image's stack declares, beside the note of
// which layers it is.
//
// Remembered rather than recomputed, because the cheap path does not fetch the
// configuration: it finds the stack already held and returns, and a declaration
// it could not name would silently drop the environment the image asked for.
const declarationSuffix = ".declares"

func rememberDeclaration(shared string, id ir.NodeID) {
	// Same reason as `rememberImageStack`: the directory may not be there.
	err := os.MkdirAll(filepath.Dir(shared), 0o750)
	if err != nil {
		return
	}

	if id == (ir.NodeID{}) {
		_ = os.Remove(shared + declarationSuffix)

		return
	}

	_ = os.WriteFile(shared+declarationSuffix, []byte(id.String()), 0o600)
}

func declarationRemembered(shared string) ir.NodeID {
	b, err := os.ReadFile(shared + declarationSuffix) //nolint:gosec // a path this engine derived
	if err != nil {
		return ir.NodeID{}
	}

	id, err := ir.ParseNodeID(string(b))
	if err != nil {
		return ir.NodeID{}
	}

	return id
}

// blobPatience bounds how long the host will hold a guest's question about a
// blob before answering that nothing is happening.
//
// **Short, because a living fetch is never quiet.** Progress is reported every
// megabyte, about 18ms apart at the speed one connection manages, so
// forty-five seconds of silence is a fault rather than a slow registry - and
// the answer names the blob and how far it had got, which a timeout must.
const blobPatience = 45 * time.Second

// EnvStreamToGuest lets the guest unpack a layer while the host is still
// fetching it.
//
// **Off, and the second attempt to turn it on is why.** The machinery always
// worked - the guest reads a growing blob byte-for-byte and a bad digest can
// never release the last byte - but it first measured as an exact wash, because
// the guest learned how far the fetch had got from a file on the shared mount
// about 460ms stale, and gave the head start straight back in waiting (E688).
//
// Progress then moved onto the fault-in socket, which is guest-to-host already
// and has no filesystem in it, and the store moved onto the guest's own device,
// which made the unpack fast enough for a head start to be worth having. Eight
// alternating cold pairs, every one the same way: 5751ms against 4401ms at the
// median, and the phase that shortens is the one around both - 3.933s to 2.759s
// - while the largest layer's own unpack gets *longer*, 2.164s to 2.519s,
// because it now starts before its bytes arrive and is paced by the fetch. The
// waiting moved inside the work (E810).
//
// **And it is still off, because turning it on breaks every build.** Starting
// the relay is what makes streaming possible, and the guest reads a running
// relay as "this host can fault paths in" - an inference that was sound while
// the relay only ever started *because* a filler existed. Started for the
// progress channel alone, on a local build that has no filler at all, the first
// step asks for a path, is refused, and fails: `could not obtain /bin/cat`.
//
// So the default waits on the guest being told what the relay can do rather
// than inferring it from the relay being there. Until then this stays opt-in,
// and opting in on a fleet build - where a filler does exist - is what it was
// written for (E811).
const EnvStreamToGuest = "EARTH_STREAM_TO_GUEST"

func streamToGuest() bool {
	switch os.Getenv(EnvStreamToGuest) {
	case "", "0", "false", "no":
		return false
	default:
		return true
	}
}
