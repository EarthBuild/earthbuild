package overlay

import (
	"strings"
	"testing"
)

// A step's upper is never synced: it is captured, then thrown away.
//
// Without `volatile`, the unmount syncs the upper's filesystem - every byte the
// step wrote, the whole Go build cache of a compile - on the critical path: 0.4s
// of the OpenTelemetry catalog build on bare metal, more than the margin Kiri
// Forge led by. The durability that sync gave a placed layer by accident is
// given back by the store's unsynced marker (store.RecoverUnsynced).
func TestAStepsUpperIsMountedVolatile(t *testing.T) {
	t.Parallel()

	for _, userxattr := range []bool{false, true} {
		opts := mountOptions([]string{"/l"}, "/u", "/w", userxattr)
		if !strings.Contains(","+opts+",", ","+volatile+",") {
			t.Errorf("userxattr=%v: %q does not ask for %s", userxattr, opts, volatile)
		}
	}
}
