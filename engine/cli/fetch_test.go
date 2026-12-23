package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serve answers every request with body and counts them.
func serve(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()

	var hits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	return srv, &hits
}

func sha(body string) string {
	sum := sha256.Sum256([]byte(body))

	return "sha256:" + hex.EncodeToString(sum[:])
}

// A download lands under the name it was asked for, readable by this user only.
func TestAFetchLandsUnderItsName(t *testing.T) {
	t.Parallel()

	srv, _ := serve(t, http.StatusOK, "a release\n")

	dir, err := urlFetcher(context.Background(), t.TempDir())(srv.URL+"/r/tool", "tool", "")
	require.NoError(t, err)

	got, err := os.ReadFile(filepath.Join(dir, "tool"))
	require.NoError(t, err)
	assert.Equal(t, "a release\n", string(got))

	info, err := os.Stat(filepath.Join(dir, "tool"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

// Bytes that do not match `--checksum` are refused, naming both digests.
func TestAFetchThatMissesItsChecksumIsRefused(t *testing.T) {
	t.Parallel()

	srv, _ := serve(t, http.StatusOK, "tampered\n")
	want := sha("the real thing\n")

	_, err := urlFetcher(context.Background(), t.TempDir())(srv.URL+"/tini", "tini", want)
	require.Error(t, err)
	assert.Contains(t, err.Error(), want)
	assert.Contains(t, err.Error(), sha("tampered\n"))
}

// A checksum names the bytes, so a second fetch of them needs no network; an
// unpinned URL is asked again every time, because "whatever it serves now"
// cannot be answered from what it served before.
func TestOnlyAPinnedFetchIsServedFromTheCache(t *testing.T) {
	t.Parallel()

	srv, hits := serve(t, http.StatusOK, "v1\n")
	fetch := urlFetcher(context.Background(), t.TempDir())

	for range 2 {
		_, err := fetch(srv.URL+"/pinned", "pinned", sha("v1\n"))
		require.NoError(t, err)
	}

	assert.Equal(t, int32(1), hits.Load(), "a pinned fetch went back to the network")

	for range 2 {
		_, err := fetch(srv.URL+"/latest", "latest", "")
		require.NoError(t, err)
	}

	assert.Equal(t, int32(3), hits.Load(), "an unpinned fetch was served from the cache")
}

// A failed request says which status came back, not that a file is missing.
func TestAFetchThatFailsSaysHow(t *testing.T) {
	t.Parallel()

	srv, _ := serve(t, http.StatusNotFound, "gone")

	_, err := urlFetcher(context.Background(), t.TempDir())(srv.URL+"/gone", "gone", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "404")
}

// docker accepts sha256 only; another algorithm, or a digest that is not hex,
// is refused before any request - the digest names a directory.
func TestAChecksumInAnotherAlgorithmIsRefused(t *testing.T) {
	t.Parallel()

	srv, hits := serve(t, http.StatusOK, "x")

	for _, sum := range []string{"md5:00", "sha256:" + strings.Repeat("../", 21) + "x"} {
		_, err := urlFetcher(context.Background(), t.TempDir())(srv.URL+"/x", "x", sum)
		require.Error(t, err, sum)
		assert.Contains(t, err.Error(), "sha256")
	}

	assert.Zero(t, hits.Load())
}

// The name joins a path under the cache, so one that is not a plain file name
// is refused before anything is fetched.
func TestAFetchNameCannotLeaveTheCache(t *testing.T) {
	t.Parallel()

	srv, hits := serve(t, http.StatusOK, "x")
	fetch := urlFetcher(context.Background(), t.TempDir())

	for _, name := range []string{"..", "a/b", ""} {
		_, err := fetch(srv.URL+"/x", name, "")
		require.Error(t, err, name)
	}

	assert.Zero(t, hits.Load())
}
