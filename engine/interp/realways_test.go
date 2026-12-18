package interp_test

import (
	"testing"

	"github.com/EarthBuild/earthbuild/engine/interp"
	"github.com/EarthBuild/earthbuild/engine/ir"
)

// EARTH_RE=always gives every RUN the service a WITH RE block would.
//
// **The same mark, not a second mechanism.** A step marked this way is the step
// WITH RE would have made, so it keys and runs identically: an Earthfile that
// wraps its RUN in WITH RE and one that relies on the setting share entries.
func TestActionsAlwaysMarksEveryRun(t *testing.T) {
	t.Parallel()

	g, err := interp.Build(`
VERSION 0.8
build:
    FROM alpine
    RUN echo one
    RUN echo two
`, "build", interp.WithActionsAlways(true))
	if err != nil {
		t.Fatal(err)
	}

	runs := 0

	for _, n := range g.Graph.Nodes() {
		if n.Op.Kind != ir.OpExec {
			continue
		}

		runs++

		if !n.Op.Actions {
			t.Errorf("%q was not given an action service", n.Op.Args)
		}
	}

	if runs != 2 {
		t.Fatalf("found %d RUNs, and the target has two", runs)
	}
}

// With the setting on, a bare RUN is the step WITH RE makes: one key, not two.
func TestActionsAlwaysKeysLikeWithRE(t *testing.T) {
	t.Parallel()

	bare, err := interp.Build(`
VERSION 0.8
build:
    FROM alpine
    RUN echo hi
`, "build", interp.WithActionsAlways(true))
	if err != nil {
		t.Fatal(err)
	}

	wrapped, err := interp.Build(`
VERSION 0.8
build:
    FROM alpine
    WITH RE
        RUN echo hi
    END
`, "build")
	if err != nil {
		t.Fatal(err)
	}

	if execID(t, bare) != execID(t, wrapped) {
		t.Error("a RUN under EARTH_RE=always and the same RUN in WITH RE keyed differently")
	}
}

// execID is the identity of the one exec step a plan holds.
func execID(t *testing.T, p *interp.Plan) ir.NodeID {
	t.Helper()

	for _, n := range p.Graph.Nodes() {
		if n.Op.Kind == ir.OpExec {
			return n.ID()
		}
	}

	t.Fatal("the plan holds no exec step")

	return ir.NodeID{}
}
