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
