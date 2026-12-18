package interp_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/EarthBuild/earthbuild/engine/interp"
	"github.com/EarthBuild/earthbuild/engine/ir"
)

// urlFetcher stands in for the network: it records what was asked for and serves
// body under the name the interpreter chose.
type urlFetcher struct {
	calls [][3]string // url, name, checksum
	body  string
	t     *testing.T
}

func (f *urlFetcher) fetch(url, name, checksum string) (string, error) {
	f.calls = append(f.calls, [3]string{url, name, checksum})

	dir := f.t.TempDir()

	return dir, os.WriteFile(filepath.Join(dir, name), []byte(f.body), 0o600)
}

// planURLAdd plans a Dockerfile holding the given lines and returns the copy
// steps it made, in order.
func planURLAdd(t *testing.T, f *urlFetcher, lines string) ([]*ir.Node, error) {
	t.Helper()

	dir := withDockerfile(t, "Dockerfile", "FROM alpine:3.22\n"+lines)

	p, err := interp.Build(versioned+`
main:
    FROM DOCKERFILE .
`, testMain, interp.WithContext(dir), interp.WithFetch(f.fetch))
	if err != nil {
		return nil, err
	}

	var copies []*ir.Node

	for _, n := range p.Graph.Nodes() {
		if n.Op.Kind == ir.OpFile {
			copies = append(copies, n)
		}
	}

	return copies, nil
}

// A Dockerfile's `ADD <url>` fetches the file, as docker does.
//
// It was refused as "would fetch it, which this engine does not do" - and so
// was every Dockerfile that installs a release binary that way, which is most
// that install one at all. The refusal's reason was that a fetch is an input
// no key describes; keyed on the bytes that arrived, it is one that does.
//
// The URL is expanded by the stage's ARGs like any other word, the file keeps
// the name the URL gives it, and it is not unpacked: docker extracts a local
// archive and never a remote one.
func TestADockerfileURLAddFetchesTheFile(t *testing.T) {
	t.Parallel()

	f := &urlFetcher{t: t, body: "a release\n"}

	copies, err := planURLAdd(t, f, `ARG V=1.2.3
WORKDIR /opt
ADD https://example.test/releases/$V/tool.tar.gz ./
`)
	require.NoError(t, err, "an ADD of a URL was refused")

	require.Len(t, f.calls, 1)
	assert.Equal(t, [3]string{"https://example.test/releases/1.2.3/tool.tar.gz", "tool.tar.gz", ""}, f.calls[0])

	require.Len(t, copies, 1)

	add := copies[0]
	assert.Equal(t, []string{"tool.tar.gz", "/opt/"}, add.Op.Args[:2])
	// docker writes a fetched file 0600 unless told otherwise.
	assert.Equal(t, "0600", add.Op.Chmod)

	require.Len(t, add.Sources, 1)
	assert.Equal(t, ir.OpLocal, add.Sources[0].Op.Kind)
	assert.NotEmpty(t, add.Sources[0].Op.Content, "the fetched bytes are not in the key")
}

// What arrived decides the key, not the URL that was asked for.
//
// "latest" URLs move. Keyed on the URL, a build would hit the entry made from
// last month's bytes and ship them; keyed on the bytes, it rebuilds exactly
// when they changed.
func TestAURLAddIsKeyedOnTheBytesThatArrived(t *testing.T) {
	t.Parallel()

	content := func(body string) ir.NodeID {
		copies, err := planURLAdd(t, &urlFetcher{t: t, body: body}, "ADD https://example.test/latest/tool /usr/bin/tool\n")
		require.NoError(t, err)
		require.Len(t, copies, 1)

		return copies[0].Sources[0].Op.Content
	}

	assert.NotEqual(t, content("v1\n"), content("v2\n"))
}

// `--checksum` goes to the fetcher, which checks it; `--chmod` and `--chown`
// reach the copy as they would from COPY. A destination with no trailing slash
// names the file.
func TestAURLAddCarriesItsFlags(t *testing.T) {
	t.Parallel()

	f := &urlFetcher{t: t, body: "tini\n"}

	copies, err := planURLAdd(t, f,
		"ADD --checksum=sha256:abc --chmod=755 --chown=1:2 https://example.test/tini /tini\n")
	require.NoError(t, err)

	require.Len(t, f.calls, 1)
	assert.Equal(t, [3]string{"https://example.test/tini", "tini", "sha256:abc"}, f.calls[0])

	require.Len(t, copies, 1)
	assert.Equal(t, "/tini", copies[0].Op.Args[1])
	assert.Equal(t, "755", copies[0].Op.Chmod)
	assert.Equal(t, "1:2", copies[0].Op.Chown)
}

// Several URLs into one directory are several fetches and several copies.
func TestSeveralURLsAddIntoADirectory(t *testing.T) {
	t.Parallel()

	f := &urlFetcher{t: t, body: "x\n"}

	copies, err := planURLAdd(t, f, "ADD https://example.test/a https://example.test/ /d/\n")
	require.NoError(t, err)

	require.Len(t, f.calls, 2)
	assert.Equal(t, "a", f.calls[0][1])
	// A URL whose path names no file gets the name docker gives it.
	assert.Equal(t, "__unnamed__", f.calls[1][1])
	assert.Len(t, copies, 2)
}

// What docker refuses, or what would mean something different here, is
// refused by name.
func TestAURLAddIsRefusedWhereItWouldMislead(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, line, says string
	}{
		{"several into a file", "ADD https://example.test/a https://example.test/b /f", "end with /"},
		{"beside a local file", "ADD https://example.test/a x.txt /d/", "local"},
		{"not http", "ADD ftp://example.test/a /a", "ftp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f := &urlFetcher{t: t, body: "x\n"}

			_, err := planURLAdd(t, f, tc.line+"\n")
			require.Error(t, err, "%s was planned", tc.line)
			assert.Contains(t, err.Error(), tc.says)
			assert.Empty(t, f.calls, "it fetched before refusing")
		})
	}
}

// Planning without a fetcher does not reach the network: the ADD is refused
// as something this caller withheld, the way GIT CLONE is.
func TestAURLAddWithNoFetcherIsWithheld(t *testing.T) {
	t.Parallel()

	dir := withDockerfile(t, "Dockerfile", "FROM alpine:3.22\nADD https://example.test/a /a\n")

	_, err := interp.Build(versioned+`
main:
    FROM DOCKERFILE .
`, testMain, interp.WithContext(dir))
	require.ErrorIs(t, err, interp.ErrNoRunner)
	assert.True(t, strings.Contains(err.Error(), "https://example.test/a"), err.Error())
}

// A failed download names the line that asked for it.
func TestAFailedURLAddSaysWhere(t *testing.T) {
	t.Parallel()

	dir := withDockerfile(t, "Dockerfile", "FROM alpine:3.22\nADD https://example.test/a /a\n")

	_, err := interp.Build(versioned+`
main:
    FROM DOCKERFILE .
`, testMain, interp.WithContext(dir), interp.WithFetch(func(string, string, string) (string, error) {
		return "", assert.AnError
	}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Dockerfile")
	assert.NotContains(t, err.Error(), "()")
}
