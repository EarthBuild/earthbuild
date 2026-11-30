package guestd

import (
	"os"
	"syscall"
)

// deviceOf answers one device for every path that exists. The agent never
// runs here; this keeps the client building.
func deviceOf(p string) (uint64, bool) {
	_, err := os.Stat(p)

	return 0, err == nil
}

// detached is the default: the agent never runs here.
func detached() *syscall.SysProcAttr { return nil }
