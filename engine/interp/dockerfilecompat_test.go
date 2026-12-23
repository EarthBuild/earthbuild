package interp_test

import (
	"strings"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/interp"
	"github.com/EarthBuild/earthbuild/engine/ir"
)

// Dockerfile shapes found refused by the Kiri Forge head-to-head, each in a
// public repository's own Dockerfile. A Dockerfile is not ours to rewrite, so a
// refusal that says "write it differently" is a build that does not work.

// fromDockerfile plans a Dockerfile as `FROM DOCKERFILE .`.
func fromDockerfile(t *testing.T, dockerfile string) (*interp.Plan, error) {
	t.Helper()

	dir := withDockerfile(t, "Dockerfile", dockerfile)

	return interp.Build(versioned+`
main:
    FROM DOCKERFILE .
`, testMain, interp.WithContext(dir))
}

// `ENV A=1 B=2` sets both: nginx-proxy's Dockerfile sets three in one line.
//
// A value reads the environment from *before* the instruction - Docker's rule -
// which for a value naming its own key is the ARG of that name: nginx-proxy's
// `NGINX_PROXY_VERSION=${NGINX_PROXY_VERSION}`.
func TestADockerfileEnvMaySetSeveral(t *testing.T) {
	t.Parallel()

	p, err := fromDockerfile(t, `FROM alpine:3.22
ARG V=7
ENV A=1 B=two V=${V}
RUN echo hello
`)
	if err != nil {
		t.Fatalf("an ENV setting three names was refused: %v", err)
	}

	for _, n := range p.Graph.Nodes() {
		if n.Op.Kind != ir.OpExec {
			continue
		}

		if env := n.Op.Env; env["A"] != "1" || env["B"] != "two" || env["V"] != "7" {
			t.Errorf("the step's environment is %v, want A=1 B=two V=7", env)
		}

		return
	}

	t.Fatal("no RUN in the plan")
}

// `ENV A=1 B=$A` is refused, naming both: Docker gives B the value A had
// *before* the line, and setting them one at a time would give it 1.
func TestADockerfileEnvReadingAnEarlierNameInItsLineIsRefused(t *testing.T) {
	t.Parallel()

	_, err := fromDockerfile(t, "FROM alpine:3.22\nENV A=1 B=x$A\nRUN true\n")
	if err == nil {
		t.Fatal("ENV A=1 B=x$A was planned one name at a time, giving B a value Docker does not")
	}

	if !strings.Contains(err.Error(), "B") || !strings.Contains(err.Error(), "$A") {
		t.Errorf("the refusal does not name B and $A:\n%v", err)
	}
}

// `FROM image:${V:-default}` with V declared and unset is the default:
// docker-elk's `ARG ELASTIC_VERSION` then `FROM …:${ELASTIC_VERSION:-9.5.7}`.
// Left unexpanded it is not an image reference at all.
func TestADockerfileFromTakesAnArgumentsDefault(t *testing.T) {
	t.Parallel()

	p, err := fromDockerfile(t, "ARG V\nFROM alpine:${V:-3.22}\nRUN true\n")
	if err != nil {
		t.Fatal(err)
	}

	for _, n := range p.Graph.Nodes() {
		if n.Op.Kind == ir.OpImage {
			if got := n.Op.Args[0]; got != "alpine:3.22" {
				t.Errorf("the base is %q, want alpine:3.22", got)
			}

			return
		}
	}

	t.Fatalf("no image in the plan:\n%s", describe(p.Graph.Nodes()))
}
