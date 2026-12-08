package interp_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/EarthBuild/earthbuild/engine/interp"
	"github.com/EarthBuild/earthbuild/engine/ir"
)

// **A WITH DOCKER block in a LOCALLY target talks to this machine's daemon.**
//
// The block's generated steps - the pull, the load, the container bookkeeping -
// were planned as sandboxed steps whatever the target, and a LOCALLY target has
// no base: they ran in the sandbox on an empty filesystem and the build died at
// its first one with `exec /bin/sh: no such file or directory`
// (`tests/local/with-docker-compose-local-reg`). The reference runs the whole
// block on the host against the host's docker, and so does this.
func TestAWithDockerBlockInALocallyTargetRunsOnTheHost(t *testing.T) {
	t.Parallel()

	p, err := interp.Build(`VERSION 0.8

img:
    FROM alpine:3.22
    RUN echo hi > /hi
    SAVE IMAGE img:latest

probe:
    LOCALLY
    WITH DOCKER --pull alpine:3.22 --load img:latest=+img --compose compose.yml --service web
        RUN docker compose up --exit-code-from fetch fetch
    END
`, "probe", interp.WithPlatform("linux/arm64"))
	require.NoError(t, err)

	var (
		pulled, loaded bool
		body           string
	)

	for _, n := range p.Graph.Nodes() {
		desc := n.Meta.Description

		// Nothing the block planned may land in the sandbox. The loaded
		// target's own steps do, and none of them asks for a daemon.
		require.Falsef(t, n.Op.Kind == ir.OpExec && n.Op.Docker,
			"a step of a LOCALLY block was planned in the sandbox: %s %q", desc, n.Op.Args)

		if n.Op.Kind != ir.OpHost {
			continue
		}

		joined := strings.Join(n.Op.Args, " ")

		// **This machine's containers are not the block's to remove.** The
		// sandbox's daemon is the engine's own; this one is the user's, and a
		// container another program started between the two lists would go.
		require.NotContainsf(t, joined, "docker rm", "%s", desc)

		switch {
		case strings.Contains(joined, "docker pull alpine:3.22"):
			pulled = true
		case len(n.Sources) == 1 && n.Op.Docker:
			loaded = true

			require.Equal(t, []string{"img:latest"}, n.Op.Args, "the name the image is loaded under")
			require.NotNil(t, n.Op.Image, "what the image declares about running travels with it")
		case strings.Contains(joined, "--exit-code-from"):
			body = joined

			// **Compose names the project, as it would for anybody here.** The
			// sandbox's `default` is safe because each block has a daemon of
			// its own; this machine has one, and two LOCALLY blocks under one
			// name tear down each other's network (`tests/local+all`).
			require.NotContains(t, n.Op.Env, "COMPOSE_PROJECT_NAME",
				"a project name fixed by the engine collides on a shared daemon")
		}
	}

	require.True(t, pulled, "no host step pulls the image")
	require.True(t, loaded, "no host step loads +img into this machine's daemon")

	// The services come up around the body, as they do in the sandbox.
	require.Contains(t, body, "compose.yml", "the body does not bring the block's services up")
	require.Contains(t, body, "web")
}
