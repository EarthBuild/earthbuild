// Package core is the engine's pure half: the graph, the scheduler and the
// policies over them.
//
// It touches no file descriptor. Everything outside - execution, storage,
// transport, the clock - arrives through a port, so the whole package runs at
// memory speed against fakes and is exercised long before any of that exists
// (docs-internals/plan-native-engine.md §2.0, stage S0).
//
// The purity is enforced by TestCoreIsPure rather than by convention.
package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/EarthBuild/earthbuild/engine/ir"
	"github.com/EarthBuild/earthbuild/engine/timing"
)

// Worker is a place a step can run. Identity is a stable string so that
// placement can be reproduced across runs.
type Worker struct {
	ID        string
	Platform  ir.Platform
	IsInvoker bool // the machine that started the build; the only place OpHost may run
	// Emulates are platforms this machine can run through emulation - binfmt,
	// with qemu registered for the architecture - rather than natively.
	//
	// **A fallback and never a preference.** A machine of the architecture runs
	// the step; one that can only emulate it runs the step when there is no such
	// machine. Emulated work runs on the order of a hundred times slower - every
	// instruction through an interpreter - so no amount of load on the native
	// machine makes the emulator the better answer. This widens what a build *can* do without
	// changing what it does when it has the choice.
	Emulates []ir.Platform
	// Translates are platforms this machine runs through a *translator* rather
	// than an interpreter - Rosetta, which compiles a binary ahead of time and
	// caches the result.
	//
	// **First-class, because the cost is not the same kind of thing.** The
	// hundred-fold above is an interpreter's cost and the rule that follows from
	// it is right; a translator is within noise of native and the same rule
	// excludes it from every build of the architecture it translates. Measured
	// on 64 amd64 steps: 95.90s on an arm64 Mac through Rosetta against 95.47s
	// native on an x86 box, and a fleet of the two therefore substituted one
	// machine for the other instead of adding them - `64 delegated, 0 local`
	// (E-F1).
	//
	// So a translator is eligible in the first pass, beside the machines of the
	// architecture, and competes on load like any of them.
	Translates []ir.Platform
	// Capacity is how many steps this machine runs at once, and zero means it
	// has not said.
	//
	// **What makes a build as wide as its fleet.** See inFlight: the in-flight
	// limit was the driver's core count whatever machines had joined, so adding
	// one added no concurrency.
	Capacity int
}

// canEmulate reports whether this machine can run that platform under emulation.
//
// **On OS and architecture, because a variant is not an architecture.** The
// kernel registers `qemu-arm` and there is no variant to read from it - one
// interpreter runs v5, v6 and v7 alike - while a step's platform does carry one:
// `tests/platform` builds for `linux/arm/v7`. Compared whole, a machine with
// qemu registered for arm was not eligible to emulate arm, and the refusal was
// word for word the one a machine with no emulation gives (E942).
//
// The same rule `checkRunnableWith` makes, in the other place that makes it.
func (w Worker) canEmulate(p ir.Platform) bool {
	return runsAny(w.Emulates, p)
}

// canTranslate reports whether this machine runs that platform through a
// translator, which is a cost placement may weigh rather than a last resort.
func (w Worker) canTranslate(p ir.Platform) bool {
	return runsAny(w.Translates, p)
}

// runsAny is the OS-and-architecture comparison both of them make.
func runsAny(each []ir.Platform, p ir.Platform) bool {
	for _, e := range each {
		if e.Matches(p) {
			return true
		}
	}

	return false
}

// Executor runs one step against a base stack, reading from zero or more
// sources.
//
// sources are the *result layers* of the step's Sources, in order - not their
// node identities. The two coincide for a staged build context, whose layer is
// named after its node, and diverge for an artifact from another target, whose
// layer is whatever that target produced. Passing node identities worked until
// the first artifact copy and then looked for a layer that had never existed.
//
// **Run is called concurrently.** Independent steps are evaluated at the same
// time, so an implementation with any shared state needs its own lock. This is
// a real obligation rather than a note: the simulator had an unguarded slice
// append and the race detector found it the moment the scheduler stopped being
// serial.
//
// The base is passed rather than a materialised handle, because on a real
// backend the executor is inside a VM and the scheduler cannot see its
// filesystem at all (experiment E1b). Naming the layers lets whichever side
// owns the filesystem assemble them; handing over a handle would assume the two
// share one.
type Executor interface {
	// sources are the *stacks* of the step's Sources, in order. Stacks rather
	// than single layers, because an artifact need not be produced by its
	// target's last step: a build that makes a jar, reads a version out of it,
	// and then saves the jar has that jar two layers down.
	Run(ctx context.Context, n *ir.Node, w Worker, base []ir.NodeID, sources [][]ir.NodeID) (Result, error)
}

// Result is what running a step yields. Green paper (3.3), reduced to what the
// scheduler reads: the observation set belongs to S5.
type Result struct {
	// Layer identifies the produced filesystem delta.
	Layer ir.NodeID

	// Layers is the stack this step produced, when it produced more than one.
	//
	// **An image is many layers.** A registry hands over one directory per
	// layer, and the puller merged them into one because a result could name
	// only one - which is why unpacking has to be serial (E641) and why nothing
	// can be assembled at once. A step that has several says so here, oldest
	// first, and every one of them joins the stack.
	//
	// Empty for almost every step: a RUN produces one delta, and Layer above
	// carries it.
	Layers []ir.NodeID
	// Declares is what this step says about how the steps after it should run -
	// an image's environment, working directory, user, entrypoint and command.
	// Zero when it says nothing, which is most steps.
	//
	// A stack element rather than a file beside the layer (green paper §3.2a).
	// That is what makes it travel, since a worker fetches every id in the stack,
	// and what puts it in ids(𝑏) so it reaches every key derived from the base
	// without an exception being made for it. A worker that received the
	// filesystem and not the declaration ran steps without the PATH their image
	// sets.
	Declares ir.NodeID
	// Exit is the step's exit code.
	Exit int
	// CPU and MaxRSS are what the step's process spent, zero where the platform
	// or the backend cannot say (E467).
	CPU    time.Duration
	MaxRSS uint64
	// Duration is how long the step itself took - not how long the build waited
	// for it.
	//
	// **Queueing and transfer are deliberately outside it.** A delegated step
	// may wait for a slot and for its base to arrive, and neither says anything
	// about what the step costs to run: a placement that priced them in would
	// learn that a step is expensive because the fleet was busy the day it last
	// ran. The fleet reports the three apart already (`Reply.DurationMillis`,
	// `QueueMillis`, `FetchMillis`) and this is the first of them.
	//
	// Zero where nothing measured it, which is "could not say" and never
	// "instant" - the same reading CPU and MaxRSS get.
	Duration time.Duration
	// OutOfMemory says the kernel killed this step for memory rather than the
	// step deciding anything.
	//
	// **The one non-zero exit that is not a result.** §C.3 draws the line: an
	// exit code is a *result* - the step ran and said no - and the build fails
	// with its output rather than trying elsewhere. That is right for a compiler
	// that found an error and wrong for a step the OOM killer took, where
	// nothing about the step said no and the machine simply ran out of room.
	//
	// Read from cgroup v2's `memory.events`, which the kernel writes at the
	// moment of the kill. Nothing else records it: the process is gone, its
	// output is whatever it had flushed, and its exit status is
	// indistinguishable from an ordinary one - which is why this is a field and
	// not something a reader can infer from Exit.
	OutOfMemory bool
	// Bytes is the output layer's size, which the cost model needs and which a
	// scheduler that estimates only time will get wrong on a fleet.
	Bytes int64
	// Streamed says the executor already showed this output to whoever is
	// watching, so an error about it should point rather than repeat (E73).
	Streamed bool
	// Output is what the step printed, truncated by the guest. Carried because a
	// step that failed and whose message was discarded is a step nobody can
	// diagnose - the engine would report an exit code and nothing else.
	Output string
	// Stdout is what the step printed on standard output, and StdoutWhole says
	// whether all of it is here.
	//
	// **A cache hit reproduces a step's effects; without this it does not
	// reproduce its observations.** `LET v=$(cmd)` is the command's output, so
	// a result that does not carry it is one a hit cannot answer with - which
	// is why every command substitution was marked uncacheable and re-runs
	// forever (see cli.probe).
	//
	// Whole matters more than the bytes do. A caller reading a *truncated*
	// substitution reads a wrong value rather than a partial one, and has to
	// know to run the command again instead.
	Stdout      string
	StdoutWhole bool
	// Content is the layer digest with timestamps excluded. Determinism
	// screening (green paper §6) compares this rather than Layer: creating a
	// directory stamps it with the wall clock, so two runs of an identical step
	// differ in Layer while agreeing on Content.
	Content ir.NodeID
	// Captured says the Layer is a real digest of what the step produced,
	// rather than an absent one. Mirrors Observed, and for the same reason: a
	// zero value that means "nothing" is indistinguishable from one that means
	// "not measured", and the two must never be conflated in a cache.
	Captured bool
	// Observation is what the step looked at, and Observed says whether anyone
	// was watching. An unobserved step must not publish a Κ₂ entry: an empty
	// observation would claim the step read nothing, and every later step over
	// any base would falsely hit it.
	Observation Observation
	Observed    bool
	// Placements is where the copies in this step put what they copied.
	//
	// Provenance rather than input: nothing here is hashed into a key, and it
	// exists so a reader can rewrite a path inside the step's filesystem into
	// the checkout path it came from. See Placement.
	Placements []Placement
}

// Assignment is one scheduling decision: a step, a worker and a position.
// Green paper (4.9) - 𝑔 : 𝕊 ⇀ (worker, ℕ).
type Assignment struct {
	Node   *ir.Node
	Worker string
	Seq    int
}

// Schedule is the ordered set of assignments a build produced.
type Schedule []Assignment

// ErrNoEligibleWorker reports that a step's hard constraints exclude every
// worker. It is a scheduling failure, never a silent placement elsewhere.
var ErrNoEligibleWorker = errors.New("no eligible worker")

