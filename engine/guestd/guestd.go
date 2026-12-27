// Package guestd is the agent that runs inside a build sandbox.
//
// It is a package rather than a command so that the CLI can be it: `earth
// guestd ...` runs [Main]. A nested build copies one binary into a step and
// has nowhere beside it to put a second, so an agent that is a separate file
// is an agent a nested build cannot reach.
//
// It exists because of experiment E1b: Apple's `container exec` accepts no
// mount options, so a running VM cannot have a filesystem attached from
// outside. Layer assembly - overlay mounts, rootfs construction, per-step
// snapshots - therefore happens inside the guest, and this is what does it.
//
// It speaks the guest protocol over stdin and stdout. Nothing is written to
// stdout except protocol frames; diagnostics go to stderr, because a stray
// print would be read as a frame and desynchronise the connection.
package guestd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/EarthBuild/earthbuild/engine/fdpass"
	"github.com/EarthBuild/earthbuild/engine/guest"
	"github.com/EarthBuild/earthbuild/engine/ir"
	"github.com/EarthBuild/earthbuild/engine/store"
)

// Command is the word that selects the agent when it is a subcommand.
//
// Named here rather than spelled at each call site, because the engine has to
// build the same invocation when it launches one.
const Command = "guestd"

// label is the command as the operator typed it.
//
// The agent is reachable two ways, and a message that always said
// `earth-guestd` sent somebody looking for a file a one-binary installation
// does not have. Read from os.Args rather than passed in, because Main is given
// the agent's own arguments and the invocation is not one of them.
func label() string {
	name := filepath.Base(os.Args[0])

	if len(os.Args) > 1 && os.Args[1] == Command {
		return name + " " + Command
	}

	return name
}

// Main runs the sandbox agent. args is what follows the command that selected
// it, so `earth-guestd --fills` and `earth guestd --fills` reach here alike.
//
// **One binary rather than two.** The agent used to ship as its own executable
// beside the CLI, which meant every place the CLI travels had to carry a second
// file - and the places it travels include the inside of a step, where a nested
// build runs a copy of the CLI that was copied in on its own. Those builds
// reported "cannot find earth-guestd" and there was nowhere sensible to put it.
//
// A subcommand goes wherever the CLI goes, which is the same trick the daemon
// shim and the test prober already use: re-execute this binary and tell it which
// half of itself to be.
func Main(args []string) {
	// The relay: a second process inside the sandbox whose stdio is the
	// fault-in channel. It carries bytes and understands none of them.
	if len(args) > 0 && args[0] == "--fills" {
		at := os.Getenv(guest.EnvFillSocket)
		if at == "" {
			fmt.Fprintf(os.Stderr, "%s --fills: %s is not set\n", label(), guest.EnvFillSocket)
			os.Exit(1)
		}

		err := guest.RelayFills(at, os.Stdin, os.Stdout)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s --fills: %v\n", label(), err)
			os.Exit(1)
		}

		return
	}

	// Packing one layer of the store onto stdout, for a host that cannot open
	// the store itself. One layer per invocation and nothing on stdout but the
	// blob, so the caller is a pipe rather than a protocol (E556).
	if len(args) > 1 && args[0] == "--pack" {
		root := guestRoot()

		id, err := ir.ParseNodeID(args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s --pack: %v\n", label(), err)
			os.Exit(1)
		}

		err = guest.PackLayer(root, id, os.Stdout)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s --pack: %v\n", label(), err)
			os.Exit(1)
		}

		return
	}

	// The same journey in the fleet's pack rather than in an OCI blob. A driver
	// whose store is inside the VM serves the base of its own build from here,
	// and answers for a declaration as readily as for a tree (F4).
	if len(args) > 1 && args[0] == "--pack-fleet" {
		root := guestRoot()

		id, err := ir.ParseNodeID(args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s --pack-fleet: %v\n", label(), err)
			os.Exit(1)
		}

		err = guest.PackFleetLayer(root, id, os.Stdout)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s --pack-fleet: %v\n", label(), err)
			os.Exit(1)
		}

		return
	}

	// And the return journey: an element a worker produced, on stdin, filed
	// into this store. The identity is derived from what arrives and printed,
	// because the caller has to check it is the one it asked for (F4).
	if len(args) > 0 && args[0] == "--unpack-fleet" {
		id, n, err := guest.UnpackFleetLayer(guestRoot(), os.Stdin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s --unpack-fleet: %v\n", label(), err)
			os.Exit(1)
		}

		fmt.Printf("%s %d\n", id, n)

		return
	}

	// What a stack element declares, for the same host that cannot open the
	// store to read a layer. Bytes on stdout and nothing else, exactly as
	// `--pack`; an element that declares nothing writes none and exits clean,
	// because most elements are trees and that is the ordinary answer.
	if len(args) > 1 && args[0] == "--decl" {
		root := guestRoot()

		id, err := ir.ParseNodeID(args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s --decl: %v\n", label(), err)
			os.Exit(1)
		}

		_, _, err = guest.WriteDeclaration(root, id, os.Stdout)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s --decl: %v\n", label(), err)
			os.Exit(1)
		}

		return
	}

	// First of all, and it does not return when it applies: this binary is also
	// the shim that a step's own docker daemon is launched through, because
	// `dockerd` needs a user namespace it is root in and a writable `/run`, and
	// Go cannot run code between clone and exec (E373).
	guest.RunDaemonShimIfAsked()
	guest.RunStepShimIfAsked()
	// And the shim that holds a step's network namespace open while the agent
	// puts an interface in it. A child rather than a thread of this process,
	// because a thread that enters a namespace does not reliably come back -
	// see RunStepNetShimIfAsked.
	guest.RunStepNetShimIfAsked()

	// Before anything else, and it may not return: a guest spawned into an
	// unmapped user namespace waits here for its ids and then re-executes
	// itself, because capabilities are computed at exec and this image has none
	// (E105).
	err := guest.WaitForIDs()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", label(), err)
		os.Exit(1)
	}

	// After the ids are settled, because mounting needs the capabilities that
	// arrive with them, and before anything is served.
	procForTracing()

	err = run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", label(), err)
		os.Exit(1)
	}
}

