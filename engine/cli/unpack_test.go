package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// entry is one member of a test archive.
type entry struct {
	name, body, link string
	typ              byte
	mode             int64
	uid, gid         int
}

// tarOf writes entries as a tar.
func tarOf(t *testing.T, entries ...entry) []byte {
	t.Helper()

	var buf bytes.Buffer

	tw := tar.NewWriter(&buf)

	for _, e := range entries {
		typ, mode := e.typ, e.mode
		if typ == 0 {
			typ = tar.TypeReg
		}

		if mode == 0 {
			mode = 0o644
		}

		require.NoError(t, tw.WriteHeader(&tar.Header{
			Name: e.name, Typeflag: typ, Mode: mode, Size: int64(len(e.body)),
			Linkname: e.link, Uid: e.uid, Gid: e.gid,
		}))
		_, err := io.WriteString(tw, e.body)
		require.NoError(t, err)
	}

	require.NoError(t, tw.Close())

	return buf.Bytes()
}

func gzipped(t *testing.T, b []byte) []byte {
	t.Helper()

	var buf bytes.Buffer

	zw := gzip.NewWriter(&buf)
	_, err := zw.Write(b)
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	return buf.Bytes()
}

func zstded(t *testing.T, b []byte) []byte {
	t.Helper()

	zw, err := zstd.NewWriter(nil)
	require.NoError(t, err)

	return zw.EncodeAll(b, nil)
}

// archiveAt writes b as a file and returns its path.
func archiveAt(t *testing.T, b []byte) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "bundle.tar.gz")
	require.NoError(t, os.WriteFile(p, b, 0o600))

	return p
}

// A compressed tar is unpacked, and the owners of its top-level entries are
// reported: the host cannot grant them, so the copy has to.
func TestAnArchiveIsUnpackedWithItsOwners(t *testing.T) {
	t.Parallel()

	raw := tarOf(t,
		entry{name: "node/", typ: tar.TypeDir, mode: 0o755, uid: 1001, gid: 1001},
		entry{name: "node/bin/", typ: tar.TypeDir, mode: 0o755, uid: 1001, gid: 1001},
		entry{name: "node/bin/node", body: "elf", mode: 0o755, uid: 1001, gid: 1001},
		entry{name: "node/bin/nodejs", typ: tar.TypeSymlink, link: "node", uid: 1001, gid: 1001},
		entry{name: "LICENSE", body: "MIT\n"},
	)

	for name, b := range map[string][]byte{"plain": raw, "gzip": gzipped(t, raw), "zstd": zstded(t, raw)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			u, ok, err := archiveUnpacker(t.TempDir())(archiveAt(t, b))
			require.NoError(t, err)
			require.True(t, ok, "a tar was not recognised as one")

			got, err := os.ReadFile(filepath.Join(u.Dir, "node", "bin", "node"))
			require.NoError(t, err)
			assert.Equal(t, "elf", string(got))

			fi, err := os.Stat(filepath.Join(u.Dir, "node", "bin", "node"))
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o755), fi.Mode().Perm())

			link, err := os.Readlink(filepath.Join(u.Dir, "node", "bin", "nodejs"))
			require.NoError(t, err)
			assert.Equal(t, "node", link)

			assert.Equal(t, map[string]string{"node": "1001:1001"}, u.Owners,
				"root's entries are left out; others carry their owner")
		})
	}
}

// docker decides by reading the file, not by its name: a gzip that holds no
// tar, or a file that is neither, is not an archive and is copied whole.
func TestSomethingNotATarIsNotAnArchive(t *testing.T) {
	t.Parallel()

	for name, b := range map[string][]byte{
		"empty":        nil,
		"text":         []byte("just text\n"),
		"gzip of text": gzipped(t, []byte("just text\n")),
		"an empty tar": tarOf(t),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, ok, err := archiveUnpacker(t.TempDir())(archiveAt(t, b))
			require.NoError(t, err)
			assert.False(t, ok)
		})
	}
}

// One archive is unpacked once: a second build is served the tree the first
// made, which is what lets its copies hit.
func TestAnArchiveIsUnpackedOnce(t *testing.T) {
	t.Parallel()

	cache := t.TempDir()
	p := archiveAt(t, gzipped(t, tarOf(t, entry{name: "a", body: "a", uid: 5, gid: 6})))

	first, ok, err := archiveUnpacker(cache)(p)
	require.NoError(t, err)
	require.True(t, ok)

	second, ok, err := archiveUnpacker(cache)(p)
	require.NoError(t, err)
	require.True(t, ok)

	assert.Equal(t, first, second)
	assert.Equal(t, map[string]string{"a": "5:6"}, second.Owners)
}

// What the copy cannot reproduce is refused, each saying what and why.
func TestAnArchiveThisEngineWouldGetWrongIsRefused(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		b    []byte
		says string
	}{
		{
			name: "xz, which nothing here decodes",
			b:    []byte{0xfd, '7', 'z', 'X', 'Z', 0x00, 0, 0},
			says: "xz",
		},
		{
			name: "an entry that climbs out",
			b:    tarOf(t, entry{name: "../escape", body: "x"}),
			says: "escape",
		},
		{
			name: "two owners under one top-level entry",
			b: tarOf(t,
				entry{name: "app/", typ: tar.TypeDir, mode: 0o755},
				entry{name: "app/data", body: "x", uid: 1001, gid: 1001},
			),
			says: "app",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, _, err := archiveUnpacker(t.TempDir())(archiveAt(t, tc.b))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.says)
		})
	}
}
