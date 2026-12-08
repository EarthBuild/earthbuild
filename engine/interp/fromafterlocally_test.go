package interp_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/EarthBuild/earthbuild/engine/interp"
	"github.com/EarthBuild/earthbuild/engine/ir"
)

// **A FROM after LOCALLY leaves the host.** The pattern is how an Earthfile
// reads something only the host has - a submodule's git tree hash, `git
// rev-parse` - and builds in a container with it:
//
//	LOCALLY
//	LET HASH = "$(git rev-parse HEAD^{tree})"
//	FROM alpine
//	RUN echo $HASH
//
// The reference runs the LET on the host and the RUN in the container. This
// engine refused the FROM, which stopped midnight-node's `+toolkit-image` and
// `+node-ci-image-single-platform` before they began.
func TestAFromAfterLocallyLeavesTheHost(t *testing.T) {
	t.Parallel()

	p, err := interp.Build(`VERSION 0.8

probe:
    LOCALLY
    LET X = "from the host"
    FROM alpine:3.22
    RUN echo "$X"
`, "probe", interp.WithPlatform("linux/arm64"))
	require.NoError(t, err)

	var ran bool

	for _, n := range p.Graph.Nodes() {
		require.NotEqualf(t, ir.OpHost, n.Op.Kind,
			"a step after the FROM ran on the host: %s", n.Meta.Description)

		if n.Op.Kind == ir.OpExec {
			ran = true

			// A LET is expanded into the command, here as anywhere else.
			require.Equal(t, []string{"/bin/sh", "-c", `echo "from the host"`}, n.Op.Args,
				"the host's value reaches the container")
		}
	}

	require.True(t, ran, "the RUN after FROM was not planned")
}

// A host step before the FROM is still refused: nothing in the plan orders a
// fetched base after it, so the two would race.
func TestAFromAfterAHostStepIsStillRefused(t *testing.T) {
	t.Parallel()

	_, err := interp.Build(`VERSION 0.8

probe:
    LOCALLY
    RUN touch ./marker
    FROM alpine:3.22
    RUN echo hi
`, "probe", interp.WithPlatform("linux/arm64"))
	require.ErrorContains(t, err, "follows a LOCALLY")
}