func run() error {
	root := guestRoot()

	scratch := os.Getenv("EARTH_GUEST_SCRATCH")
	if scratch == "" {
		scratch = "/var/lib/earthbuild/scratch"
	}

	// **Collected beside the server rather than before it.** The host waits
	// thirty seconds for a handshake, and a collection worth doing outlasts
	// that - so collecting first meant the guest was killed mid-tidy and the
	// store never got smaller. The server answers Hello immediately and holds
	// every other request until this closes, which is honest: the store those
	// requests would use is not ready yet.
	fmt.Fprintf(os.Stderr, "%s: starting, collecting the store\n", label())

	ready := make(chan struct{})

	go func() {
		recoverUnsynced(root)
		reclaim(root)
		close(ready)

		// What earlier runs left dirty, flushed now that nothing waits on it,
		// so a crash later in this run drops only this run's layers.
		go syncStore(root)

		// After serving starts: a trim only discards free blocks, so it
		// cannot disturb a build, and nothing should wait on it.
		trimAfterCollecting(root, scratch)

		// And again while serving: one agent serves a whole build, which
		// frees far more than it keeps. Never stopped, as the agent's end
		// ends it.
		trimWhileServing(nil, trimServingEvery, func() {
			trimIfDue(trimServingEvery, root, scratch)
		})
	}()

	// Off Linux newMaterialiser always fails - see mat_other.go, which refuses
	// rather than layering without overlayfs - so on that build this branch is
	// always taken. On Linux, the build that matters, it is a real check.
	mat, releaseScratch, err := newMaterialiser(root, scratch)
	if err != nil {
		return err
	}

	// The scratch may be a tmpfs this process mounted, and a mount outlives the
	// process that made it unless somebody unmounts it.
	defer releaseScratch()

	fmt.Fprintf(os.Stderr, "%s: serving\n", label())

	// One reading a second, which costs 2.2us and is ample resolution for a
	// figure describing minutes. Stopped with the agent.
	stopWatch := make(chan struct{})
	defer close(stopWatch)

	// **Claimed so a second guest on this store holds its collection back.**
	// Each guest knows only its own builds' layers; see guest.Server.makeRoom.
	// Unclaimed, the store is treated as shared rather than collected blind.
	var guests interface{ OthersLive() bool } = sharedStore{}

	if claim, claimErr := store.ClaimGuest(root); claimErr == nil {
		defer claim.Release()

		guests = claim
	} else {
		fmt.Fprintf(os.Stderr, "%s: %v; the store will not be collected while a build runs\n",
			label(), claimErr)
	}

	srv := &guest.Server{
		Ready:    ready,
		Pressure: store.Watch(root, stopWatch),
		Mat:      mat,
		LayerDir: root,
		// The same room the startup collection leaves, kept while builds run.
		StoreFree: storeWant(root),
		Guests:    guests,
		// A sandbox nobody is using stops itself. The host cannot be trusted to
		// do it: the host is what gets killed, and a VM whose reaper died is
		// exactly the VM that leaks (nits, 2026-08-21).
		Idle: guest.NewIdle(envDuration(guest.EnvIdle, guest.DefaultIdle)),
		// Confinement is the guest's job and it is not optional: a step that
		// escapes invalidates every cache claim the engine makes (green paper
		// A3). There is deliberately no flag to turn this off.
		Limits: guest.Limits{
			MemoryMax: envBytes("EARTH_GUEST_MEMORY_MAX"),
			PidsMax:   envBytes("EARTH_GUEST_PIDS_MAX"),
		},
	}

	// **The remote-execution cache, served from here because the store is
	// here.** A client inside a step - buck2 in an `earth` target - asks this
	// machine, not the host: the guest owns the store, is already long-lived
	// across builds, and is what a sandbox can reach. Absent unless asked for.
	if at := os.Getenv(EnvCacheAddr); at != "" {
		stopServing, serveErr := serveCache(root, at, srv.Idle.Hold)
		if serveErr != nil {
			return serveErr
		}

		defer stopServing()
	}

	// The descriptor channel, where the engine gave us one.
	//
	// Named by environment rather than counted: the id gate takes fd 3 only on
	// the ranged path, so a fixed number would move underneath it. Absent means
	// no interactive step can run here, which the server says by name.
	if fd := os.Getenv("EARTH_GUEST_TERMINALS"); fd != "" {
		n, convErr := strconv.Atoi(fd)
		if convErr != nil {
			return fmt.Errorf("EARTH_GUEST_TERMINALS is %q, which is not a descriptor: %w", fd, convErr)
		}

		terms, connErr := fdpass.ConnFromFD(n)
		if connErr != nil {
			return fmt.Errorf("the terminal channel on fd %d: %w", n, connErr)
		}

		defer func() { _ = terms.Close() }()

		srv.Terminals = terms
	}

	// The fault-in channel over a socket, where the engine reaches this guest
	// through a VM and has no descriptor to pass. See guest.EnvFillSocket.
	//
	// And what fills a portable cache mount, because this guest owns the store.
	srv.Caches = sharesCaches(srv.LayerDir)

	// Accepted in the background: a guest must serve steps whether or not
	// anything ever dials, and a host that starts its relay late is ordinary
	// rather than an error.
	if at := os.Getenv(guest.EnvFillSocket); at != "" {
		go func() {
			// Named for what it is rather than `err`, which shadows the outer
			// one this goroutine closes over and makes the two impossible to
			// tell apart in a diff (govet shadow).
			c, listenErr := guest.ListenForFills(at)
			if listenErr != nil {
				fmt.Fprintf(os.Stderr, "%s: no fault-in channel: %v"+
					"\n  steps will take whole layers\n", label(), listenErr)

				return
			}

			srv.SetFills(guest.NewFills(c))
		}()
	}

	// The fault-in channel, where the engine gave us one.
	//
	// Named by environment for the same reason the terminal channel is: a fixed
	// number would move underneath the id gate. Absent means nothing lazily
	// materialises here, which is every build today (E296).
	if fd := os.Getenv("EARTH_GUEST_FILLS"); fd != "" {
		n, convErr := strconv.Atoi(fd)
		if convErr != nil {
			return fmt.Errorf("EARTH_GUEST_FILLS is %q, which is not a descriptor: %w", fd, convErr)
		}

		fills, connErr := fdpass.ConnFromFD(n)
		if connErr != nil {
			return fmt.Errorf("the fault-in channel on fd %d: %w", n, connErr)
		}

		defer func() { _ = fills.Close() }()

		srv.Fills = guest.NewFills(fills)
	}

	// Started before serving and never joined: it outlives every request by
	// design, and the only way it ends is by ending the process.
	go srv.Idle.Watch(func() {
		fmt.Fprintf(os.Stderr, "%s: nothing has used this sandbox for %v, stopping"+
			"\n  set %s to change that, or 0 to keep it up\n",
			label(), envDuration(guest.EnvIdle, guest.DefaultIdle), guest.EnvIdle)

		// **Stopping the agent is not stopping the sandbox.** In a VM the
		// machine is held open by a keep-alive at PID 1, so exiting here left a
		// running VM with a `sleep` in it and its memory reserved until that
		// sleep ended a day later - twenty-six of them on one machine (E555).
		//
		// Reported and not fatal: the exit below is what this function is for,
		// and a machine that will not stop is the state the engine was already
		// in.
		stopErr := guest.StopMachine()
		if stopErr != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", label(), stopErr)
		}

		os.Exit(0)
	})

	// Started here rather than at the top of Main: the modes above are one-shot
	// helpers that exit, and a profile of one of those is a profile of a process
	// that did nothing the ceiling is about.
	writeProfiles := profiling()

	err = srv.Serve(context.Background(), stdio{})

	writeProfiles()

	if err != nil {
		return fmt.Errorf("serve: %w", err)
	}

	if reason := srv.Degraded(); reason != "" {
		fmt.Fprintf(os.Stderr, "%s: resource limits not applied: %s\n", label(), reason)
	}

	return nil
}

