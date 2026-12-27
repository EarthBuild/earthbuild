package guestd

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A store emptied because the *host* is short says so in the host's numbers.
//
// On a Mac with 49G free of 3.7T the host was 137G under its 186G reserve, the
// store held 3G, and the agent said only "the filesystem still has less than
// 637G free": the image's free space plus the shortfall, a number nobody could
// act on, about a filesystem that was not the one that was full.
func TestAShortHostIsNamedAsTheCause(t *testing.T) {
	t.Parallel()

	got := shortMessage(637<<30, 137<<30, 3<<30)

	assert.Contains(t, got, "the host's disk is 137G under the space it keeps free")
	assert.Contains(t, got, "held 3.0G")
	assert.Contains(t, got, "something other than this store is using the host's disk")
	assert.NotContains(t, got, "637G", "the image's own free space is not the reader's problem")
}

// With the host fine, the store's own target is the cause, as it was.
func TestAShortStoreStillNamesItsOwnTarget(t *testing.T) {
	t.Parallel()

	got := shortMessage(8<<30, 0, 1<<30)

	assert.Contains(t, got, "less than 8G free")
	assert.Contains(t, got, EnvStoreFree)
}