// noWorkerFor explains which constraint excluded everything.
//
// "no eligible worker" is true and unusable: it names neither what the step
// asked for nor what this machine has, so the reader goes looking for a broken
// worker when what they have is a cross-platform build (I10 requires a refusal
// to say where and what to do). Two of this repository's own targets end here -
// `BUILD --platform=linux/amd64` on an arm64 machine - and the message sent
// them nowhere (E68).
func noWorkerFor(n *ir.Node, workers []Worker) error {
	if len(workers) == 0 {
		return fmt.Errorf("%w: this build has no workers at all", ErrNoEligibleWorker)
	}

	have := make([]string, 0, len(workers))
	for _, w := range workers {
		have = append(have, w.Platform.String())
	}

	// Sorted and deduplicated, because it is a message and a message is part of
	// what a build produces (I12, E66).
	sort.Strings(have)
	have = slices.Compact(have)

	want := n.Platform.String()

	// The platform matches and something else excluded them, so saying "the
	// platform is wrong" would send the reader somewhere there is nothing to
	// find.
	if slices.Contains(have, want) {
		return fmt.Errorf("%w: %d worker(s) run %s and none of them accepted this step",
			ErrNoEligibleWorker, len(workers), strings.Join(have, ", "))
	}

	// **Both ways of registering, because neither is universal.** The engine
	// reads /proc/sys/fs/binfmt_misc, which every distribution fills the same
	// way and each provides differently: an apt package on Debian and Ubuntu, a
	// declaration on NixOS, a privileged container anywhere with docker. Naming
	// only one of them sends everybody else looking for a package they do not
	// have.
	return fmt.Errorf(
		"%w: this step is for %s and this build has %s"+
			"\n  building one architecture on another needs emulation, and no machine"+
			"\n  in this build offers it"+
			"\n  register an interpreter for %s - `docker run --privileged --rm"+
			" tonistiigi/binfmt --install %s` anywhere with docker,"+
			" `boot.binfmt.emulatedSystems` on NixOS, `qemu-user-binfmt` on Debian"+
			"\n  or build the target for %s, or use --engine=buildkit",
		ErrNoEligibleWorker, want, strings.Join(have, ", "), want, archOf(want), have[0])
}

// Scheduler is Sched-1 from docs-internals/scheduling.md: correct,
// deterministic, and requiring no cost estimates.
//
// It respects every hard constraint in green paper §4.7.1 and makes no attempt
// at optimality. HEFT and locality scoring are Sched-2, which needs recorded
// durations and more than one worker to place work on.
type Scheduler struct {
	// Echo replays what a step printed when its result came from the cache.
	//
	// **A hit reproduces a step's effects; this is how it reproduces what the
	// step said.** Fed through the same sink a running step's lines go to, so
	// every reader of them - a progress display, a `$( )` substitution -
	// behaves the same whether the step ran or was found.
	//
	// Nil is the behaviour before this existed: a hit is silent.
	Echo func(n *ir.Node, out string)

	Workers  []Worker
	Executor Executor

	// Cache, Blobs and Trusted are the L1 lookup path. All are optional: with
	// no cache every step executes, which is slower and never wrong.
	Cache   ActionCache
	Blobs   BlobStore
	Trusted map[string]bool
	// Materialiser prepares a step's base before it runs. Optional: with none,
	// steps run against nothing, which is what stages before S3 do.
	Materialiser Materialiser
	// Profiles and Views are the L2 path. Both optional, and both required for
	// L2 to run at all: without a prediction there is nothing to check, and
	// without a view there is no way to check it.
	Profiles Profiles
	// Costs is where how long each class of step took is remembered, so a later
	// build can price one before running it. Nil where nothing is recording.
	Costs Costs
	Views ViewSource
	// AskStale asks a store that holds itself elsewhere whether an observation
	// is still true, rather than fetching the digests and comparing here. Off,
	// because the answers disagree - see whyStaleVia. A field rather than a
	// setting read here, because this package reaches the outside through its
	// ports and nowhere else.
	AskStale bool

	// MaxStack is the deepest stack a step may be given before Φ collapses its
	// oldest layers. Zero means MaxStackDepth.
	//
	// A field rather than the constant alone because the binding limit belongs
	// to whatever does the mounting, and it is not the one this constant
	// describes: overlayfs stops at 500 layers, and the mount option page stops
	// this engine's guest at about 90 (E49). The scheduler cannot know which
	// applies, so it is told.
	MaxStack int

	// Capabilities is what this engine can evaluate. Nil means no restriction.
	// A graph containing anything outside it is refused before any step runs
	// (green paper I10).
	Capabilities *Capabilities

	// Record is the build record this run produced, available after Run.
	Record *Record

	// NoCache builds everything, reading no entry that is already there.
	//
	// **Reads nothing, writes everything.** A build that ignored the cache in
	// both directions would leave the store as it found it, so the next build
	// would miss too - turning one instruction to redo the work into a project
	// whose cache never warms again. The instruction is about this build (E462).
	//
	// Distinct from `Op.NoCache`, which is a *step* the author marked: this is
	// the invocation saying so about all of them.
	NoCache bool
	// Parallelism bounds how many steps run at once. NumCPU when zero.
	Parallelism int
	// claims serialise steps sharing a `--sharing=locked` cache, before they
	// take a slot rather than after (E434).
	claims claims

	// mu guards everything below it: these are written by every step and read
	// by every other one.
	mu     sync.Mutex
	done   map[ir.NodeID]Result
	placed map[ir.NodeID]Worker
	load   map[string]int
	sched  Schedule
	stacks map[ir.NodeID][]ir.NodeID
	// declared marks the stack elements that are declarations. See Declared.
	declared map[ir.NodeID]bool
	// nodes remembers which step produced which result, so an input that cannot
	// be obtained can be rebuilt rather than failing the build (E278). The
	// scheduler is the only party that knows: an executor holds a digest it
	// cannot fetch and nothing about how it was made.
	nodes map[ir.NodeID]*ir.Node
	// inputs is what each step was run with, so a step can be run again to
	// replace a layer that went out of reach.
	inputs map[ir.NodeID]ranWith
	// Writer identifies this engine when publishing entries.
	Writer string

	// tolerated collects failures that did not stop the build where they
	// happened, so it can fail once everything that had to run has run.
	tolerated []*StepError

	// failed and skipped are what a CATCH handler needs to know: whether the
	// step it guards went wrong, and whether anything it stands on was itself
	// skipped. Kept as sets rather than read back off the records, because a
	// record carries a step's outcome and these are questions about the build's
	// control flow.
	failed  map[ir.NodeID]bool
	skipped map[ir.NodeID]bool

	// Stats records what the lookup path decided, which is the cheapest
	// version of the cache-outcome telemetry Dagger's dagql emits.
	Stats Stats

	// Stall is how long the build may make no progress before OnStall is told.
	// Zero means DefaultStall; negative disables the watch entirely.
	Stall time.Duration
	// OnStall is called with a note naming the steps a stalled build is waiting
	// on. Nil means nothing is said - this package writes nowhere itself, and
	// which stream a warning belongs on is the caller's to decide.
	//
	// Called from a ticker goroutine, and repeatedly while the stall lasts: a
	// build that hangs for an hour should say so more than once, because the
	// reader may have looked away for the first.
	OnStall func(note string)

	// stall tracks steps in flight for OnStall. Nil until Run.
	stall *stalled
}

// Stats counts lookup outcomes. Not a result, so it never affects one.
type Stats struct {
	Hits   int
	Misses int
	// CPU and MaxRSS are what this build's steps spent: the sum of their CPU
	// time, and the largest peak any single step reached.
	//
	// **Summed and maxed, because they are different quantities.** CPU adds up -
	// two steps each spending a second cost the machine two - and peak memory
	// does not: two steps each peaking at a gigabyte, run one after the other,
	// never needed two (E467).
	CPU    time.Duration
	MaxRSS uint64
	// L2Hits counts steps that missed on the chain key and hit on what they
	// actually read. This is the number that says what observed-input caching
	// is worth: every one is a rebuild avoided that L1 could not avoid.
	L2Hits int
	// L2Stale counts predictions that no longer described the base. High and
	// rising means the profiles are being invalidated faster than they are
	// useful.
	L2Stale int
	// StaleWhy is the first way a prediction stopped describing its base:
	// which path, and how it differed.
	//
	// The count says the tier is being invalidated and not by what, which is a
	// number that can be quoted and not acted on. The engine knows the path at
	// the moment it refuses (E127).
	StaleWhy string
	// L2Unpredicted, L2Empty and L2Unstored are the three ways the observed
	// tier declines *before* it decides a prediction is stale, and they were
	// each silent: a step that missed said nothing about which of them happened.
	//
	// Separated because the answers differ. Unpredicted is ordinary on a first
	// build; empty means the step will never be reusable; unstored means
	// everything the tier needed was true and there was nothing to serve, which
	// is a publish-side problem rather than a lookup-side one (E223).
	L2Unpredicted int
	L2Empty       int
	L2Unstored    int
	// L2UnpredictedAt is where such steps are written, distinct and sorted.
	//
	// A few rather than the first, because the first is often uninteresting -
	// on a corpus sweep it was reliably the perturbation the measurement had
	// just inserted, and the step actually worth looking at was the one behind
	// it (E224). Sorted so two runs of the same build report the same thing
	// (I12).
	L2UnpredictedAt []string
	// Uncacheable counts steps this engine refused to cache, and UncacheableAt
	// says which and why.
	//
	// The refusal is deliberate - a cache mount is shared mutable state that no
	// key bounds (I3), and this engine is stricter about it than BuildKit or
	// Earthly, both of which cache such a step with the mount left out of the
	// key. What was wrong was that it happened in silence: the step rebuilt
	// every build and nothing said so, and it took three experiments with an
	// instrumented scheduler to find out (E224-E226).
	//
	// A refusal that costs a minute a build belongs in the build that pays for
	// it (E228).
	Uncacheable   int
	UncacheableAt []string
	// ContentHits counts steps served by Κₜ: the chain key with the clock
	// taken out of the base. A build where this is non-zero is one that met a
	// rebuilt-but-identical layer and did not rebuild above it.
	ContentHits int
	// Unobserved counts steps whose observation could not be used, so nothing
	// was stored for Κ₂ to find later. Distinct from a miss: a miss is a step
	// that could not be reused *this* time, while this is one that will not be
	// reusable next time either.
	Unobserved int
	// UnobservedWhy is the most specific reason one was unusable. A count on
	// its own says the tier is not working and not what to do about it - which
	// is the state this whole line of work kept rediscovering (E209, E215,
	// E217).
	UnobservedWhy string
	// unobservedStated says the reason above came from the observation source
	// rather than being derived from an empty one, which is what lets a later
	// stated reason displace an earlier derived one. Unexported because it is
	// about the field beside it and not about the build.
	unobservedStated bool
	// UnobservedWhere is where that step is written. The reason says what went
	// wrong and this says which line to look at, which is the difference
	// between a fact and a thing somebody can act on - and it cost a corpus run
	// and a guess to find out that the answer was WORKDIR (E219).
	UnobservedWhere string
	// Flattened counts steps whose base needed Φ. A build where this is
	// non-zero is one that would have failed outright on today's engine.
	Flattened int
}