// stdio joins stdin and stdout into one duplex stream.
type stdio struct{}

func (stdio) Read(p []byte) (int, error)  { return os.Stdin.Read(p) }   //nolint:wrapcheck // io passthrough
func (stdio) Write(p []byte) (int, error) { return os.Stdout.Write(p) } //nolint:wrapcheck // io passthrough

func envBytes(name string) int64 {
	var n int64

	_, err := fmt.Sscanf(os.Getenv(name), "%d", &n)
	if err != nil {
		return 0
	}

	return n
}

// envDuration reads a duration from the environment, falling back when it is
// unset and **refusing when it will not parse**.
//
// Refused rather than defaulted: `EARTH_GUEST_IDLE=30` looks like thirty
// minutes and is not a duration, and silently using the default would leave an
// operator certain they had configured something. The one value that must not be
// guessed is the one somebody set deliberately.
func envDuration(name string, fallback time.Duration) time.Duration {
	v := os.Getenv(name)
	if v == "" {
		return fallback
	}

	d, err := time.ParseDuration(v)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s is %q, which is not a duration"+
			" (try 30m, 2h, 90s); using %v\n", label(), name, v, fallback)

		return fallback
	}

	return d
}

// EnvStoreFree is how much room the store should have before a build starts.
//
// **Because nothing collected it and a device is a fixed size.** The store grew
// without limit - a cache with a collector nothing called - and on a host
// directory that is untidy while on a guest's own device it stops the build:
// five suite runs in one afternoon ended with `no space left on device` partway
// through a capture, each time after twenty minutes of work.
//
// Accepts the sizes `earth prune` does: `20G`, `500M`. Zero or unset is the
// default below; `0` explicitly is off, for a machine that would rather run out
// than lose a layer.
const EnvStoreFree = "EARTH_STORE_FREE"

