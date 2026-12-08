//go:build linux

package trace

import (
	"fmt"
	"os"
	"strconv"
)

// memFiles keeps `/proc/<pid>/mem` open for the processes most recently traced.
//
// **Opening it is 4.25µs where the whole handler is 6.9µs** (E681): a traced
// call reads the path out of the stopped process, and it was opening and
// closing the same file it had opened for the call before.
//
// **Several, not one.** A cache of one assumed a step's path traffic is bursty
// per process, and a parallel compile is not: `go build`'s compilers interleave
// their traps, and one entry missed 7255 times in 8694 calls on the x86 box -
// on the single thread that answers every trap, with three quarters of them
// queued behind it.
//
// Bounded, and the least recently used is closed past the bound. A step forks
// thousands, a descriptor each is unbounded, and this engine has already
// overflowed a machine's file table once - the note in
// `scripts/reset-native-sandbox.sh` is what that looked like.
//
// **Held only by the notification loop**, which is one goroutine, so there is no
// lock here and there must not come to be a second caller without one.
//
// Safe against pid reuse by construction rather than by checking: a descriptor
// on this file is bound to the map it was opened against, not to the number, so
// it can never quietly return another process's memory.
//
// **But it can go stale on a live process, and failing safe is not the same as
// working.** `exec` replaces the map, and a traced shell execs constantly - so
// a descriptor kept across one reads EIO for a process that is alive and
// stopped in the very syscall this engine is answering. `pathVia` forgets that
// pid and reopens once rather than believing it.
type memFiles struct {
	// held is most recent first. A slice, not a map: at this size a scan is
	// cheaper than hashing, and the order is the eviction policy.
	held []heldMem
	// keep is the bound; zero means memFilesKept. A field so a test can show
	// eviction with two processes rather than seventeen.
	keep int
	// open is os.Open of /proc/<pid>/mem, named so a test can hand back a
	// descriptor that has gone stale - which is the case this has to survive
	// and which cannot be arranged with a real process.
	open func(pid uint32) (*os.File, error)
}

type heldMem struct {
	pid  uint32
	file *os.File
}

// memFilesKept is enough for a compile at full parallelism on a large machine
// and small beside any descriptor limit.
const memFilesKept = 16

// fileFor is the open file for a process, opening it if it is not held.
func (m *memFiles) fileFor(pid uint32) (*os.File, error) {
	for i, h := range m.held {
		if h.pid == pid {
			copy(m.held[1:i+1], m.held[:i])
			m.held[0] = h

			return h.file, nil
		}
	}

	f, err := m.opener()(pid)
	if err != nil {
		return nil, fmt.Errorf("open the target's memory: %w", err)
	}

	keep := m.keep
	if keep <= 0 {
		keep = memFilesKept
	}

	if len(m.held) >= keep {
		_ = m.held[len(m.held)-1].file.Close()
		m.held = m.held[:len(m.held)-1]
	}

	m.held = append(m.held, heldMem{})
	copy(m.held[1:], m.held)
	m.held[0] = heldMem{pid: pid, file: f}

	return f, nil
}

// forget closes what is held for this process, if anything is.
//
// Called on every failed read: a read that failed may have failed because the
// process ended or execed, and holding its descriptor open is both a leak and
// a claim about something that is gone.
func (m *memFiles) forget(pid uint32) {
	for i, h := range m.held {
		if h.pid == pid {
			_ = h.file.Close()
			m.held = append(m.held[:i], m.held[i+1:]...)

			return
		}
	}
}

// forgetAll closes everything held.
func (m *memFiles) forgetAll() {
	for _, h := range m.held {
		_ = h.file.Close()
	}

	m.held = nil
}

// Close releases every descriptor. A tracer that has stopped holds nothing.
func (m *memFiles) Close() error { m.forgetAll(); return nil }

// opener is how a target's memory is reached, defaulting to procfs.
func (m *memFiles) opener() func(uint32) (*os.File, error) {
	if m.open != nil {
		return m.open
	}

	return func(pid uint32) (*os.File, error) {
		return os.Open(procRoot + "/" + strconv.FormatUint(uint64(pid), 10) + "/mem") //nolint:gosec // a procfs path
	}
}