// Run schedules and executes the graph, returning the schedule it chose.
//
// Determinism is the property under test at S0: the same graph and the same
// worker inventory must produce a byte-identical schedule, every run, on every
// machine (green paper §4.7.3). The two places that could leak nondeterminism -
// ready-set ordering and placement ties - are both broken by node identity.
func (s *Scheduler) Run(ctx context.Context, g *ir.Graph) (Schedule, error) {
	// Refuse first, so a partial engine never half-builds. A refusal after
	// three steps have run leaves a tree that is neither the old result nor the
	// new one, and a user with no way to tell which parts are real.
	err := s.Capabilities.Check(g)
	if err != nil {
		return nil, err
	}

	nodes := g.Nodes() // already deterministic: post-order, ties by identity

	// inflight tracks steps already run, so a node reached by two paths is
	// executed once. The ticktock prototype used a bounded LRU here and could
	// silently re-run a source operation on overflow; this is per-build state
	// with a natural lifetime, so it is a plain map.
	s.done = make(map[ir.NodeID]Result, len(nodes))
	s.failed = map[ir.NodeID]bool{}
	s.skipped = map[ir.NodeID]bool{}
	s.load = make(map[string]int, len(s.Workers))
	s.sched = nil
	// stacks[n] is the layer stack n's inputs sit on, before n's own result is
	// added. Depth accumulates along a chain, which is what reaches the limit.
	s.stacks = make(map[ir.NodeID][]ir.NodeID, len(nodes))
	// declared[id] marks a stack element that is a declaration rather than a
	// tree. Only this side ever knows: it is told by every result it finishes,
	// run or cached, and no store has to be asked - see Declared.
	s.declared = map[ir.NodeID]bool{}

	// The build record is emitted by default from the first milestone with a
	// cache to explain: every mechanism that diffs, bisects or attributes
	// assumes it exists, and retrofitting a record format after four consumers
	// have grown their own is the expensive path.
	//
	// Allocated only when absent. Replacing a caller's record would leave it
	// holding a pointer to an empty one, which is indistinguishable from a build
	// that did nothing.
	if s.Record == nil {
		s.Record = &Record{}
	}

	// The stall watch, which outlives no build: it is started here and stopped
	// on the way out, so a scheduler reused for a second build gets a fresh one
	// rather than a clock still running from the first.
	stopStall := s.watchForStall()
	defer stopStall()

	// Evaluate concurrently, respecting dependencies.
	//
	// The prototype this replaces had a correct scheduler and a serial build
	// loop, which produced the right answer at the speed of one core. Wall-clock
	// is the whole point of a build tool, so this is not an optimisation.
	//
	// Determinism is preserved by construction, not by luck: the *order* steps
	// complete in reaches nothing. Results are keyed by node identity, the
	// record is sorted by graph position afterwards, and a failure is chosen by
	// graph position rather than by which goroutine lost the race. Green paper
	// (4.10) requires exactly this - any legal schedule yields the same
	// artefacts, and concurrency is a legal schedule.
	limit := inFlight(s.Workers, s.Parallelism)

	indexOf := make(map[ir.NodeID]int, len(nodes))
	for i, n := range nodes {
		indexOf[n.ID()] = i
	}

	// remaining counts each node's unfinished inputs; dependents is the reverse
	// edge, so finishing a step can release exactly what it unblocked.
	remaining := make(map[ir.NodeID]int, len(nodes))
	dependents := make(map[ir.NodeID][]*ir.Node, len(nodes))

	for _, n := range nodes {
		seen := map[ir.NodeID]bool{}

		// Sources must finish too: a step cannot copy from a target that has not
		// been built. So must After, which is ordering alone - waited for, never
		// stacked and never keyed.
		deps := append([]*ir.Node{}, n.Inputs...)
		deps = append(deps, n.Sources...)
		deps = append(deps, n.After...)

		for _, in := range deps {
			if seen[in.ID()] {
				continue // a node reached twice is one dependency, not two
			}

			seen[in.ID()] = true
			remaining[n.ID()]++
			dependents[in.ID()] = append(dependents[in.ID()], n)
		}
	}

	// Placement happens *before* anything runs, in the graph's deterministic
	// order.
	//
	// It used to pick the least-loaded worker at the moment a step was reached,
	// which was deterministic only while the build was serial: with steps
	// finishing in whatever order they finish, observed load - and therefore the
	// schedule - varied run to run. Green paper §4.7.3 requires a byte-identical
	// schedule from the same inputs and worker inventory.
	//
	// Simulating the load in topological order keeps both properties: placement
	// is still load-aware, and it is a pure function of the graph.
	placed := make(map[ir.NodeID]Worker, len(nodes))

	for i, n := range nodes {
		w, err := s.place(n, s.load, placed)
		if err != nil {
			// The source location as well as the description: `schedule  (image)`
			// is what this printed for a node whose description was empty, which
			// is every image node.
			return nil, fmt.Errorf("schedule %s (%s): %w", stepIdent(n), n.Op.Kind, err)
		}

		placed[n.ID()] = w
		s.load[w.ID]++
		s.sched = append(s.sched, Assignment{Node: n, Worker: w.ID, Seq: i})
	}

	s.placed = placed

	ready := make([]*ir.Node, 0, len(nodes))

	for _, n := range nodes {
		if remaining[n.ID()] == 0 {
			ready = append(ready, n)
		}
	}

	var (
		wg  sync.WaitGroup
		sem = make(chan struct{}, limit)
		mu  sync.Mutex
		// Every failure seen, not the worst one folded in as it arrives.
		// Independent failures are separate things to fix and the build already
		// ran them; which of these survive to be reported is
		// independentFailures' decision, taken once at the end (E968).
		failures []failed
		queue    = ready
	)

	// Cancelled on the first failure, so work already started can stop rather
	// than finishing a build that has already lost.
	//
	// **WithCancelCause, so a stopped step can say what stopped it.** A step
	// that reports `context canceled` has told the author the one thing they
	// already know, and withheld the only thing they can act on: what went wrong
	// somewhere else. The cause travels with the cancellation and every stopped
	// step names the root failure rather than its own symptom (E969).
	parent := ctx
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	var run func(n *ir.Node)

	run = func(n *ir.Node) {
		defer wg.Done()

		// The cache claims first, then the slot. A step queueing for a cache
		// must not be holding a slot while it does so, and the order is what
		// makes that safe: a slot is only ever held by a step that already has
		// its claims, so no slot is ever waiting for one (E434).
		defer s.claims.take(n.Op.Mounts)()

		sem <- struct{}{}
		defer func() { <-sem }()

		mu.Lock()
		stop := len(failures) > 0
		mu.Unlock()

		if stop {
			return
		}

		err := s.evalNode(ctx, n, indexOf[n.ID()])

		mu.Lock()

		if err != nil {
			// A stopped step is re-described in terms of what stopped it. Its
			// own `context canceled` is the symptom; the cause is the root
			// failure, which is what an author can act on (E969).
			if isCancellation(err) {
				err = cancelled(n.Meta.Source, rootCause(ctx, parent))
			}

			// Collected, not folded. Ordering and pruning happen once, over the
			// whole set, where they can be a total order rather than a pairwise
			// comparison applied in whatever order the goroutines finished
			// (E968).
			failures = append(failures, failed{
				err: err, at: indexOf[n.ID()], key: n.ID().String(),
			})

			mu.Unlock()

			// Recorded here rather than only where a *tolerated* failure is,
			// because unwinding asks which steps failed and a hard failure is
			// still a failure. Without this the handlers guarding it were
			// skipped for having nothing to guard.
			s.mu.Lock()
			s.failed[n.ID()] = true
			s.mu.Unlock()

			// The cause, so every step stopped by this one can name it.
			cancel(err)

			return
		}

		var next []*ir.Node

		for _, d := range dependents[n.ID()] {
			remaining[d.ID()]--
			if remaining[d.ID()] == 0 {
				next = append(next, d)
			}
		}

		mu.Unlock()

		for _, d := range next {
			wg.Add(1)

			go run(d)
		}
	}

	for _, n := range queue {
		wg.Add(1)

		go run(n)
	}

	wg.Wait()

	if len(failures) > 0 {
		// Handlers before giving up. A step guarded by OnFailure exists to run
		// when the step it names fails - a CATCH that reports, a teardown that
		// takes away what the block started - and the build abandoning itself
		// at the failure meant none of them was ever reached. The only way to
		// get one to run was TRY's tolerance, which has no end: everything
		// downstream runs, including whatever follows the block.
		//
		// So a WITH DOCKER block whose body failed left its containers holding
		// their ports for every later build on the machine (E33). This is the
		// narrow version of tolerance: exactly the guarded steps, exactly once,
		// and the build still fails with the error it already had.
		s.unwind(ctx, nodes)

		return nil, reportFailures(failures, nodes)
	}

	// Sorted by graph position, so two runs of one build produce identical
	// records however the goroutines interleaved. Every tool that diffs builds
	// depends on this.
	sort.Slice(s.Record.Steps, func(i, j int) bool {
		return s.Record.Steps[i].Seq < s.Record.Steps[j].Seq
	})

	// A tolerated failure is still a failure. Reported now that everything which
	// had to run has run - the first one, because it is the one that happened
	// and the others may only be its consequences.
	if len(s.tolerated) > 0 {
		return s.sched, &ToleratedFailureError{StepError: s.tolerated[0]}
	}

	return s.sched, nil
}

