package image_test

import (
	"context"
	"slices"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/image"
)

// A digest's configuration is read from disk on the next build, asking nobody.
//
// A Dockerfile stage starts in its base image's ENV and WORKDIR, so planning
// one reads the image's configuration - a token, a manifest and a blob, one
// image after another, on every build. On a rebuild with nothing changed that
// was 1.43s of a 2.66s build against Kiri Forge's 75ms, and the 11th rebuild
// in a row failed outright: Docker Hub answered 429, and a build whose every
// step was cached could not start.
//
// The bytes behind a digest cannot change, so the answer kept for one is the
// same answer. The registry here refuses everything on the second read.
func TestADigestsConfigurationIsReadWithoutTheRegistry(t *testing.T) {
	t.Parallel()

	reg := &fakeRegistry{
		layers: [][]byte{gzipTar(t, "f", "one")}, auth: true,
		config: []byte(`{"config":{"Env":["GOPATH=/go"],"WorkingDir":"/go"}}`),
	}
	host := reg.start(t)
	dir := t.TempDir()

	pinned, err := image.Resolve(context.Background(), host+"/library/test:1", image.Options{Plain: true})
	if err != nil {
		t.Fatal(err)
	}

	opt := image.Options{Plain: true, Configs: dir}

	first, err := image.Config(context.Background(), pinned, opt)
	if err != nil {
		t.Fatal(err)
	}

	reg.counts.Lock()
	reg.refuse = true
	reg.counts.Unlock()

	again, err := image.Config(context.Background(), pinned, opt)
	if err != nil {
		t.Fatalf("a digest whose configuration was read before needed the registry again: %v", err)
	}

	if !slices.Equal(again.Env, first.Env) || again.WorkingDir != first.WorkingDir {
		t.Errorf("remembered %+v, read %+v", again, first)
	}
}

// A tag is asked about every time, remembered or not: what it names can move.
func TestATagsConfigurationIsNotRemembered(t *testing.T) {
	t.Parallel()

	reg := &fakeRegistry{layers: [][]byte{gzipTar(t, "f", "one")}, auth: true}
	host := reg.start(t)
	opt := image.Options{Plain: true, Configs: t.TempDir()}
	tag := host + "/library/test:1"

	_, err := image.Config(context.Background(), tag, opt)
	if err != nil {
		t.Fatal(err)
	}

	reg.counts.Lock()
	reg.refuse = true
	reg.counts.Unlock()

	_, err = image.Config(context.Background(), tag, opt)
	if err == nil {
		t.Error("a tag's configuration was answered without the registry, which may have moved it")
	}
}
