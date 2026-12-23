package interp_test

import (
	"slices"
	"strings"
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

// **A host step before the FROM gates state in and state out, not the
// container.** What a host step does is opaque - it may write files the
// sandbox reads, or start a service the sandbox talks to - so the sandboxed
// part starts at once, and only what crosses the boundary waits: a COPY
// reading the context, and a SAVE handing a result on. This is the shape of a
// host build packaged into an image (`bazel build` on the host, then `FROM
// alpine`, `COPY ./artifacts`).
func TestAHostStepBeforeAFromGatesTheCopyAndTheSaveNotTheContainer(t *testing.T) {
	t.Parallel()

	p, err := interp.Build(`VERSION 0.8

probe:
    LOCALLY
    RUN mkdir -p out && echo built > out/bin
    FROM alpine:3.22
    RUN echo starting
    COPY out /out
    SAVE ARTIFACT /out
`, "probe", interp.WithPlatform("linux/arm64"))
	require.NoError(t, err)

	var host, run, cp *ir.Node

	for _, n := range p.Graph.Nodes() {
		switch {
		case n.Op.Kind == ir.OpHost:
			host = n
		case n.Op.Kind == ir.OpExec:
			run = n
		case n.Op.Kind == ir.OpFile && len(n.Sources) > 0:
			cp = n
		}
	}

	require.NotNil(t, host, "the host step was dropped from the plan")
	require.NotNil(t, run)
	require.NotNil(t, cp)

	require.Empty(t, run.After, "the container waits for the host step; only state crossing need")
	require.True(t, waitsFor(cp, host), "the COPY can read the context before the host step has written it")
	require.True(t, cp.Sources[0].Op.NoCache && slices.Contains(cp.Sources[0].Inputs, host),
		"the context was digested while planning, before the host step wrote it")
}

// A path leaving the context is refused here as it is anywhere: it is not
// read until the build runs, but where it points is known now.
func TestACopyAfterAHostStepStaysInTheContext(t *testing.T) {
	t.Parallel()

	_, err := interp.Build(`VERSION 0.8

probe:
    LOCALLY
    RUN touch ./marker
    FROM alpine:3.22
    COPY ../secret /
`, "probe", interp.WithPlatform("linux/arm64"))
	require.ErrorContains(t, err, "leaves the build context")
}

// A target that only RUNs after the FROM still runs its host step, and
// finishes after it: nothing else would reach it.
func TestAHostStepBeforeAFromFinishesBeforeTheTarget(t *testing.T) {
	t.Parallel()

	p, err := interp.Build(`VERSION 0.8

probe:
    LOCALLY
    RUN touch ./marker
    FROM alpine:3.22
    RUN echo hi
`, "probe", interp.WithPlatform("linux/arm64"))
	require.NoError(t, err)

	var host *ir.Node

	for _, n := range p.Graph.Nodes() {
		if n.Op.Kind == ir.OpHost {
			host = n
		}
	}

	require.NotNil(t, host, "the host step was dropped from the plan")
	require.True(t, waitsFor(p.Graph.Root, host), "the target finishes before its host step")
}

// A SAVE straight after the FROM hands on the FROM's filesystem: that is what
// waits.
func TestAHostStepBeforeAFromGatesASaveWithNoCopy(t *testing.T) {
	t.Parallel()

	p, err := interp.Build(`VERSION 0.8

probe:
    LOCALLY
    RUN touch ./marker
    FROM alpine:3.22
    RUN echo hi > /hi
    SAVE ARTIFACT /hi
    RUN echo after
`, "probe", interp.WithPlatform("linux/arm64"))
	require.NoError(t, err)

	var host, saved *ir.Node

	for _, n := range p.Graph.Nodes() {
		switch {
		case n.Op.Kind == ir.OpHost:
			host = n
		case n.Op.Kind == ir.OpExec && strings.Contains(strings.Join(n.Op.Args, " "), "/hi"):
			saved = n
		}
	}

	require.NotNil(t, host)
	require.NotNil(t, saved)
	require.True(t, waitsFor(saved, host), "the artifact is handed on before the host step has run")
}

func waitsFor(n, on *ir.Node) bool {
	return slices.ContainsFunc(n.After, func(a *ir.Node) bool { return a.ID() == on.ID() })
}