// defaultStoreFree is what a build is left before it starts.
//
// Enough to unpack a large image and capture what a step wrote, which is the
// unit of work that fails when it runs out. Smaller would collect more often
// and still stop mid-build; larger throws away layers nobody asked it to.
const defaultStoreFree = 8 << 30

// reclaim makes room in the store, before anything reads it.
//
// **Here because this is the one moment nothing is running.** There is no lock
// on the store, and a build that read a layer this removed would materialise a
// filesystem missing an element - so the collection happens as the agent comes
// up and not while it serves. Both backends pass through here, which is what
// makes this the engine's answer rather than the microVM's.
//
// Best-effort and loud: a store that cannot be measured or collected is a build
// that may run out of room, which is slower and not wrong - so it says so and
// carries on.
// collectBudget is how long the agent may collect before it starts serving.
//
// **The host is waiting on a handshake while this runs.** Collection here is
// housekeeping nobody asked for, and it was unbounded: on a store of 44,015
// layers with 5G free it outlasted the host's thirty-second budget, so every
// sandbox in a build failed with "the guest did not answer the handshake" -
// describing a guest that had booted, accepted the connection, and was busy.
//
// Well under that thirty seconds, because the boot has its own costs and the
// handshake budget covers all of them. A collection that does not finish leaves
// the rest for the next build; the store converges over boots, and a build that
// genuinely runs out of room says so in words that name the problem.
const defaultCollectBudget = 5 * time.Second