// unwind runs the handlers guarding steps that failed.
//
// Sequential, and on a context detached from the build's: the build's was
// cancelled the moment it failed, so anything run on it would fail instantly
// and the teardown would be a no-op that looked like one that ran.
//
// Errors are dropped. A teardown that fails has not made the build worse, and
// reporting it in place of the failure that caused it would replace the
// diagnosis with a footnote.
func (s *Scheduler) unwind(ctx context.Context, nodes []*ir.Node) {
	// Detached rather than fresh, so a caller's values still reach the
	// executor - a sandbox connection is looked up through them.
	ctx = context.WithoutCancel(ctx)

	for _, n := range nodes {
		if n.OnFailure == nil {
			continue
		}

		s.mu.Lock()
		guardFailed := s.failed[n.OnFailure.ID()]
		alreadyRun := false

		if _, done := s.done[n.ID()]; done {
			alreadyRun = true
		}

		s.mu.Unlock()

		if !guardFailed || alreadyRun {
			continue
		}

		_ = s.evalNode(ctx, n, 0)
	}
}

// pushLayer adds a layer to a stack, collapsing a repeat.
//
// Two steps producing identical output produce the same layer - the
// deduplication property working as intended - and the common case is two steps
// that write nothing, which both yield the empty layer. overlayfs refuses a
// repeated lowerdir with ELOOP, so a stack naming one twice cannot be mounted.
//
// Dropping the earlier occurrence is safe precisely because the layers are
// identical: same content, so which copy survives cannot matter. It also keeps
// stacks shorter, which is depth Φ does not have to flatten later.
func pushLayer(stack []ir.NodeID, id ir.NodeID) []ir.NodeID {
	out := make([]ir.NodeID, 0, len(stack)+1)

	for _, s := range stack {
		if s != id {
			out = append(out, s)
		}
	}

	return append(out, id)
}

// StackFor is the layer stack a step's filesystem consists of, after it ran.
//
// Needed because an artifact is selected *after* the build: SAVE ARTIFACT names
// a path in some step's filesystem, and reconstructing that filesystem means
// knowing its stack. Empty for a node that did not run.
func (s *Scheduler) StackFor(n *ir.Node) []ir.NodeID {
	if n == nil {
		return nil
	}

	return s.stacks[n.ID()]
}

// Declared reports that a stack element is a declaration rather than a tree.
//
// **The only answer that does not require opening the store.** A stack holds
// both (green paper §3.2a) and a caller writing an image needs the trees alone;
// asking a store which elements it holds answers correctly only while that store
// is a directory the asker shares, which a microVM's is not. This side is told
// by every result, so it knows wherever the bytes went.
//
// Read after the run, like StackFor, and unlocked for the same reason.
func (s *Scheduler) Declared(id ir.NodeID) bool { return s.declared[id] }

// runStep materialises the base, executes, and releases the handle whatever
// happens. Separated from Run so that the release cannot be skipped by an early
// return added later.
// maxStack is the depth Φ collapses at.
func (s *Scheduler) maxStack() int {
	if s.MaxStack > 0 {
		return s.MaxStack
	}

	return MaxStackDepth
}

// usableObservation decides whether a result's observation may become a Κ₂ key.
//
// Three conditions, and the third is not the source's to assert:
//
//	Observed             the source says it watched at all
//	!Incomplete          the source says it did not lose anything
//	not empty for OpExec the scheduler's own check
//
// `Consistent` iterates the reads, the negatives and the listings, so on an
// empty observation all three loops are empty and it returns **true for every
// base in existence**. Κ₂ then claims the result is valid wherever the step
// runs, and `RUN gcc -c main.c` hits against a base with a different compiler -
// I3 violated, the one failure this design exists to prevent.
//
// A step that ran a program read its own executable before it could read
// anything else, so a complete observation of an exec step is never empty. One
// that is empty is a source reporting silence as fact: a tracer attached after
// the exec, or - much more likely - a source wired up before it works, since
// every `Observations()` in this engine returns an empty observation today and
// the way one is switched on is by setting `Observed`.
//
// Stated for OpExec rather than for everything, because a step with no base
// reads nothing from one and refusing it would be the mirror mistake.
func usableObservation(n *ir.Node, base []ir.NodeID, res Result) bool {
	if !res.Observed || res.Observation.Incomplete {
		return false
	}

	if n.Op.Kind != ir.OpExec {
		return true
	}

	return ObservesSomething(n, base, res.Observation)
}

// ObservesSomething reports whether an observation says anything at all about
// the base a step ran over.
//
// **The question is the base, not the opcode.** `Consistent` iterates the
// reads, the negatives and the listings, so on an empty observation all three
// loops are empty and it returns true for every base in existence - and Κ₂ then
// claims the result is valid wherever the step runs (E112, I3).
//
// This was first stated as "an exec step must have seen something", which was
// right about the case in front of it and wrong as a rule: a COPY has a base
// and reads its destination in it (E119), and the next opcode with a base would
// have needed somebody to remember to come back here.
//
// A step with no base genuinely reads nothing from one, and refusing its
// observation would be the mirror mistake - a rule with fewer cases than the
// world (E97).
//
// Exported because the same question is asked on the publish side and the
// lookup side, and a rule implemented twice drifts.
func ObservesSomething(n *ir.Node, base []ir.NodeID, obs Observation) bool {
	_ = n

	if len(base) == 0 {
		return true
	}

	return len(obs.Reads) > 0 || len(obs.Listings) > 0 || len(obs.Negative) > 0
}

// noteStale records the first reason a prediction stopped describing its base.
func (s *Scheduler) noteStale(why string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.Stats.StaleWhy == "" {
		s.Stats.StaleWhy = why
	}
}

// noteUnobserved records that a step produced nothing Κ₂ can use, and why.
// noteUncacheable records a step this engine will not cache, and why.
//
// The reason is derived from the operation rather than passed down with it, so a
// new way of becoming uncacheable is named the first time it happens instead of
// being reported as a bare "no cache".
func (s *Scheduler) noteUncacheable(n *ir.Node) {
	const most = 4

	s.mu.Lock()
	defer s.mu.Unlock()

	s.Stats.Uncacheable++

	if len(s.Stats.UncacheableAt) >= most || n.Meta.Source == "" {
		return
	}

	line := n.Meta.Source + ": " + whyUncacheable(n)
	if slices.Contains(s.Stats.UncacheableAt, line) {
		return
	}

	s.Stats.UncacheableAt = append(s.Stats.UncacheableAt, line)
	slices.Sort(s.Stats.UncacheableAt)
}

// whyUncacheable names what makes a step unkeyable, most specific first.
func whyUncacheable(n *ir.Node) string {
	switch {
	case n.Op.Kind == ir.OpHost:
		return "it runs on the host"

	case n.Op.Docker && !n.Op.IsolateDocker && n.Op.DockerCache != "":
		// What the author asked for, so there is nothing to suggest: the cache
		// is storage that outlives the step by definition.
		return "a docker daemon sharing the cache " + n.Op.DockerCache +
			", whose contents no key describes"

	case n.Op.Docker && !n.Op.IsolateDocker:
		// Not isolated, so it may have been handed the daemon of a step this
		// build is running inside, and what that daemon already held is not a
		// function of this step's inputs (I14).
		//
		// The remedy is named because it exists and is one word. The old message
		// was true of every WITH DOCKER block when none could be cached, and
		// became a category the author cannot act on the moment one could
		// (E393).
		return "a docker daemon it may share, whose contents no key describes" +
			" - `WITH DOCKER --isolate` gets one of its own, and is cacheable"

	// An *isolated* block falls through deliberately. It is cacheable as far as
	// the daemon goes, so if it has reached this function the reason is one of
	// the others below - a cache mount, a secret, or the author's own
	// `--no-cache` - and naming the daemon would send them to change a flag that
	// is already right.

	case len(n.Op.Mounts) > 0:
		return "a cache mount, whose contents no key describes"

	// A digest, where the fleet has a key, is exactly a key describing it - so
	// the step reaching here has some other reason and naming the secret would
	// send the author to fix what is already right (E393, as for WITH DOCKER).
	case len(n.Op.SecretEnv) > 0 && len(n.Op.SecretDigest) == 0:
		return "a secret, which no key may describe" +
			" - set `EARTH_HMAC` for the fleet to key it by a digest of its value"

	// A LOCALLY capture: the interpreter marks it, nobody wrote the flag.
	case n.Op.Kind == ir.OpLocal:
		return "it reads what a host step wrote, which no key describes"

	default:
		return "--no-cache"
	}
}

// noteUnpredicted records where an unpredicted step is written.
//
// Distinct, and bounded: a build with a thousand unpredicted steps has a
// systemic problem, and a thousand locations in a summary line is not how
// anybody would find out what it is.
func (s *Scheduler) noteUnpredicted(n *ir.Node) {
	const most = 4

	s.mu.Lock()
	defer s.mu.Unlock()

	where := n.Meta.Source
	if where == "" || slices.Contains(s.Stats.L2UnpredictedAt, where) {
		return
	}

	if len(s.Stats.L2UnpredictedAt) >= most {
		return
	}

	s.Stats.L2UnpredictedAt = append(s.Stats.L2UnpredictedAt, where)
	slices.Sort(s.Stats.L2UnpredictedAt)
}

