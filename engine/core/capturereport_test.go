package core_test

import (
	"context"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/core"
	"github.com/EarthBuild/earthbuild/engine/ir"
)

// TestAStepWithNoKeyIsNotCalledNonDeterministic.
//
// A LOCALLY capture is named by what a host step wrote, so its layer differs on
// every build while its key - which cannot describe the host - stays the same.
// That is the definition of non-determinism only for a step that had a key to
// hold it to: `tests/local` printed NON-DETERMINISM for every capture on every
// second build. The step after it, fed the new layer, is where the comparison
// has something true to say.
func TestAStepWithNoKeyIsNotCalledNonDeterministic(t *testing.T) {
	t.Parallel()

	capture := core.StepRecord{Ident: "capture", Node: digest(1), Op: digest(3), Unkeyed: true}
	after := core.StepRecord{Ident: "after", Node: digest(4), Op: digest(5)}

	a := &core.Record{Steps: []core.StepRecord{
		withLayer(capture, digest(10)), withBase(withLayer(after, digest(20)), digest(10)),
	}}
	b := &core.Record{Steps: []core.StepRecord{
		withLayer(capture, digest(11)), withBase(withLayer(after, digest(21)), digest(11)),
	}}

	d := core.Diverge(a, b)
	if d.Cause == core.CauseNonDeterminism {
		t.Fatalf("a step with no key was called non-deterministic: %v", d)
	}

	if d.Cause != core.CauseBase || d.A.Ident != "after" {
		t.Fatalf("got %v at %q, want the step after the capture, over different inputs", d.Cause, d.A.Ident)
	}
}

// TestAnUnkeyedStepFlaggedOnOneSideOnlyStillCounts: a stored record does not
// carry the flag, and the comparison is always a stored one against a fresh one.
func TestAnUnkeyedStepFlaggedOnOneSideOnlyStillCounts(t *testing.T) {
	t.Parallel()

	stored := core.StepRecord{Ident: "capture", Node: digest(1), Op: digest(3)}
	fresh := stored
	fresh.Unkeyed = true

	d := core.Diverge(
		&core.Record{Steps: []core.StepRecord{withLayer(stored, digest(10))}},
		&core.Record{Steps: []core.StepRecord{withLayer(fresh, digest(11))}},
	)
	if d.Cause != core.CauseNone {
		t.Fatalf("got %v, want no divergence", d.Cause)
	}
}

func withBase(s core.StepRecord, b ir.NodeID) core.StepRecord {
	s.Base = b

	return s
}

// TestTheSchedulerSaysWhichStepsHadNoKey: the flag Diverge reads is set by the
// same test that stops the step being looked up or published, and only by it.
func TestTheSchedulerSaysWhichStepsHadNoKey(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		op   ir.Op
		want bool
	}{
		{"keyed", ir.Op{Kind: ir.OpExec, Args: []string{"true"}}, false},
		{"no-cache", ir.Op{Kind: ir.OpExec, Args: []string{"true"}, NoCache: true}, true},
		{"host", ir.Op{Kind: ir.OpHost, Args: []string{"true"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := &core.Scheduler{
				Workers:  []core.Worker{{ID: testLocal, IsInvoker: true}},
				Executor: capturingExec{},
				Cache:    newMemCache(),
				Blobs:    allBlobs{},
				Writer:   testStep,
			}

			_, err := s.Run(context.Background(), &ir.Graph{Root: &ir.Node{Op: tc.op, Meta: ir.Meta{Source: at(2)}}})
			if err != nil {
				t.Fatal(err)
			}

			if got := s.Record.Steps[0].Unkeyed; got != tc.want {
				t.Errorf("Unkeyed = %v, want %v", got, tc.want)
			}
		})
	}
}