// EnvCollectBudget overrides that budget, and zero removes it.
//
// **The only way to collect a device-backed store.** `earth prune` collects the
// host's store directory; a microVM's store is a fixed-size image the host has
// never opened, so the command that would normally do this cannot reach it. The
// agent's own collection is budgeted so housekeeping never blocks a handshake,
// and a busy build writes more than five seconds of collecting frees - one
// session took a store from 21G free to 5G while collecting on every sandbox
// start. Without this the only remedy left is remaking the image, which
// discards every layer in it.
//
// Raising it means a build may wait: a guest that spends ten minutes collecting
// answers nothing for ten minutes, and the host gives up long before that. It
// is for a maintenance run - one build, told to tidy up - and not for a
// setting anybody leaves on.
const EnvCollectBudget = "EARTH_COLLECT_BUDGET"

// budgetFrom reads the budget from a setting's value.
//
// Zero is meaningful and is not "unset": it asks for an unbudgeted collection,
// which is what an operator tidying a store wants and what prune does on a
// store the host can reach. Unset and unparseable both give the default -
// a typo should choose neither "never collect" nor "block forever".
func budgetFrom(v string) time.Duration {
	if v == "" {
		return defaultCollectBudget
	}

	d, err := time.ParseDuration(v)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s is %q, which is not a duration"+
			" (try 30s, 10m); using %v\n", label(), EnvCollectBudget, v, defaultCollectBudget)

		return defaultCollectBudget
	}

	return d
}

// sharedStore is a store this guest could not claim: assumed shared.
type sharedStore struct{}

func (sharedStore) OthersLive() bool { return true }

// storeWant is the room the store keeps free: EARTH_STORE_FREE, raised by the
// host's limits. Zero where the setting cannot be read, which collects nothing.
func storeWant(root string) uint64 {
	want := uint64(defaultStoreFree)

	if v := os.Getenv(EnvStoreFree); v != "" {
		n, err := store.ParseSize(v)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %s is %q, which is not a size: %v\n",
				label(), EnvStoreFree, v, err)

			return 0
		}

		want = n
	}

	// The host's limits on top of what is free here: the guest cannot see the
	// host's disk, and a sparse image grows into it unasked.
	short := hostShortFrom(os.Getenv(EnvHostShort))
	ceil := hostShortFrom(os.Getenv(EnvStoreMax))

	if short > 0 || ceil > 0 {
		size, free, ok := diskOf(root)
		if ok {
			want = targetFree(want, size, free, short, ceil)
		}
	}

	return want
}

