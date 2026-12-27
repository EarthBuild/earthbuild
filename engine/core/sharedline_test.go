package core_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/EarthBuild/earthbuild/engine/core"
	"github.com/EarthBuild/earthbuild/engine/ir"
)

// One Earthfile line can make many steps - `COPY . ./` makes one context step
// and one copy per top-level entry - and every one of them has that line as its
// positional identity. Matched by identity alone, each was compared with the
// *first* step on the line in the other build, so two identical builds reported
// "the command changed" at a line where nothing had (seen on a 52-hit, 0-miss
// build).
func TestStepsSharingALineAreMatchedInOrder(t *testing.T) {
	t.Parallel()

	g := &ir.Graph{Root: execAt(at(2), "COPY b ./")(execAt(at(2), "COPY a ./")(alpine))}

	d := core.Diverge(buildRec(t, g, nodeExec{}), buildRec(t, g, nodeExec{}))
	assert.Equal(t, core.CauseNone, d.Cause, "identical builds diverged: %s", d)
}

// And a real change on a shared line is still attributed to the step that
// changed, as the command it is.
func TestAChangeOnASharedLineNamesItsOwnStep(t *testing.T) {
	t.Parallel()

	before := &ir.Graph{Root: execAt(at(2), "COPY b ./")(execAt(at(2), "COPY a ./")(alpine))}
	after := &ir.Graph{Root: execAt(at(2), "COPY c ./")(execAt(at(2), "COPY a ./")(alpine))}

	d := core.Diverge(buildRec(t, before, nodeExec{}), buildRec(t, after, nodeExec{}))
	require.Equal(t, core.CauseOp, d.Cause, "%s", d)
	assert.Equal(t, "COPY b ./", d.Meta.Description)
}
