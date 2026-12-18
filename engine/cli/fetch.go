package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/EarthBuild/earthbuild/engine/interp"
)

// urlFetcher downloads what a Dockerfile's `ADD <url>` names, under cacheDir.
//
// **Filed by the digest of what arrived**, at `fetches/<sha256>/<name>`, and
// never rewritten. The plan digests the file when it is planned and the step
// copies it later; a directory that a second build could refetch into would let
// the two disagree. Two builds fetching the same bytes rename onto the same
// path, which is harmless because the bytes are the same.
//
// A checksum names the bytes before they arrive, so a pinned fetch already on
// disk is served from it. An unpinned one goes to the network every time, for
// the reason an unpinned GIT CLONE does: "whatever that URL serves now" cannot
// be answered from what it served last week.
func urlFetcher(ctx context.Context, cacheDir string) interp.Fetch {
	root := filepath.Join(cacheDir, "fetches")

	return func(url, name, checksum string) (string, error) {
		// The name comes from the URL, and joins a path under the cache.
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			return "", fmt.Errorf("fetch %s: %q is not a file name", url, name)
		}

		var want string

		if checksum != "" {
			hexSum, ok := strings.CutPrefix(checksum, "sha256:")
			raw, hexErr := hex.DecodeString(hexSum)
			if !ok || hexErr != nil || len(raw) != sha256.Size {
				return "", fmt.Errorf("--checksum=%s: expected sha256:<64 hex digits>, the only form docker accepts", checksum)
			}

			// Re-encoded, so the path it names is lower-case hex and nothing else.
			want = hex.EncodeToString(raw)

			_, err := os.Stat(filepath.Join(root, want, name))
			if err == nil {
				return filepath.Join(root, want), nil
			}
		}

		err := os.MkdirAll(root, 0o700)
		if err != nil {
			return "", fmt.Errorf("prepare %s: %w", root, err)
		}

		tmp, got, modified, err := download(ctx, url, root)
		if err != nil {
			return "", err
		}

		defer os.Remove(tmp) //nolint:errcheck // gone already when the rename succeeded

		if want != "" && got != want {
			return "", fmt.Errorf("downloaded sha256:%s, and --checksum wants sha256:%s"+
				"\n  the file at that URL has changed, or the checksum is wrong", got, want)
		}

		dir := filepath.Join(root, got)

		err = os.MkdirAll(dir, 0o700)
		if err != nil {
			return "", fmt.Errorf("prepare %s: %w", dir, err)
		}

		// docker gives a fetched file the server's Last-Modified. The key does
		// not read it (a context is keyed on content), the image does.
		if !modified.IsZero() {
			_ = os.Chtimes(tmp, modified, modified)
		}

		err = os.Rename(tmp, filepath.Join(dir, name))
		if err != nil {
			return "", fmt.Errorf("file the download of %s: %w", url, err)
		}

		return dir, nil
	}
}

// download writes url's body to a new file under dir and returns its path, the
// hex sha256 of what was written, and the server's Last-Modified (zero if none).
func download(ctx context.Context, url, dir string) (path, sum string, modified time.Time, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", "", time.Time{}, fmt.Errorf("fetch %s: %w", url, err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", time.Time{}, fmt.Errorf("fetch %s: %w", url, err)
	}
	defer resp.Body.Close() //nolint:errcheck // read to the end or abandoned

	if resp.StatusCode/100 != 2 {
		return "", "", time.Time{}, fmt.Errorf("fetch %s: the server answered %s", url, resp.Status)
	}

	f, err := os.CreateTemp(dir, "fetch-*")
	if err != nil {
		return "", "", time.Time{}, fmt.Errorf("fetch %s: %w", url, err)
	}

	h := sha256.New()

	_, copyErr := io.Copy(io.MultiWriter(f, h), resp.Body)

	err = errors.Join(copyErr, f.Close())
	if err != nil {
		_ = os.Remove(f.Name())

		return "", "", time.Time{}, fmt.Errorf("fetch %s: %w", url, err)
	}

	// CreateTemp makes the file 0600 already, which is what docker writes.
	modified, _ = http.ParseTime(resp.Header.Get("Last-Modified"))

	return f.Name(), hex.EncodeToString(h.Sum(nil)), modified, nil
}