// shortMessage is what the agent says when the store gave up every layer and
// still could not make the room it was asked for.
//
// **In the host's numbers when the host is the one short.** The target is then
// the image's own free space plus the host's shortfall - 637G on a Mac 137G
// under its reserve - which names a filesystem that was not full and a figure
// nobody can act on. What the reader can act on is that the host's disk is
// short and that this store, holding 3G, was never going to fix it.
func shortMessage(want, hostShort, freed uint64) string {
	if hostShort > 0 {
		return fmt.Sprintf("%s: the host's disk is %dG under the space it keeps free,"+
			" and this store held %.1fG, so giving up every layer could not make that"+
			" room; this build will rebuild or refetch everything\n"+
			"  something other than this store is using the host's disk: free space"+
			" there and the store will keep its layers again\n",
			label(), hostShort>>30, float64(freed)/(1<<30))
	}

	return fmt.Sprintf("%s: this store gave up every layer it had and the"+
		" filesystem still has less than %dG free, so this build will rebuild"+
		" or refetch everything and may still run out of room\n"+
		"  something other than this store is using the disk, or %s is set"+
		" higher than this filesystem can give\n",
		label(), want>>30, EnvStoreFree)
}

func reclaim(root string) {
	want := storeWant(root)
	if want == 0 {
		return
	}

	budget := budgetFrom(os.Getenv(EnvCollectBudget))

	report, err := store.ReclaimWithin(root, want, nil, budget)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: the store could not be collected, so this build"+
			" may run out of room: %v\n", label(), err)

		return
	}

	if report.Removed > 0 {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label(), report)
	}

	// **Two facts that are one fact.** The store emptying itself and a step
	// failing for a layer it needed are the same event seen twice, and nothing
	// joined them: a worker on a full disk said `0 layers and 0 B left` and
	// then a delegated step said a layer was missing, ten lines apart (E-F1).
	if report.Short {
		fmt.Fprint(os.Stderr, shortMessage(want, hostShortFrom(os.Getenv(EnvHostShort)), report.Freed()))

		return
	}

	if report.Stopped {
		fmt.Fprintf(os.Stderr, "%s: the store still has less than %dG free after %s of"+
			" collecting, and the rest is left for the next build\n"+
			"  a build may yet run out of room\n%s",
			label(), want>>30, budget, adviceFor(root))
	}
}

// recoverUnsynced drops what a machine crash may have torn, before the store
// serves anything. See store.RecoverUnsynced: step uppers are mounted volatile,
// so nothing else makes a freshly placed layer durable.
//
// A failure is said, not fatal: the store still works, it has merely lost the
// protection, and a build stopped over it would be a worse outcome than the
// risk it guards.
func recoverUnsynced(root string) {
	dropped, err := store.RecoverUnsynced(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: could not check the store for what a crash may have"+
			" torn: %v\n  a layer written just before a power cut may be served short\n",
			label(), err)
	}

	if dropped > 0 {
		fmt.Fprintf(os.Stderr, "%s: the machine stopped before %d layers were on disk;"+
			" they were dropped and will be rebuilt\n", label(), dropped)
	}
}

// guestRoot is where this guest's store lives.
//
// **One answer, because four copies of it is four places to be wrong.** The
// modes that read the store without serving the protocol - `--pack`,
// `--pack-fleet`, `--decl` - each resolved it themselves, and each was one
// edit away from disagreeing with the server about which directory the store
// is.
func guestRoot() string {
	if root := os.Getenv(EnvGuestRoot); root != "" {
		return root
	}

	return defaultGuestRoot
}

// EnvGuestRoot names the guest's store directory.
const EnvGuestRoot = "EARTH_GUEST_ROOT"

// defaultGuestRoot is where it lives when nobody says.
const defaultGuestRoot = "/var/lib/earthbuild"
