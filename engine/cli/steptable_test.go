package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/EarthBuild/earthbuild/engine/core"
	"github.com/EarthBuild/earthbuild/engine/ir"
)

// A context entry the cache served is not listed unless asked for.
//
// A `COPY . .` over a repository makes one context step per top-level entry,
// and every warm build listed each of them as `L1 hit context <name>` - a
// screenful saying "nothing changed" about files nobody asked after. A context
// entry that missed is kept: a changed file is why the build reran, and that is
// the row a reader is looking for.
func TestAServedContextRowIsListedOnlyWhenVerbose(t *testing.T) {
	t.Parallel()

	row := func(k ir.OpKind, o core.Outcome, desc string) core.StepRecord {
		return core.StepRecord{Kind: k, Outcome: o, Meta: ir.Meta{Source: "Earthfile:889", Description: desc}}
	}

	steps := []core.StepRecord{
		row(ir.OpLocal, core.OutcomeL1Hit, "context Cargo.lock"),
		row(ir.OpLocal, core.OutcomeMiss, "context node"),
		row(ir.OpExec, core.OutcomeL1Hit, "RUN cargo build"),
	}

	want := stepRow("Earthfile:889", "miss", "context node") +
		stepRow("Earthfile:889", "L1 hit", "RUN cargo build")
	assert.Equal(t, want, stepTable(steps, false))

	all := stepRow("Earthfile:889", "L1 hit", "context Cargo.lock") + want
	assert.Equal(t, all, stepTable(steps, true), "--verbose lists every step")
}