func (s *Scheduler) noteUnobserved(n *ir.Node, base []ir.NodeID, res Result) {
	// A step with no base has nothing to observe *of* one, so it is not a step
	// that failed to be observed - it is a step there was nothing to say about.
	// Counting those made every corpus build report several, which is the shape
	// of number that trains people to ignore the line it is on (E218).
	if len(base) == 0 {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.Stats.Unobserved++

	why, stated := unobservedReason(res)

	// **A stated reason outranks a derived one, however late it arrives.** The
	// two derived reasons are what every step of an unwatchable kind says, and
	// a build has many of those, so first-wins reports the reason that names a
	// category and hides the one that names a defect. A cold substrate build
	// said `Earthfile:197: nothing observed this step` about a `COPY` while
	// discarding why the `RUN cargo build` above it - the step the build
	// actually needed observed - had produced nothing.
	//
	// Among equals it is still first-wins, so the line does not churn.
	if s.Stats.UnobservedWhy != "" && (!stated || s.Stats.unobservedStated) {
		return
	}

	// Together, always: a reason attached to another step's source line sends
	// the reader to a step that did not fail.
	s.Stats.UnobservedWhy, s.Stats.unobservedStated = why, stated
	s.Stats.UnobservedWhere = n.Meta.Source
}

// unobservedReason says why a step's observation is unusable, and whether the
// observation source said so itself.
func unobservedReason(res Result) (why string, stated bool) {
	switch {
	case len(res.Observation.Why) > 0:
		return res.Observation.Why[0], true

	case !res.Observed:
		// No source at all, which is a different thing from a source that
		// missed something: nothing was watching.
		return "nothing observed this step", false

	default:
		// Complete, and saying nothing about the base - so it agrees with every
		// base in existence and must not be keyed (I3).
		return "the step looked at nothing in its base", false
	}
}

// runStep runs a step, rebuilding an input that could not be obtained.
//
// **A layer that cannot be fetched is not a layer that cannot exist.** A worker
// went behind a firewall, a machine left the fleet, a network went away - and the
// step that produced it is still in the graph. Every other source in this engine
// degrades rather than fails (I6, I11), and the fleet was the one that did not:
// a driver that could not bring a delegated result back failed the build (E278).
//
// Once. An input still unobtainable after the step that makes it has been run
// here is not a transfer problem, and retrying for ever turns a broken build
// into a hanging one.
func (s *Scheduler) runStep(
	ctx context.Context, n *ir.Node, w Worker, base []ir.NodeID, sources [][]ir.NodeID,
) (Result, error) {
	s.remember(n, base, sources)

	res, err := s.runStepOnce(ctx, n, w, base, sources)

	var missing MissingInputError
	if !errors.As(err, &missing) || !s.rebuild(ctx, missing.Layer) {
		return res, err
	}

	return s.runStepOnce(ctx, n, w, base, sources)
}

// remember keeps what a step was run with, so it can be run again.
func (s *Scheduler) remember(n *ir.Node, base []ir.NodeID, sources [][]ir.NodeID) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.inputs == nil {
		s.inputs = map[ir.NodeID]ranWith{}
	}

	s.inputs[n.ID()] = ranWith{base: base, sources: sources}
}

// rebuild runs whatever produced this layer, here, and says whether it worked.
//
// On the invoking machine deliberately: the layer was unobtainable from wherever
// it was, so producing it there again would be producing it out of reach again.
func (s *Scheduler) rebuild(ctx context.Context, id ir.NodeID) bool {
	n, ok := s.producerOf(id)
	if !ok {
		return false
	}

	s.mu.Lock()
	with, ok := s.inputs[n.ID()]
	s.mu.Unlock()

	if !ok {
		return false
	}

	res, err := s.runStepOnce(ctx, n, s.invoker(), with.base, with.sources)

	// The same step, so the same layer (I1) - and if it is not, something more
	// interesting than a transfer is wrong and the caller should see the
	// original failure rather than a surprise.
	return err == nil && res.Layer == id
}

// invoker is the local worker, or an empty one if this build has none.
func (s *Scheduler) invoker() Worker {
	for _, w := range s.Workers {
		if w.IsInvoker {
			return w
		}
	}

	return Worker{}
}

func (s *Scheduler) runStepOnce(
	ctx context.Context, n *ir.Node, w Worker, base []ir.NodeID, sources [][]ir.NodeID,
) (Result, error) {
	if s.Materialiser == nil {
		// **Named by operation as well as source.** One `COPY` line is two
		// nodes - the context staged, then the file copied - so a log keyed on
		// the source alone shows `exec Earthfile:8` twice with very different
		// costs and no way to tell which is which. Half an hour went into
		// attributing a sandbox dial to the wrong one (E875).
		endExec := timing.Phase("exec", fmt.Sprintf("%v %s", n.Op.Kind, n.Meta.Source))
		defer endExec()

		return s.Executor.Run(ctx, n, w, base, sources)
	}

	// Where the scheduler owns the filesystem it materialises here, so that a
	// leaked mount is impossible on the failure path. Where the executor owns it
	// - anything in a VM - this is nil and the executor assembles the same stack
	// on its own side.
	h, err := s.Materialiser.Materialise(ctx, base)
	if err != nil {
		return Result{}, fmt.Errorf("materialise base: %w", err)
	}

	defer func() {
		endRelease := timing.Phase("release", n.Meta.Source)

		rerr := h.Release()

		endRelease()

		if rerr != nil && err == nil {
			err = rerr
		}
	}()

	endExec := timing.Phase("exec", fmt.Sprintf("%v %s", n.Op.Kind, n.Meta.Source))
	defer endExec()

	return s.Executor.Run(ctx, n, w, base, sources)
}

// ranWith is what a step was given, kept so it can be given the same again.
type ranWith struct {
	base    []ir.NodeID
	sources [][]ir.NodeID
}

// stepIdent is a step's positional identity: where it sits in the Earthfile,
// which is what a human means by "the same step" across two builds.
//
// Falls back to node identity when there is no source location, which keeps
// synthetic graphs working at the cost of coarser attribution - a change then
// reports as a graph-shape difference, which is true but less useful.
func stepIdent(n *ir.Node) string {
	if n.Meta.Source != "" {
		return n.Meta.Source
	}

	return n.ID().String()
}

// place chooses a worker for a node.
//
// The hard filter runs first and is not negotiable: a worker failing any
// constraint is ineligible regardless of how attractive it looks. Among the
// eligible, least-loaded wins, and ties are broken by worker ID so the choice
// does not depend on slice order or map iteration.
func (s *Scheduler) place(
	n *ir.Node, load map[string]int, placed map[ir.NodeID]Worker,
) (Worker, error) {
	eligible := make([]Worker, 0, len(s.Workers))

	native := s.native()

	for _, w := range s.Workers {
		if !eligibleFor(n, w, native) {
			continue
		}

		eligible = append(eligible, w)
	}

	// **Emulation is a second pass, not a looser first one.** Widening
	// eligibility instead would let an idle emulator take work from a busy
	// machine of the right architecture, and that is never the faster choice.
	// Not "usually slower": emulated work runs on the order of a hundred times
	// slower, because every instruction goes through an interpreter. A queue on
	// the native machine would have to be a hundred steps deep before the
	// comparison even became close.
	//
	// That makes the ordering a rule rather than a heuristic, and it is why
	// there is no load comparison between the two passes and should not be one.
	// Only when nothing can run the step natively is a machine that can emulate
	// it considered at all.
	if len(eligible) == 0 {
		for _, w := range s.Workers {
			if !w.canEmulate(n.Platform) {
				continue
			}

			// **The same predicate, with the one question it would fail
			// answered.** Every other constraint still holds - an invoker-only
			// step still needs the invoker - and restating them here is how the
			// placement model and the fleet's guarantee drifted apart before
			// (E426). A copy of the node would have been the obvious way to say
			// "pretend the platform matches", and `ir.Node` carries a lock.
			if eligible0(n, w, native, true) {
				eligible = append(eligible, w)
			}
		}
	}

	if len(eligible) == 0 {
		return Worker{}, noWorkerFor(n, s.Workers)
	}

	// What each machine would have to fetch, as a load it is already carrying.
	//
	// **Priced rather than absolute.** A chain must stay where its base is; a
	// fan-out must spread, and almost every build starts `FROM` one common
	// image - so affinity that ignored load would put every step of an
	// eight-way parallel build on one machine while seven watched, which is
	// worse than no affinity at all. A holder wins a tie and loses to a machine
	// that is `transferCost` less busy.
	cost := make(map[string]int, len(eligible))
	for _, w := range eligible {
		// **Doubled, so the price can be half a step.** A whole step was too
		// much: with it, every child of a shared base followed the base onto
		// one machine and two fleet tests reported that nothing crossed the
		// network at all. `fleet.transferCost` reasoned this out in half-steps
		// already and this is the same calibration.
		cost[w.ID] = 2 * load[w.ID]
		if !holdsBase(w.ID, n, placed) {
			cost[w.ID] += transferCost
		}
	}

	sort.Slice(eligible, func(i, j int) bool {
		ci, cj := cost[eligible[i].ID], cost[eligible[j].ID]
		if ci != cj {
			return ci < cj
		}

		return eligible[i].ID < eligible[j].ID
	})

	return eligible[0], nil
}

// native is the invoking machine's platform.
//
// The invoker is the one worker whose platform is known without being announced,
// which is why it is the reference an unstated platform resolves against.
func (s *Scheduler) native() ir.Platform {
	for _, w := range s.Workers {
		if w.IsInvoker {
			return w.Platform
		}
	}

	return ir.Platform{}
}

// eligibleFor applies green paper §4.7.1's hard constraints.
//
// native is the invoking machine's platform, and it is what an unstated one on
// the node means.
func eligibleFor(n *ir.Node, w Worker, native ir.Platform) bool {
	return eligible0(n, w, native, false)
}

