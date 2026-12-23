package interp_test

import (
	"slices"
	"sync"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/interp"
)

// Every image a Dockerfile builds on is named before the first is resolved.
//
// The interpreter resolves a stage's base when it reaches the stage, so three
// images cost three round trips one after another. The Earthfile's own FROMs are
// prefetched together, but a Dockerfile behind `FROM DOCKERFILE` was invisible
// to that scan: opentelemetry-demo's product catalog spent 1.43s of a 2.66s
// no-change rebuild on three lookups in a row. Nothing about one depends on
// another.
//
// Only what the selected stage reaches, through FROM and COPY --from: a stage
// the target never builds would spend a lookup, and Docker Hub's quota, on
// nothing. A stage reference is not an image and `scratch` is no image at all.
func TestADockerfilesBaseImagesAreNamedBeforeAnyIsResolved(t *testing.T) {
	t.Parallel()

	dir := withDockerfile(t, "Dockerfile", `ARG V
FROM alpine:3.22 AS a
FROM golang:${V:-1.27} AS b
RUN true
FROM a AS c
FROM busybox:1 AS unused
FROM scratch AS d
COPY --from=b /x /x
COPY --from=c /y /y
COPY --from=debian:13 /z /z
`)

	var (
		mu       sync.Mutex
		resolved int
		named    []string
		early    bool
	)

	_, err := interp.Build(versioned+`
main:
    FROM DOCKERFILE --target d .
`, testMain, interp.WithContext(dir),
		interp.WithImageResolver(func(ref, _ string) (string, error) {
			mu.Lock()
			defer mu.Unlock()

			resolved++

			return ref, nil
		}),
		interp.WithImagePrefetch(func(refs []string, _ string) {
			mu.Lock()
			defer mu.Unlock()

			named = append(named, refs...)
			early = resolved == 0
		}))
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"alpine:3.22", "debian:13", "golang:1.27"}; !slices.Equal(named, want) {
		t.Errorf("prefetched %q, want %q", named, want)
	}

	if !early {
		t.Error("the prefetch came after a base had been resolved, which is the serial walk it exists to avoid")
	}
}

// A Dockerfile's `FROM scratch` asks nobody what scratch declares.
//
// Scratch is no image: it declares nothing and no registry holds it. The
// Earthfile's FROM knew (E468), and a Dockerfile stage still asked for its
// environment - `docker.io/library/scratch:latest`, a token and a manifest
// that 404s, or under Docker Hub's rate limit four 429s and 1.2s of a 2.7s
// no-change rebuild.
func TestADockerfilesScratchStageAsksForNoEnvironment(t *testing.T) {
	t.Parallel()

	dir := withDockerfile(t, "Dockerfile", "FROM alpine:3.22 AS b\nRUN true\nFROM scratch\nCOPY --from=b /x /x\n")

	var (
		mu    sync.Mutex
		asked []string
	)

	_, err := interp.Build(versioned+`
main:
    FROM DOCKERFILE .
`, testMain, interp.WithContext(dir),
		interp.WithImageEnv(func(ref, _ string) (interp.ImageDeclares, error) {
			mu.Lock()
			defer mu.Unlock()

			asked = append(asked, ref)

			return interp.ImageDeclares{}, nil
		}))
	if err != nil {
		t.Fatal(err)
	}

	if slices.Contains(asked, "scratch") {
		t.Errorf("the environment of scratch was asked for (asked: %q); scratch declares nothing", asked)
	}
}
