package cli

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"

	"github.com/EarthBuild/earthbuild/engine/image"
	"github.com/EarthBuild/earthbuild/engine/interp"
)

// errXZ is an archive compressed with xz, which docker unpacks and nothing
// this binary links can decode.
var errXZ = errors.New("it is compressed with xz, which this engine cannot decode" +
	"\n  recompress it with gzip or zstd, or COPY it and unpack it in a RUN")

// archiveUnpacker extracts what a Dockerfile's ADD of a local archive names,
// under cacheDir.
//
// **Filed by the digest of the archive**, at `unpacked/<sha256>/tree`, and
// never rewritten, for urlFetcher's reason: the plan digests the tree when it
// is planned and the step copies it later. The owners the archive declares sit
// beside it in `owners.json`, because the disk cannot hold them - an
// unprivileged unpack cannot chown.
//
// Whether a file is an archive is docker's test: it decompresses as gzip,
// bzip2, xz or zstd, or not at all, and a tar header reads from what comes
// out. Anything else is not an archive and is copied whole.
func archiveUnpacker(cacheDir string) interp.Unpack {
	root := filepath.Join(cacheDir, "unpacked")

	return func(archive string) (interp.Unpacked, bool, error) {
		f, err := os.Open(archive) //nolint:gosec // a path the plan resolved inside the context
		if err != nil {
			return interp.Unpacked{}, false, err
		}
		defer f.Close() //nolint:errcheck // read only

		isTar, err := readsAsTar(f)
		if !isTar || err != nil {
			return interp.Unpacked{}, false, err
		}

		_, err = f.Seek(0, io.SeekStart)
		if err != nil {
			return interp.Unpacked{}, false, err
		}

		h := sha256.New()

		_, err = io.Copy(h, f)
		if err != nil {
			return interp.Unpacked{}, false, fmt.Errorf("read %s: %w", archive, err)
		}

		dir := filepath.Join(root, hex.EncodeToString(h.Sum(nil)))

		u, err := unpackedAt(dir)
		if err == nil {
			return u, true, nil
		}

		err = os.MkdirAll(root, 0o700)
		if err != nil {
			return interp.Unpacked{}, false, fmt.Errorf("prepare %s: %w", root, err)
		}

		tmp, err := os.MkdirTemp(root, "unpack-*")
		if err != nil {
			return interp.Unpacked{}, false, fmt.Errorf("prepare %s: %w", root, err)
		}

		defer image.RemoveAll(tmp) //nolint:errcheck // gone already when the rename succeeded

		err = unpackInto(f, tmp)
		if err != nil {
			return interp.Unpacked{}, false, err
		}

		// Two builds unpacking one archive rename onto the same path, and the
		// loser's copy is removed by the deferred RemoveAll: the bytes are the
		// same, so either tree is the answer.
		err = os.Rename(tmp, dir)
		if err != nil {
			if u, existing := unpackedAt(dir); existing == nil {
				return u, true, nil
			}

			return interp.Unpacked{}, false, fmt.Errorf("file the unpack of %s: %w", archive, err)
		}

		u, err = unpackedAt(dir)

		return u, err == nil, err
	}
}

// readsAsTar is docker's test for an archive: a tar header reads from the
// file, decompressed if it is compressed. An empty tar has no header and is
// not one.
func readsAsTar(f *os.File) (bool, error) {
	r, err := decompressed(f)
	if errors.Is(err, errXZ) {
		return false, err
	}

	if err != nil {
		return false, nil //nolint:nilerr // a corrupt stream is not an archive, as docker reads it
	}

	_, err = tar.NewReader(r).Next()

	return err == nil, nil
}

// unpackInto extracts f into tmp/tree and records the owners of its top-level
// entries in tmp/owners.json.
func unpackInto(f *os.File, tmp string) error {
	_, err := f.Seek(0, io.SeekStart)
	if err != nil {
		return err
	}

	r, err := decompressed(f)
	if err != nil {
		return err
	}

	// The unpacker built for image layers, because an archive from the context
	// is as untrusted as one from a registry: it refuses entries that leave the
	// root or write through a planted link, and records the owners it cannot
	// grant.
	//
	// The tree is made first: the unpacker resolves its root's symlinks to
	// compare paths against it, which a root that does not exist yet defeats -
	// and on macOS the cache lives under /var, itself a link.
	tree := filepath.Join(tmp, "tree")

	err = os.Mkdir(tree, 0o700)
	if err != nil {
		return err
	}

	got, err := image.UnpackApartUnhashed(r, tree)
	if err != nil {
		return err
	}

	owners, err := topOwners(got.Owners)
	if err != nil {
		return err
	}

	b, err := json.Marshal(owners, json.Deterministic(true))
	if err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(tmp, "owners.json"), b, 0o600)
}

// topOwners folds the owner of every path into one per top-level entry,
// leaving out root's.
//
// **One per entry, because a copy gives one.** The step that places an entry
// can `--chown` it to a single owner; an entry holding two is refused rather
// than handed wholly to either. A directory the archive never named is root's,
// as docker creates it, so `app/data` owned by 1001 without an `app/` entry is
// two owners as well.
func topOwners(all map[string]image.Owner) (map[string]string, error) {
	first := map[string]string{}
	owners := map[string]string{}

	for p, o := range all {
		top, _, _ := strings.Cut(p, "/")
		if top == "." {
			continue
		}

		who := fmt.Sprintf("%d:%d", o.UID, o.GID)

		was, seen := first[top]
		switch {
		case !seen:
			first[top] = who
		case was != who:
			return nil, fmt.Errorf("%s holds entries owned by %s and by %s, and this engine copies"+
				" each top-level entry with one owner"+
				"\n  COPY it and unpack it in a RUN, which keeps every owner", top, was, who)
		}

		if who != "0:0" {
			owners[top] = who
		}
	}

	return owners, nil
}

// unpackedAt reads an unpack already filed at dir.
func unpackedAt(dir string) (interp.Unpacked, error) {
	b, err := os.ReadFile(filepath.Join(dir, "owners.json")) //nolint:gosec // under the cache
	if err != nil {
		return interp.Unpacked{}, err
	}

	var owners map[string]string

	err = json.Unmarshal(b, &owners)
	if err != nil {
		return interp.Unpacked{}, fmt.Errorf("read %s: %w", dir, err)
	}

	return interp.Unpacked{Dir: filepath.Join(dir, "tree"), Owners: owners}, nil
}

// decompressed reads f through whichever decompressor its first bytes name.
func decompressed(f io.Reader) (io.Reader, error) {
	br := bufio.NewReader(f)

	magic, _ := br.Peek(6) // shorter than 6 is no compressed stream

	switch {
	case bytes.HasPrefix(magic, []byte{0x1f, 0x8b}):
		return gzip.NewReader(br)
	case bytes.HasPrefix(magic, []byte("BZh")):
		return bzip2.NewReader(br), nil
	case bytes.HasPrefix(magic, []byte{0xfd, '7', 'z', 'X', 'Z', 0x00}):
		return nil, errXZ
	case bytes.HasPrefix(magic, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		d, err := zstd.NewReader(br)
		if err != nil {
			return nil, err
		}

		return d.IOReadCloser(), nil
	default:
		return br, nil
	}
}
