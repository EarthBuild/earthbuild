//go:build !darwin

package exec

// HousekeepCommand is the argument that makes this binary the sweeper. Only the
// Apple backend keeps sandboxes that outlive a build, so elsewhere it does
// nothing.
const HousekeepCommand = "__earth-housekeep"

// HousekeepMain does nothing off macOS.
func HousekeepMain() {}