// eligible0 is eligibleFor with the architecture question settled by the caller.
//
// `platformSatisfied` is true only for the emulation pass, where the machine can
// run the step's platform by emulating it - every other constraint is asked
// exactly as it is asked of a native placement, from this one copy of them.
func eligible0(n *ir.Node, w Worker, native ir.Platform, platformSatisfied bool) bool {
	// Everything the fleet will refuse to delegate.
	//
	// One list, in `ir`, read by both: the fleet's refusal is the guarantee and
	// this is the model of it, and they were written separately - so placement
	// knew about the host and nothing else, charging a worker for every step
	// needing a secret, a docker daemon, a terminal or a cache mount, and
	// leaving the invoker uncharged for all of them (E426, E430).
	//
	// The schedule was already deterministic. It was not true, and only the
	// first of those is checked anywhere.
	if only, _ := n.Op.OnInvokerOnly(); only {
		return w.IsInvoker
	}

	// A mounted step runs on the invoker, and placement has to know it.
	//
	// The fleet refuses to delegate one - `fleet/delegate.go` returns
	// ErrNotDelegable for a step with mounts - so it lands on the invoker
	// whatever was decided here. Deciding otherwise charged a worker for work it
	// never did and left the invoker uncharged for work it did, so every later
	// decision was made against a load map that did not describe the build
	// (E426).
	//
	// The schedule was already deterministic; it was not true. Those are
	// different properties and only the first was being kept.
	//
	// Stated here as well as there on purpose: this is the placement's model of
	// where work can go, and the fleet's is the guarantee. Two checks at two
	// boundaries reading the same fact, which is the shape E384 argued for - not
	// E382's redundancy, where both copies sat in one place.
	// An unstated platform means **this machine's**, not anybody's.
	//
	// On one machine the distinction does not arise. On a fleet of mixed
	// architectures it is the difference between a build and a wrong build: a
	// step written without a platform means native, and running it elsewhere
	// produces binaries for a machine nobody asked about, filed under a key
	// that does not record which (E267). The failure is silent in the worst
	// way - the step succeeds and the layer is real.
	if platformSatisfied {
		return true
	}

	return platformFits(n, w, native)
}

// eligibleApartFromPlatform is everything eligibleFor checks except which
// architecture the machine is.
//
// Emulation reads it: a machine that can emulate the step's platform must still
// be the invoker when the step demands one, and must still not be charged with
// a mounted step. Only the architecture is in question, and only the
// architecture is skipped.
// platformFits is the architecture half of eligibility.
func platformFits(n *ir.Node, w Worker, native ir.Platform) bool {
	want := n.Platform
	if want == (ir.Platform{}) {
		want = native
	}

	// Nothing anywhere declares a platform: every in-process fleet, every test,
	// and a single-machine build before anybody has configured one. There is no
	// mismatch to protect against, and refusing would refuse every such build on
	// the way to protecting none.
	if want == (ir.Platform{}) {
		return true
	}

	// A worker that has not said what it is gets nothing. Refusing to guess
	// costs a slower build; guessing costs a wrong one.
	//
	// **Loose about the variant**, which is `ir.Platform.Matches` and is the same
	// rule three other places make: a worker reports `runtime.GOOS/GOARCH` and so
	// has no variant to report, and comparing the structs whole made a
	// `linux/arm64` machine ineligible for a step written `linux/arm64/v8` -
	// sending it to the emulation pass on the machine that could run it (E952).
	if w.Platform.Matches(want) {
		return true
	}

	// **A translator is not emulation's kind of cost.** Rosetta compiles a
	// binary ahead of time and caches it; the second pass exists for
	// interpreters, which are a hundredfold slower and must never take work
	// from a native machine. A machine measured within half a percent of native
	// competes in the first pass, on load, like any other (E-F1).
	return w.canTranslate(want)
}

