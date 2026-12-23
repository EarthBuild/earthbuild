package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/ir"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An upload a client was told is kept is on disk before it is told.
//
// **Found on a real crash**: a sandbox stopped with uploads in its page cache,
// the next boot found the nodes torn and removed them (Node heals), and buck2,
// which records what the server has and never asks again, sent actions over
// input roots this store no longer had. buck2 does not retry on a missing
// input, so every build failed until its own state was thrown away.
//
// Not parallel: it swaps the package's sync seam.
func TestAnAcceptedUploadIsOnDiskBeforeItIsAcknowledged(t *testing.T) {
	var synced []string

	was := syncFile
	syncFile = func(f *os.File) error {
		synced = append(synced, filepath.Base(filepath.Dir(f.Name()))+"/"+filepath.Base(f.Name()))

		return was(f)
	}

	t.Cleanup(func() { syncFile = was })

	d := DirStore(t.TempDir())
	b := []byte("an input root")
	id := ir.DigestOf(b)

	require.NoError(t, d.AcceptDurably(id, b))

	got, err := d.Node(id)
	require.NoError(t, err)
	assert.Equal(t, b, got)

	require.Len(t, synced, 2, "want the node's bytes and then its directory synced: %v", synced)
	assert.Regexp(t, `^nodes/\.node-`, synced[0], "the bytes are synced before the rename")
	assert.Equal(t, "nodes", filepath.Base(synced[1]), "the rename is synced by its directory")
}

// A node already held is made durable too: the earlier write that put it there
// may not have been.
func TestAnUploadAlreadyHeldIsStillMadeDurable(t *testing.T) {
	var synced int

	was := syncFile
	syncFile = func(f *os.File) error { synced++; return was(f) }

	t.Cleanup(func() { syncFile = was })

	d := DirStore(t.TempDir())
	b := []byte("an input root")
	id := ir.DigestOf(b)

	require.NoError(t, d.Accept(id, b))

	synced = 0

	require.NoError(t, d.AcceptDurably(id, b))
	assert.Equal(t, 2, synced, "a node held but never synced was acknowledged without a sync")
}
