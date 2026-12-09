//go:build linux

package trace

import (
	"errors"
	"os"
	"os/exec"
	"testing"
)

// Several processes are held at once, because a step is several at once.
//
// **A cache of one missed 83% of the time on a real compile.** `go build` runs a
// compiler per package in parallel, their traps interleave, and every switch of
// pid closed one descriptor and opened another: 7255 opens for 8694 traced calls
// on the x86 box, at about 4µs each, on the one thread that answers every trap.
// Three quarters of those traps were already queued behind it.
func TestSeveralProcessesKeepTheirMemoryFiles(t *testing.T) {
	t.Parallel()

	var m memFiles

	defer func() { _ = m.Close() }()

	self := uint32(os.Getpid())

	first, err := m.fileFor(self)
	if err != nil {
		t.Fatalf("opening this process's memory: %v", err)
	}

	other := exec.CommandContext(t.Context(), "sleep", "30")

	err = other.Start()
	if err != nil {
		t.Skipf("no `sleep` to hold a second pid: %v", err)
	}

	defer func() { _ = other.Process.Kill(); _, _ = other.Process.Wait() }()

	second, err := m.fileFor(uint32(other.Process.Pid))
	if err != nil {
		t.Fatalf("opening another process's memory: %v", err)
	}

	if second == first {
		t.Fatal("two different processes were served the same memory file")
	}

	again, err := m.fileFor(self)
	if err != nil {
		t.Fatal(err)
	}

	if again != first {
		t.Error("switching to another process and back reopened the first:" +
			" interleaved compilers pay an open on nearly every trap")
	}
}

// Past the bound the least recently used is closed, not merely forgotten: a
// step forks thousands, and a descriptor each is how this engine once overflowed
// a machine's file table.
func TestTheLeastRecentMemoryFileIsClosedPastTheBound(t *testing.T) {
	t.Parallel()

	m := memFiles{keep: 1}

	defer func() { _ = m.Close() }()

	self := uint32(os.Getpid())

	first, err := m.fileFor(self)
	if err != nil {
		t.Fatal(err)
	}

	other := exec.CommandContext(t.Context(), "sleep", "30")

	err = other.Start()
	if err != nil {
		t.Skipf("no `sleep` to hold a second pid: %v", err)
	}

	defer func() { _ = other.Process.Kill(); _, _ = other.Process.Wait() }()

	_, err = m.fileFor(uint32(other.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}

	_, err = first.ReadAt(make([]byte, 1), 0)
	if !errors.Is(err, os.ErrClosed) {
		t.Errorf("the evicted memory file reads with %v, want it closed", err)
	}
}

func TestForgettingAMemoryFileClosesIt(t *testing.T) {
	t.Parallel()

	var m memFiles

	self := uint32(os.Getpid())

	f, err := m.fileFor(self)
	if err != nil {
		t.Fatalf("opening this process's memory: %v", err)
	}

	m.forget(self)

	_, err = f.ReadAt(make([]byte, 1), 0)
	if !errors.Is(err, os.ErrClosed) {
		t.Errorf("a forgotten memory file reads with %v, want it closed", err)
	}

	// And forgetting nothing is not an error, because the handler forgets on
	// every failed read without knowing whether there was anything to forget.
	m.forget(self)
}