// evalNode evaluates one step: lookup, execute if needed, record, publish.
//
// Extracted from Run so that steps can be evaluated concurrently. Every access
// to shared state goes through s.mu; the per-step work outside it - lookups,
// execution, hashing - is where the time goes and is exactly what must overlap.
func (s *Scheduler) evalNode(ctx context.Context, n *ir.Node, idx int) error {
	// **The whole of evaluating a node, so the gap around `step` has a number.**
	// Per-step cost rises with the depth of a chain - 13ms a step at 40 and 19ms
	// at 80 - while the `step` phase inside this one is flat. The difference is
	// everything else here: building the node's stack from its inputs',
	// flattening it, deriving the key, taking the component digests, and the
	// bookkeeping after the step returns (E831).
	//
	// `eval` minus `step` is the quantity that grows. Timed rather than reasoned
	// about, because the last three gaps in this log turned out to be the
	// largest thing in their path once somebody measured them.
	defer timing.Phase("eval", n.Meta.Source)()

	// **Bracketed here rather than around the step, so a cache hit counts as
	// progress.** A build churning through hits while one step runs long is
	// working, and a watch that only saw executions would call it stalled.
	s.stall.begin(n.ID(), n.Meta.Source, n.Meta.Description, time.Now())
	defer func() { s.stall.end(n.ID(), time.Now()) }()

	// The half of `eval` that is not the step: stack, key and digests, each
	// walking a base one layer deeper than the last.
	endBefore := timing.Phase("eval:before", n.Meta.Source)

	// **Timed separately, because eval:before is four seconds and everything
	// inside it that has a phase is zero.** flatten, key and digests each
	// measure 0.000s while the region containing them measures 4.020s, so the
	// time is spent reaching them - and the only thing here that can block is
	// this lock. Whether that is contention or a step holding it across a guest
	// round trip is the difference between a scheduling defect and a slow
	// backend, and nothing said which.
	endLock := timing.Phase("eval:lock", n.Meta.Source)

	// Shared state is read under the lock and released before the expensive
	// work. Holding it across a step's execution would serialise the build
	// again, which is the whole thing this is for.
	s.mu.Lock()

	endLock()

	if _, ok := s.done[n.ID()]; ok {
		s.mu.Unlock()

		return nil
	}

	// A CATCH handler over a build that did not fail, or a step standing on one
	// that was skipped. Skipped rather than run against whatever it could reach
	// instead: the second command of a handler stands on the first, and running
	// it against the guarded step's filesystem would execute half a recovery
	// over a build that never went wrong.
	if s.skip(n) {
		s.skipped[n.ID()] = true
		s.done[n.ID()] = Result{}
		s.mu.Unlock()

		return nil
	}

	var stack []ir.NodeID

	// Inputs are what the step stands on. Sources are read from and never
	// stacked: stacking a build context would merge the host's directory layout
	// into the image, and stacking an artifact's target would merge a whole
	// other image in. The distinction is structural now rather than a check on
	// an input's kind, which only worked while a context was the sole source.
	for _, in := range n.Inputs {
		stack = append(stack, s.stacks[in.ID()]...)
	}

	// Inputs the step reads without standing on them: folded into the key
	// because the result depends on them, kept out of the stack because they
	// must not be mounted.
	var (
		// refs identify the sources for the *key*: everything a copy reads out
		// of each, which for a target is its whole stack. See SourceRef.
		refs []ir.NodeID
		// srcStacks are what a copy reads from. Stacks rather than single
		// layers, because an artifact need not be produced by its target's last
		// step: a build that makes a jar, reads a version out of it, and then
		// saves the jar has that jar two layers down.
		srcStacks [][]ir.NodeID
	)

	for _, src := range n.Sources {
		// Named apart from the step's own stack, which is in scope here and
		// means something else entirely: this one is what a copy reads out of,
		// that one is what the step stands on.
		srcStack := s.stacks[src.ID()]
		if len(srcStack) == 0 {
			srcStack = []ir.NodeID{s.done[src.ID()].Layer}
		}

		refs = append(refs, SourceRef(srcStack))
		srcStacks = append(srcStacks, srcStack)
	}

	s.stacks[n.ID()] = stack

	if s.nodes == nil {
		s.nodes = map[ir.NodeID]*ir.Node{}
	}

	s.nodes[n.ID()] = n
	s.mu.Unlock()

	// 𝑏: exactly the inherited stacks. An input's stack already ends with that
	// input's own layer, so appending it again would put every layer in twice -
	// which overlayfs refuses with ELOOP, and which the simulator accepts
	// happily.
	base := stack

	var flat Flattening

	endFlatten := timing.Phase("flatten", n.Meta.Source)

	base, flat = Flatten(base, s.maxStack(), SquashID)

	endFlatten()

	// A flattened stack names a layer that does not exist yet. Building it is
	// the executor's, because the executor is the only party that knows where
	// layers live - and optional, because a simulator has no filesystem to
	// build one in.
	if flat.Applied() {
		if sq, ok := s.Executor.(Squasher); ok {
			// **Timed, because it is the largest untimed thing in a microVM
			// build.** `eval:before` was 4.558s for one step against 0.035s for
			// the same step under namespaces, and nothing inside it said which
			// part - the key derivation beside this has a phase and is
			// microseconds. A squash is real filesystem work in the guest, and
			// the deepest base in the tree is the one that triggers a flatten.
			// The depth is in the label because "a squash happened" and "a
			// squash of 70 layers happened" are different facts, and the
			// threshold it crossed is a number somebody chose.
			endSquash := timing.Phase("squash", fmt.Sprintf("%s (%d layers)",
				n.Meta.Source, flat.To-flat.From))

			err := sq.Squash(ctx, flat.Into, stack[flat.From:flat.To])

			endSquash()

			if err != nil {
				return fmt.Errorf("collapse %d layers into one: %w", flat.To-flat.From, err)
			}
		}
	}

	endKey := timing.Phase("key", n.Meta.Source)
	key := DeriveChainKey(n, base, refs)

	endKey()

	// **Timed because eval:before is the gap.** With the machine now kept
	// between builds, eval:before is 4.578s of a microVM build against
	// effectively nothing under namespaces - and the squash, which was the
	// obvious suspect, does not fire. What is left in here is the stack, the
	// key and these digests, and only the key had a phase.
	endDigests := timing.Phase("digests", n.Meta.Source)

	bd, od, ed, pd := componentDigests(n, base)

	endDigests()

	rec := StepRecord{
		Ident: stepIdent(n), Node: n.ID(), Class: StepClass(n), Kind: n.Op.Kind,
		Base: bd, Op: od, Env: ed, Plat: pd,
		ChainKey: key, Flattened: flat, Meta: n.Meta, Seq: idx,
	}

	if flat.Applied() {
		s.bump(&s.Stats.Flattened)
	}

	// A host step is never cached and never hits a cache.
	//
	// It runs unsandboxed on the invoking machine, so nothing bounds what it
	// observed: A3 does not hold, ε is not a bound, and any key derived from it
	// is a claim about a step that could have read anything. Reading an entry
	// would run nothing and report that the machine had been changed; writing
	// one would offer that claim to every later build (I7).
	//
	// Enforced here rather than left to an executor to declare, because an
	// executor that forgot would produce exactly the wrong answer silently.
	// Uncacheable: a host step, because nothing bounds what it observed (I7); a
	// step the author marked --no-cache, because they have declared it is not a
	// function of its inputs; and a step inside a WITH DOCKER block that did not
	// ask for a daemon of its own, because the one it is handed may be an outer
	// step's and every image already in it is state this key does not describe.
	// `RUN docker images` is the plainest case - it prints exactly that state.
	//
	// **The docker case has narrowed, which is the ending that comment promised.**
	// A block that said `--isolate` gets a daemon of its own whose storage lives
	// in the step's own overlay and is thrown away with the step (E381), so
	// there is no state outliving the build for the key to fail to describe.
	// Every other docker block may be handed a daemon something else has been
	// using, and is still refused.
	//
	// The test is `IsolateDocker` and not `NoCache`, although the interpreter
	// sets both. Reading `NoCache` here would be reading the same decision
	// twice; reading a different field keeps this check independent of the one
	// upstream, which is the whole reason it is enforced here rather than left
	// to a caller to declare.
	//
	// They arrive by different routes and mean the same thing here: there is no
	// honest key for the result, so it is neither looked up nor published.
	host := n.Op.Kind == ir.OpHost || n.Op.NoCache ||
		(n.Op.Docker && !n.Op.IsolateDocker)

	// Not asked at all, rather than asked and ignored.
	//
	// This read `hit && !host` on each tier, so an uncacheable step consulted
	// both and discarded the answer - a store read and a view computation per
	// step, for a result that could not be used. Worse, `tryL2` *counts* why it
	// declined, so every such step reported itself unpredicted on every build
	// for ever, which is a number saying the tier is broken when the answer is
	// that it does not apply (E226).
	rec.Unkeyed = host

	if host {
		s.noteUncacheable(n)
	}

	if !host {
		// L1. A hit skips execution entirely; a miss does the work. There is no
		// third outcome (I4).
		// An entry that cannot say what its image declared is not a hit: the
		// stack it would produce is missing an element, and nothing downstream
		// could tell (§3.2a).
		endLookup := timing.Phase("lookup", n.Meta.Source)
		e, hit := Lookup(s.cacheToRead(), s.Blobs, s.Trusted, key)

		endLookup()

		if hit && usableDeclaration(n.Op.Kind, e) && answersFor(n, e) {
			rec.Layer, rec.Exit, rec.Bytes, rec.Outcome = e.Layer, e.Exit, e.Bytes, OutcomeL1Hit
			// A fact about the step, not about this run of it: the key having
			// matched is what says the same copy put the same bytes in the
			// same place.
			rec.Placements = e.Placements
			s.finish(n, base, Result{
				Layer: e.Layer, Layers: e.Layers, Exit: e.Exit, Bytes: e.Bytes,
				Declares: e.Declares, Placements: e.Placements,
				Stdout: e.Stdout, StdoutWhole: e.StdoutWhole,
			}, rec)
			s.bump(&s.Stats.Hits)

			return nil
		}

		// Κₜ. **After Κ₁ and before Κ₂**, and both halves of that matter: the
		// fold it needs costs about 9ms on a 20k-entry base, so a fully cached
		// build must never reach it, while it needs no profile and no view, so
		// it is cheaper than the tier below. The base is folded once per chain
		// rather than once per step - see store.Folder, which is what makes the
		// figure a per-chain cost and not a per-step one.
		//
		// What it buys is the rebuilt base. A layer's identity hashes its
		// mtimes (I8), so a deterministic step rebuilt after an eviction has a
		// different id and Κ₁ misses above it although nothing observable
		// changed - fourteen of eighteen results, measured over two cold builds
		// of examples/rust-layered. See DeriveContentKey.
		if ck, ok := DeriveContentKey(n, base, refs, s.Blobs); ok {
			ce, chit := Lookup(s.cacheToRead(), s.Blobs, s.Trusted, ck)
			if chit && usableDeclaration(n.Op.Kind, ce) && answersFor(n, ce) {
				rec.Layer, rec.Exit, rec.Bytes = ce.Layer, ce.Exit, ce.Bytes
				rec.Outcome, rec.Placements = OutcomeContentHit, ce.Placements
				s.finish(n, base, Result{
					Layer: ce.Layer, Layers: ce.Layers, Exit: ce.Exit, Bytes: ce.Bytes,
					Declares: ce.Declares, Placements: ce.Placements,
					Stdout: ce.Stdout, StdoutWhole: ce.StdoutWhole,
				}, rec)
				s.bump(&s.Stats.ContentHits)

				// **Answered by Κₜ, remembered as Κ₁**, for the reason a Κ₂ hit
				// is: Κ₁ is the narrower claim and names this exact base, which
				// the hit just established produces this result. Without it the
				// fold is repaid on every build for ever (E564).
				if s.Cache != nil {
					s.Cache.Put(key, ce)
				}

				return nil
			}
		}

		// L2. Consulted only when L1 missed, which is exactly when the
		// alternative is a full rebuild (green paper 4.3).
		// The path count is in the label because "L2 took four seconds" and
		// "L2 took four seconds for nine thousand paths" are different faults:
		// the first is a slow store, the second is a question nobody should be
		// asking. The two backends keep separate histories, so they can predict
		// different sets for the same step.
		endL2 := timing.Phase("l2", fmt.Sprintf("%s (%d predicted)",
			n.Meta.Source, len(PredictedReads(predOf(s.Profiles, n)))))
		e, hit = s.tryL2(ctx, n, base, refs)

		endL2()

		if hit && usableDeclaration(n.Op.Kind, e) && answersFor(n, e) {
			rec.Layer, rec.Exit, rec.Bytes, rec.Outcome = e.Layer, e.Exit, e.Bytes, OutcomeL2Hit
			rec.Placements = e.Placements
			s.finish(n, base, Result{
				Layer: e.Layer, Layers: e.Layers, Exit: e.Exit, Bytes: e.Bytes,
				Declares: e.Declares, Placements: e.Placements,
				Stdout: e.Stdout, StdoutWhole: e.StdoutWhole,
			}, rec)
			s.bump(&s.Stats.L2Hits)

			// **Answered by Κ₂, remembered as Κ₁.** The observed-input tier is
			// the expensive one - it derives a key from what the step read last
			// time and consults a profile to do it - and without this the same
			// step pays it on every build for ever: this repository's own
			// `+earthly` reported "27 by observed inputs" on run after run,
			// never once falling to fewer (E564).
			//
			// Sound because Κ₁ is the narrower claim. It names this exact base,
			// operation, environment and platform, and the hit just established
			// that this result is what those produce; a later build that
			// matches all of them would read the same files and get the same
			// answer, which is what Κ₁ means.
			//
			// The entry is stored as it was found, writer included. It is a
			// record of somebody else's result being reused rather than of this
			// build producing one, and rewriting the writer would launder that.
			if s.Cache != nil {
				s.Cache.Put(key, e)
			}

			return nil
		}
	}

	s.bump(&s.Stats.Misses)

	// Placement was decided before the build started, so nothing here depends on
	// what other steps happen to be doing.
	endBefore()

	endStep := timing.Phase("step", n.Meta.Source)
	res, err := s.runStep(ctx, n, s.placed[n.ID()], base, srcStacks)

	endStep()
	if err != nil {
		// **A stopped step leaves a record.** Returning here without one made a
		// cancelled step indistinguishable from one that never started, so
		// "which steps did this failure stop" had no answer anywhere - the build
		// error blames the root failure and says nothing about what it stopped
		// (E969).
		if isCancellation(err) {
			rec.Outcome, rec.Cause = OutcomeCancelled, cancelReason(ctx)
			s.record(rec)
		}

		return fmt.Errorf("run %s: %w", n.ID(), err)
	}

	rec.Layer, rec.Exit, rec.Bytes, rec.Outcome = res.Layer, res.Exit, res.Bytes, OutcomeMiss

	// Kept whether or not the observation is usable: where a copy put something
	// is a fact about this step regardless of how well anyone watched it.
	rec.Placements = res.Placements

	// An observation is usable only if it is closed: everything the step
	// observed is in it. A source that reports its own loss is honest and costs
	// an L2 hit; one that hides it costs correctness.
	if usableObservation(n, base, res) {
		endObs := timing.Phase("observe", n.Meta.Source)

		rec.ObservedKey = DeriveObservedKey(n, refs, res.Observation)
		rec.Observation, rec.Observed = res.Observation, true
		rec.ObsDigest = observationDigest(res.Observation)

		endObs()
	}

	// A step that ran and failed is a result, not an executor error - but it is
	// not a success, and the build stops. The failure is not cached: a cached
	// failure would make the next build fail identically without running
	// anything, so fixing the cause would appear to change nothing.
	if res.Exit != 0 {
		s.record(rec)

		err := &StepError{
			Source:   n.Meta.Source,
			Desc:     n.Meta.Description,
			Exit:     res.Exit,
			Output:   res.Output,
			Streamed: res.Streamed,
		}

		// A tolerated step is TRY: what stands on it must still run, because
		// FINALLY reads the filesystem this step left behind, and that is the
		// only reason TRY exists. The build still fails - remembered here and
		// returned once everything has run, so a red test suite cannot report a
		// green build.
		//
		// The layer is kept for the same reason and cached for none: a failed
		// step is never published, tolerated or not.
		if !n.Op.Tolerate || !res.Captured {
			return err
		}

		s.mu.Lock()
		s.tolerated = append(s.tolerated, err)
		s.failed[n.ID()] = true
		s.mu.Unlock()

		s.finish(n, base, Result{Layer: res.Layer, Exit: res.Exit, Bytes: res.Bytes}, rec)

		return nil
	}

	// A result whose layer was not captured names nothing. The zero NodeID is a
	// well-formed digest, so publishing it would assert that this step produces
	// the empty layer, and every later build sharing its key would hit that
	// assertion (green paper I11).
	if !res.Captured || host {
		rec.Outcome = OutcomeUncaptured
		s.finish(n, base, res, rec)

		return nil
	}

	s.finish(n, base, res, rec)

	if s.Cache != nil {
		// Content travels with the claim, because it is what a later build
		// compares this one against. The executor has computed it since the
		// guest protocol carried two digests, and until now nothing read it -
		// four layers of plumbing to a dead end, and the reason the conflict
		// check was comparing the digest that legitimately changes (E81).
		e := Entry{
			Layer: res.Layer, Layers: res.Layers, Content: res.Content,
			Exit: res.Exit, Bytes: res.Bytes, Writer: s.Writer,
			// Declared unconditionally: this result came from running the step,
			// so whether it declares anything is known even when the answer is
			// nothing.
			Declares: res.Declares, Declared: true,
			// What the step printed, so a later hit reproduces what it observed
			// and not only what it did.
			Stdout: res.Stdout, StdoutWhole: res.StdoutWhole,
			// Where this step's copies put things, so a later build served
			// this entry can still name a traced read as a checkout path.
			Placements: res.Placements,
		}

		// Both keys name the same result. Κ₁ is what the next identical build
		// hits; Κ₂ is what a build over a *different* base hits when it touched
		// nothing that differs.
		s.Cache.Put(key, e)

		// And Κₜ, which is what a build over a base that was *rebuilt* hits -
		// the same bytes under a new layer id. Published unconditionally rather
		// than behind a usable-observation test: it asserts nothing about what
		// the step read, only about what its base held, which the store either
		// can say or cannot.
		if ck, ok := DeriveContentKey(n, base, refs, s.Blobs); ok {
			s.Cache.Put(ck, e)
		}

		// **Recorded whatever the observation was worth.** A step that ran took
		// however long it took, and whether its *reads* were usable says
		// nothing about that - so this sits outside the switch below rather
		// than sharing its guard.
		if s.Costs != nil {
			s.Costs.Put(StepClass(n), res.Duration)
		}

		switch {
		case s.Profiles == nil:
		// Not an unobserved step: watched fine, and barred from Κ₂ for what
		// its result depends on. See ReadsTheBaseClock.
		case ReadsTheBaseClock(n):
		case usableObservation(n, base, res):
			s.Profiles.Put(StepClass(n), res.Observation)
			s.Cache.Put(DeriveObservedKey(n, refs, res.Observation), e)

		default:
			s.noteUnobserved(n, base, res)
		}
	}

	return nil
}

