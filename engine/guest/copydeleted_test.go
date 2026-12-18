package guest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// layersWith writes each layer's files, oldest first, under dir/layers and
// returns the layer names.
func layersWith(t *testing.T, dir string, layers ...map[string]string) []string {
	t.Helper()

	names := make([]string, len(layers))

	for i, files := range layers {
		names[i] = filepath.Base(t.Name()) + "-" + string(rune('a'+i))

		for rel, body := range files {
			p := filepath.Join(dir, "layers", names[i], rel)
			require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
			require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
		}
	}

	return names
}

// A COPY out of a stage that deleted something copies what the stage holds,
// not every layer it was built from.
//
// **buildkit's own Dockerfile** from f22f6eea:
//
//	FROM alpine AS binfmt-filter
//	COPY --link --from=tonistiigi/binfmt:... / /out/
//	WORKDIR /out/
//	RUN rm buildkit-qemu-loongarch64 buildkit-qemu-mips64 buildkit-qemu-mips64el
//	...
//	COPY --link --from=binfmt-filter /out/ /
//
// The copy replays the source's layers oldest first, and the RUN's layer holds
// the deletion. Replayed, it tried to place a whiteout where the older layer's
// file had just landed and failed `recreate ...: file exists` - every Native
// suite job, because the integration base builds buildkitd.
func TestACopyLeavesOutWhatANewerLayerDeleted(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	layers := layersWith(t, dir,
		map[string]string{"out/keep": "k\n", "out/gone": "g\n"},
		map[string]string{"out/" + whPrefix + "gone": ""},
	)

	root := filepath.Join(dir, "root")
	require.NoError(t, os.MkdirAll(root, 0o750))

	s, h := &Server{LayerDir: dir}, fixedHandle{root: root}

	require.NoError(t, s.copyIn(h, layers, "out/", "/", copyOpts{}))

	assert.FileExists(t, filepath.Join(root, "keep"))
	assert.NoFileExists(t, filepath.Join(root, "gone"), "a file the source deleted arrived")
	assert.NoFileExists(t, filepath.Join(root, whPrefix+"gone"), "the deletion marker arrived as a file")
}

// The deletion is the source's, so it says nothing about the destination: a
// file of that name already there is left alone.
func TestASourcesDeletionDoesNotReachTheDestination(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	layers := layersWith(t, dir,
		map[string]string{"out/gone": "source\n"},
		map[string]string{"out/" + whPrefix + "gone": "", "out/keep": "k\n"},
	)

	root := filepath.Join(dir, "root")
	require.NoError(t, os.MkdirAll(root, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "gone"), []byte("base\n"), 0o600))

	s, h := &Server{LayerDir: dir}, fixedHandle{root: root}

	require.NoError(t, s.copyIn(h, layers, "out/", "/", copyOpts{}))

	b, err := os.ReadFile(filepath.Join(root, "gone"))
	require.NoError(t, err)
	assert.Equal(t, "base\n", string(b), "the destination's own file was replaced or removed")
}

// A directory a newer layer made opaque - `rm -rf out && mkdir out` - holds only
// what that layer and later ones put in it.
func TestACopyHonoursAnOpaqueDirectory(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	layers := layersWith(t, dir,
		map[string]string{"out/sub/old": "o\n", "out/top": "t\n"},
		map[string]string{"out/sub/" + whOpaque: "", "out/sub/new": "n\n"},
	)

	root := filepath.Join(dir, "root")
	require.NoError(t, os.MkdirAll(root, 0o750))

	s, h := &Server{LayerDir: dir}, fixedHandle{root: root}

	require.NoError(t, s.copyIn(h, layers, "out/", "/", copyOpts{}))

	assert.FileExists(t, filepath.Join(root, "top"))
	assert.FileExists(t, filepath.Join(root, "sub", "new"))
	assert.NoFileExists(t, filepath.Join(root, "sub", "old"), "an opaque directory kept the older layer's contents")
	assert.NoFileExists(t, filepath.Join(root, "sub", whOpaque))
}
