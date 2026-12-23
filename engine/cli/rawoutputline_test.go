package cli

import (
	"strings"
	"testing"
)

// One line of a step's live output, as the reader sees it.
//
// The prefix is not decoration - steps run concurrently, and an unattributed
// line is worse than none, because a reader debugs the wrong command. But a
// step that asked for raw output is writing for a parser rather than a reader,
// and a fold marker that is not at the start of its line is not a fold marker
// (E937).
func TestARawOutputLineCarriesNoPrefix(t *testing.T) {
	t.Parallel()

	if got, want := progressLine("Earthfile:7", "::group::x", true, true), "::group::x\n"; got != want {
		t.Errorf("a raw line is %q, want %q", got, want)
	}

	got := progressLine("Earthfile:7", "plain", false, false)
	if want := "  Earthfile:7    | plain\n"; got != want {
		t.Errorf("an ordinary line is %q, want %q", got, want)
	}
}

// In colour, a step's prefix is painted and its line is not.
//
// Earth gives each target's prefix a colour so a reader can follow one of
// several interleaved steps by eye; this engine printed every prefix plain.
// The colour is picked from the label, so a step keeps its colour across runs
// and a reader learns it.
func TestAColouredLinePaintsOnlyThePrefix(t *testing.T) {
	t.Parallel()

	got := progressLine("Earthfile:7", "plain", false, true)
	if want := "  " + stepColour("Earthfile:7") + "Earthfile:7   \x1b[0m | plain\n"; got != want {
		t.Errorf("a coloured line is %q, want %q", got, want)
	}

	if !strings.HasPrefix(stepColour("Earthfile:7"), "\x1b[") {
		t.Errorf("stepColour gave %q, want an SGR sequence", stepColour("Earthfile:7"))
	}

	if a, b := stepColour("a/Earthfile:3"), stepColour("a/Earthfile:3"); a != b {
		t.Errorf("one step was given two colours: %q and %q", a, b)
	}

	seen := map[string]bool{}
	for _, s := range []string{"Earthfile:1", "Earthfile:2", "Earthfile:3", "Earthfile:4", "Earthfile:5", "Earthfile:6"} {
		seen[stepColour(s)] = true
	}

	if len(seen) < 2 {
		t.Errorf("six steps all got one colour, %v: the palette is not being used", seen)
	}
}
