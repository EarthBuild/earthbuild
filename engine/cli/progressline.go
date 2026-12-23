package cli

import (
	"fmt"
	"hash/fnv"
)

// progressLine is one line of a step's live output, as the reader sees it.
//
// The prefix is not decoration. Steps run concurrently, so their output
// interleaves; unattributed lines are worse than none, because a reader takes
// one step's error for another's and debugs the wrong command.
//
// `RUN --raw-output` is the case where that is precisely wrong: the step is
// writing for a parser rather than a reader, and a GitHub Actions fold marker
// is `::group::` at the start of a line and nothing anywhere else. Prefixing
// one turns a directive into a sentence about a directive (E937). Colour is
// prefix, so a raw line gets none either.
func progressLine(step, line string, raw, colour bool) string {
	if raw {
		return line + "\n"
	}

	prefix := fmt.Sprintf("%-14s", step)
	if colour {
		prefix = stepColour(step) + prefix + sgrReset
	}

	return "  " + prefix + " | " + line + "\n"
}

// prefixColours is earth's prefix palette (`conslogging.availablePrefixColors`)
// as SGR sequences.
//
// Written out rather than taken from `fatih/color`: that package consults its
// process-wide `NoColor`, which is set from whether *this* process's stdout is a
// terminal. The caller has already made that decision and passes it in as
// Options.Color; a second, global one would let the two disagree, and would
// make this function's output depend on how the test binary was run.
var prefixColours = []string{
	"\x1b[34m", "\x1b[35m", "\x1b[36m", "\x1b[33m", "\x1b[92m",
	"\x1b[94m", "\x1b[95m", "\x1b[96m", "\x1b[93m",
}

const sgrReset = "\x1b[0m"

// stepColour is the colour a step's prefix is painted.
//
// **Hashed from the label, not handed out in order of appearance** as earth's
// logger does. Steps here start concurrently, so first-seen order differs from
// run to run; hashing gives one step the same colour every time, which is what
// lets a reader learn it.
func stepColour(step string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(step))

	return prefixColours[h.Sum32()%uint32(len(prefixColours))]
}
