//go:build !windows

package guestd

import "syscall"

// deviceOf is the filesystem a path is on, or false if it is not there.
func deviceOf(p string) (uint64, bool) {
	var st syscall.Stat_t

	if syscall.Stat(p, &st) != nil {
		return 0, false
	}

	return uint64(st.Dev), true //nolint:unconvert,gosec // int32 on darwin, uint64 on linux
}

// detached gives a child a session of its own, so it outlives this agent.
func detached() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }

// diskOf is the size and free space of the filesystem holding p.
func diskOf(p string) (size, free uint64, ok bool) {
	var st syscall.Statfs_t

	if syscall.Statfs(p, &st) != nil {
		return 0, 0, false
	}

	bsize := uint64(st.Bsize) //nolint:gosec,unconvert // never negative; int64 on linux

	return st.Blocks * bsize, st.Bavail * bsize, true
}
