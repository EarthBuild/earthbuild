package interp_test

import (
	"strings"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/interp"
	"github.com/EarthBuild/earthbuild/engine/ir"
)

// A Dockerfile's ADD of a git repository, keeping `.git`, is a GIT CLONE.
//
// **This is the buildkit Dockerfile again.** From v0.16 it fetches runc,
// containerd and five more as
//
//	ADD --keep-git-dir=true "https://github.com/opencontainers/runc.git#$RUNC_VERSION" .
//
// and every one was refused as "would fetch it", so `./buildkitd+buildkitd`
// stopped planning and took the integration base - and with it every native
// suite job - down with it.
//
// With `--keep-git-dir=true` the result is exactly what GIT CLONE makes: the
// repository at that ref, `.git` included. The ref is the Dockerfile's own
// `$RUNC_VERSION`, expanded by the stage's ARG like any other word.
func TestADockerfileGitAddIsAClone(t *testing.T) {
	t.Parallel()

	c := &cloner{dir: ctxWith(t, map[string]string{"README.md": "runc\n"})}

	dir := withDockerfile(t, "Dockerfile", `FROM alpine:3.22
ARG RUNC_VERSION=v1.1.14
WORKDIR /src
ADD --keep-git-dir=true "https://github.com/opencontainers/runc.git#$RUNC_VERSION" .
`)

	p, err := interp.Build(versioned+`
main:
    FROM DOCKERFILE .
`, testMain, interp.WithContext(dir), interp.WithGitClone(c.clone))
	if err != nil {
		t.Fatalf("a git ADD keeping .git was refused: %v", err)
	}

	want := [2]string{"https://github.com/opencontainers/runc.git", "v1.1.14"}
	if len(c.calls) != 1 || c.calls[0] != want {
		t.Fatalf("cloned %q, want %q", c.calls, want)
	}

	var copied *ir.Node

	for _, n := range p.Graph.Nodes() {
		if n.Op.Kind == ir.OpFile {
			copied = n
		}
	}

	// `.` under `WORKDIR /src`, in the directory form resolveDest gives it.
	if copied == nil || len(copied.Op.Args) < 2 || copied.Op.Args[1] != "/src/" {
		t.Errorf("the checkout did not land in the WORKDIR:\n%s", describe(p.Graph.Nodes()))
	}
}

// What a git ADD does that GIT CLONE does not is refused by name.
//
// Without `--keep-git-dir=true` docker drops `.git`, and a clone keeps it: a
// build that runs `git describe` would then succeed here and fail under docker,
// or the reverse. A subdirectory fragment, ownership, mode and checksum are each
// something the clone would quietly not do.
func TestADockerfileGitAddIsRefusedWhereItIsNotAClone(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, line, says string
	}{
		{"drops .git", `ADD https://github.com/o/r.git#v1 /r`, "keep-git-dir"},
		{"a subdirectory", `ADD --keep-git-dir=true https://github.com/o/r.git#v1:sub /r`, "sub"},
		{"owned", `ADD --keep-git-dir=true --chown=1:1 https://github.com/o/r.git#v1 /r`, "chown"},
		{"checked", `ADD --keep-git-dir=true --checksum=sha256:00 https://github.com/o/r.git#v1 /r`, "checksum"},
		{"with a file", `ADD --keep-git-dir=true https://github.com/o/r.git#v1 x.txt /r/`, "one"},
		{"not git", `ADD --keep-git-dir=true https://example.test/f.txt /f`, "fetch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c := &cloner{dir: ctxWith(t, map[string]string{"x": "y\n"})}
			dir := withDockerfile(t, "Dockerfile", "FROM alpine:3.22\n"+tc.line+"\n")

			_, err := interp.Build(versioned+`
main:
    FROM DOCKERFILE .
`, testMain, interp.WithContext(dir), interp.WithGitClone(c.clone))
			if err == nil {
				t.Fatalf("%s was planned, and would build something docker does not", tc.line)
			}

			if !strings.Contains(err.Error(), tc.says) {
				t.Errorf("the refusal does not name %q:\n%v", tc.says, err)
			}
		})
	}
}
