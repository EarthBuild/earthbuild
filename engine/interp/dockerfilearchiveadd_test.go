package interp_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/EarthBuild/earthbuild/engine/interp"
	"github.com/EarthBuild/earthbuild/engine/ir"
)

// unpacker stands in for the host's extraction: it records which archives it
// was asked about and answers with a fixed tree, or says the file is no
// archive.
type unpacker struct {
	t      *testing.T
	calls  []string
	tree   map[string]string
	owners map[string]string
	notTar bool
}

func (u *unpacker) unpack(archive string) (interp.Unpacked, bool, error) {
	u.calls = append(u.calls, archive)

	if u.notTar {
		return interp.Unpacked{}, false, nil
	}

	return interp.Unpacked{Dir: ctxWith(u.t, u.tree), Owners: u.owners}, true, nil
}

// planArchiveAdd plans a Dockerfile holding lines, with bundle.tar.gz in its
// context, and returns the copies it made.
func planArchiveAdd(t *testing.T, u *unpacker, lines string) ([]*ir.Node, string, error) {
	t.Helper()

	dir := withDockerfile(t, "Dockerfile", "FROM alpine:3.22\n"+lines)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bundle.tar.gz"), []byte("archive"), 0o600))

	opts := []interp.Option{interp.WithContext(dir)}
	if u != nil {
		opts = append(opts, interp.WithUnpack(u.unpack))
	}

	p, err := interp.Build(versioned+`
main:
    FROM DOCKERFILE .
`, testMain, opts...)
	if err != nil {
		return nil, dir, err
	}

	var copies []*ir.Node

	for _, n := range p.Graph.Nodes() {
		if n.Op.Kind == ir.OpFile {
			copies = append(copies, n)
		}
	}

	return copies, dir, nil
}

// A Dockerfile's ADD of a local archive puts what the archive holds into the
// destination, as docker does.
//
// It was refused, because translating it to COPY "succeeds" with the archive
// where its contents were meant to be. Unpacked at planning, each top-level
// entry is copied in as a context file is and keyed on its own content, and
// each keeps the owner the archive gave it: docker's ADD keeps the archive's
// uid and gid, and a copy from the host would otherwise hand every file to
// root.
func TestALocalArchiveAddCopiesWhatItHolds(t *testing.T) {
	t.Parallel()

	u := &unpacker{
		t:      t,
		tree:   map[string]string{"bin/tool": "#!/bin/sh\n", "README": "hi\n"},
		owners: map[string]string{"bin": "1001:1001"},
	}

	copies, dir, err := planArchiveAdd(t, u, "WORKDIR /opt\nADD bundle.tar.gz ./\n")
	require.NoError(t, err, "an ADD of a local archive was refused")

	root, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Join(root, "bundle.tar.gz")}, u.calls)

	require.Len(t, copies, 2, describe(copies))

	// In name order, so the chain is the same every time.
	assert.Equal(t, []string{"README", "/opt/README"}, copies[0].Op.Args[:2])
	assert.Empty(t, copies[0].Op.Chown, "an entry the archive gives root got an owner")
	assert.Equal(t, []string{"bin", "/opt/bin"}, copies[1].Op.Args[:2])
	assert.Equal(t, "1001:1001", copies[1].Op.Chown, "the archive's owner was dropped")

	for _, c := range copies {
		require.Len(t, c.Sources, 1)
		assert.Equal(t, ir.OpLocal, c.Sources[0].Op.Kind)
		assert.NotEmpty(t, c.Sources[0].Op.Content, "the unpacked entry is not in the key")
	}
}

// `--chown` names the owner outright, over whatever the archive says.
func TestALocalArchiveAddTakesChownOverTheArchive(t *testing.T) {
	t.Parallel()

	u := &unpacker{t: t, tree: map[string]string{"bin/tool": "x"}, owners: map[string]string{"bin": "1001:1001"}}

	copies, _, err := planArchiveAdd(t, u, "ADD --chown=7:8 bundle.tar.gz /opt/\n")
	require.NoError(t, err)
	require.Len(t, copies, 1)
	assert.Equal(t, "7:8", copies[0].Op.Chown)
}

// A file beside the archive, and one named like an archive that is not one,
// are copies and keep `--chown`: it is the ADD's, not the archive's.
func TestAnArchiveAddsChownReachesItsPlainFiles(t *testing.T) {
	t.Parallel()

	u := &unpacker{t: t, notTar: true}

	dir := withDockerfile(t, "Dockerfile", "FROM alpine:3.22\nADD --chown=7:8 bundle.tar.gz notes.txt /opt/\n")
	for _, f := range []string{"bundle.tar.gz", "notes.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600))
	}

	p, err := interp.Build(versioned+`
main:
    FROM DOCKERFILE .
`, testMain, interp.WithContext(dir), interp.WithUnpack(u.unpack))
	require.NoError(t, err)

	var owners []string

	for _, n := range p.Graph.Nodes() {
		if n.Op.Kind == ir.OpFile {
			owners = append(owners, n.Op.Chown)
		}
	}

	assert.Equal(t, []string{"7:8", "7:8"}, owners)
}

// A file named like an archive that is not one is copied whole, which is what
// docker does with it: it decides by reading the file, and so does this.
func TestALocalAddOfSomethingNotAnArchiveIsACopy(t *testing.T) {
	t.Parallel()

	u := &unpacker{t: t, notTar: true}

	copies, _, err := planArchiveAdd(t, u, "ADD bundle.tar.gz /opt/\n")
	require.NoError(t, err)
	require.Len(t, copies, 1, describe(copies))
	require.Len(t, copies[0].Sources, 1)
	assert.Equal(t, []string{"bundle.tar.gz"}, copies[0].Sources[0].Op.Args)
}

// What this engine would get wrong is refused by name.
func TestALocalArchiveAddRefusesWhatItCannotHonour(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, line, says string
		noUnpacker       bool
	}{
		{name: "a pattern", line: "ADD *.tar.gz /opt/", says: "name the archive"},
		{name: "--chmod", line: "ADD --chmod=755 bundle.tar.gz /opt/", says: "--chmod"},
		{name: "--exclude", line: "ADD --exclude=x bundle.tar.gz /opt/", says: "--exclude"},
		{name: "--checksum", line: "ADD --checksum=sha256:abc bundle.tar.gz /opt/", says: "--checksum"},
		{name: "no unpacker", line: "ADD bundle.tar.gz /opt/", says: "unpack", noUnpacker: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			u := &unpacker{t: t, tree: map[string]string{"a": "a"}}
			if tc.noUnpacker {
				u = nil
			}

			_, _, err := planArchiveAdd(t, u, tc.line+"\n")
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.says)
		})
	}
}