// finish publishes a step's result and its record together, so no other step can
// observe one without the other.
func (s *Scheduler) finish(n *ir.Node, base []ir.NodeID, res Result, rec StepRecord) {
	// **Before the lock**, because Echo reaches a display and a display is not
	// this scheduler's to block on. Outside it there is nothing shared to
	// guard: res is this step's and n is read-only.
	//
	// Only where the step did not run. A step that ran has already printed
	// these lines through the same sink, and saying them twice is worse than
	// not saying them at all.
	if s.Echo != nil && res.Stdout != "" && rec.Outcome.Served() {
		s.Echo(n, res.Stdout)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.done[n.ID()] = res

	// A zero identity is "no layer", exactly as it is "no declaration" below:
	// the empty base produces one, and pushing it would make every stack above
	// it name an element the store can never hold.
	stack := base

	switch {
	case len(res.Layers) > 0:
		// A step that produced a stack: every layer joins, oldest first.
		for _, l := range res.Layers {
			if l != (ir.NodeID{}) {
				stack = pushLayer(stack, l)
			}
		}

	case res.Layer != (ir.NodeID{}):
		stack = pushLayer(base, res.Layer)
	}

	// Above the layer it came with, because a declaration applies to what comes
	// after it exactly as a layer does.
	if res.Declares != (ir.NodeID{}) {
		stack = pushLayer(stack, res.Declares)

		// Lazily, because this is the only writer and a Scheduler assembled
		// field by field - which is how the tests here build one - has not been
		// through Run's setup.
		if s.declared == nil {
			s.declared = map[ir.NodeID]bool{}
		}

		s.declared[res.Declares] = true
	}

	s.stacks[n.ID()] = stack
	s.Record.Steps = append(s.Record.Steps, rec)

	// Summed and maxed, under the lock that already guards the rest: a cache hit
	// contributes nothing, which is the point of it (E467).
	s.Stats.CPU += res.CPU

	if res.MaxRSS > s.Stats.MaxRSS {
		s.Stats.MaxRSS = res.MaxRSS
	}
}

// record stores a record without a result, for a step that failed.
func (s *Scheduler) record(rec StepRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.Record.Steps = append(s.Record.Steps, rec)
}

// bump increments a counter under the lock. Statistics are shared, and a build
// whose numbers depend on scheduling is a build whose numbers mean nothing.
func (s *Scheduler) bump(counter *int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	*counter++
}

// skip reports whether a step has no reason to run. Called with s.mu held.
//
// Two ways to have none: it guards a step that did not fail, or it stands on
// something that was itself skipped. The second is what makes a handler of more
// than one command work, and it is transitive by construction - each step asks
// about its own inputs, which have already been decided.
func (s *Scheduler) skip(n *ir.Node) bool {
	if n.OnFailure != nil && !s.failed[n.OnFailure.ID()] {
		return true
	}

	for _, in := range n.Inputs {
		if s.skipped[in.ID()] {
			return true
		}
	}

	return false
}

// cacheToRead is the cache this build may read, which is none when the
// invocation said `--no-cache`.
//
// Written as a *read* path rather than as a flag at each site, because there are
// several lookups and a build that skipped some of them would be a build with an
// opinion about which parts of the cache it trusted (E462).
func (s *Scheduler) cacheToRead() ActionCache {
	if s.NoCache {
		return nil
	}

	return s.Cache
}

// archOf is the architecture half of a platform, which is what an interpreter is
// registered for: `tonistiigi/binfmt --install arm64` takes the architecture and
// not `linux/arm64`, and a message that pasted the whole platform into the
// command would hand the reader something that does not run.
func archOf(platform string) string {
	_, rest, ok := strings.Cut(platform, "/")
	if !ok {
		return platform
	}

	arch, _, _ := strings.Cut(rest, "/")

	return arch
}

// watchForStall starts the stall watch and returns its stop.
//
// A ticker at a fraction of the threshold rather than a timer at it, because
// the question "has anything happened lately" has no event to hang a timer on -
// the whole condition is the *absence* of events.
func (s *Scheduler) watchForStall() func() {
	after := s.Stall
	if after == 0 {
		after = DefaultStall
	}

	s.stall = newStalled(time.Now())

	if s.OnStall == nil || after < 0 {
		return func() {}
	}

	done := make(chan struct{})
	stopped := make(chan struct{})

	go func() {
		defer close(stopped)

		// A quarter, so a stall is reported within a quarter of the threshold
		// of crossing it and the tick is still cheap on a long build.
		tick := time.NewTicker(after / 4)
		defer tick.Stop()

		for {
			select {
			case <-done:
				return
			case now := <-tick.C:
				if note := s.stall.note(now, after); note != "" {
					s.OnStall(note)
				}
			}
		}
	}()

	return func() {
		close(done)
		<-stopped
	}
}

// predOf is the profile for a step's class, or an empty one.
//
// Read again here rather than threaded down from tryL2: this is a label, and a
// diagnostic that changes the shape of the code it measures is one nobody
// trusts.
func predOf(p Profiles, n *ir.Node) Observation {
	if p == nil {
		return Observation{}
	}

	got, ok := p.Get(StepClass(n))
	if !ok {
		return Observation{}
	}

	return got
}

// transferCost is what fetching a base is worth, in half-steps.
//
// The number that reconciles the two things placement has to do. A **chain**
// must stay where its base is, or it ships that base at every handoff; a
// **fan-out** must spread, and almost every build starts `FROM` one common
// image - so a price that ignored load would put every step of a parallel build
// on whichever machine happened to make the base.
//
// **One, against doubled loads, which means a holder wins a tie and loses as
// soon as it is one step busier.** A whole step was tried and was too much:
// every child of a shared base followed it onto one machine, and two fleet
// tests reported that nothing crossed the network at all. A chain is placed
// one step at a time and its loads are level, so a tie is exactly the case it
// needs.
//
// `fleet.transferCost` reaches the same calibration for the driver's own
// keep-or-delegate decision. Two numbers because the comparisons differ - that
// one weighs *this* machine against a fleet, this one weighs machines against
// each other.
const transferCost = 1

// holdsBase reports whether a worker is already making everything this step
// stands on.
//
// **Asked of the schedule, not of any machine.** Placement happens before
// anything runs, so no store can be asked what it holds - the layers do not
// exist yet. What *is* known is where each input will be produced, because
// placement walks the graph in topological order and has already decided. A
// step placed where its inputs are being made finds them there.
//
// Pure, which §4.7.3 requires: a schedule must be a byte-identical function of
// the graph and the inventory. An earlier attempt asked the executor whether a
// worker held a layer, which on a VM backend is an exec into the sandbox - I/O
// on the placement path, before the sandbox has started, and the build stopped
// with a step that had been stuck for six minutes.
//
// Every input, not any: a base is materialised whole, so a machine that would
// have half of it still fetches.
func holdsBase(worker string, n *ir.Node, placed map[ir.NodeID]Worker) bool {
	if len(n.Inputs) == 0 {
		return false
	}

	for _, in := range n.Inputs {
		if placed[in.ID()].ID != worker {
			return false
		}
	}

	return true
}
