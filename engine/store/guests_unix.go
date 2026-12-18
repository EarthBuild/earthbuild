//go:build unix

package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// Guest is this process's claim on a store, held while it serves builds from
// it, so another guest can tell it is there.
//
// **A lock, not a pid.** A file naming a pid outlives a crash and the pid is
// reused; a flock is the kernel's, and goes with the process however it ends.
// A marker whose lock can be taken is a guest that has gone.
type Guest struct {
	dir  string
	name string
	f    *os.File
}

// ClaimGuest marks this process as a guest of the store at root.
func ClaimGuest(root string) (*Guest, error) {
	dir := filepath.Join(root, "guests")

	err := os.MkdirAll(dir, 0o750)
	if err != nil {
		return nil, fmt.Errorf("prepare the store's guest list: %w", err)
	}

	f, err := os.CreateTemp(dir, strconv.Itoa(os.Getpid())+"-*")
	if err != nil {
		return nil, fmt.Errorf("claim the store: %w", err)
	}

	name := filepath.Base(f.Name())

	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("claim the store: %w", err)
	}

	return &Guest{dir: dir, name: name, f: f}, nil
}

// OthersLive reports whether another guest holds a claim on this store. A
// claim it can lock is one left by a guest that has gone, and is removed.
// Unreadable is answered yes: the cost of a wrong yes is a collection put off.
func (g *Guest) OthersLive() bool {
	entries, err := os.ReadDir(g.dir)
	if err != nil {
		return true
	}

	for _, e := range entries {
		if e.Name() == g.name {
			continue
		}

		if live(filepath.Join(g.dir, e.Name())) {
			return true
		}
	}

	return false
}

func live(at string) bool {
	f, err := os.OpenFile(at, os.O_RDWR, 0)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	defer f.Close()

	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		return true
	}

	_ = os.Remove(at)

	return false
}

// Release gives the claim up.
func (g *Guest) Release() {
	_ = os.Remove(filepath.Join(g.dir, g.name))
	_ = g.f.Close()
}
