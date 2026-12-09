package image

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// The configuration of an image named by digest, kept between builds.
//
// **Only a digest, for the reason the manifest memo gives** (manifestcache.go):
// the bytes behind one cannot change, so a kept answer is the same answer. Kept
// on disk rather than in the process because the cost it removes is per build:
// planning a Dockerfile stage reads its base image's ENV and WORKDIR, and that
// was a token, a manifest and a blob per image on every rebuild - 1.43s of a
// 2.66s no-change build, and the whole build once Docker Hub started answering
// 429.
//
// Keyed by digest *and* platform: an index digest names one configuration per
// platform. What is kept is the checked result, so the architecture check the
// fetch made holds for the key it was filed under.
//
// A missing, unreadable or corrupt entry is a miss, never an error: the cost of
// a bad entry is the fetch it would have saved.

// configPath is where the configuration of ref for platform is kept, or "" if
// it is not to be kept.
func configPath(dir, ref, platform string) string {
	if dir == "" {
		return ""
	}

	r, err := ParseRef(ref)
	if err != nil || !pinned(r.Digest) {
		return ""
	}

	if platform == "" {
		platform = runtime.GOOS + "/" + runtime.GOARCH
	}

	// The repository too: a digest is a digest anywhere, but a configuration
	// read from one repository is not evidence about what another serves.
	sum := sha256.Sum256([]byte(r.Registry + "/" + r.Repository + "@" + r.Digest + "\x00" + platform))

	return filepath.Join(dir, "configs", hex.EncodeToString(sum[:])+".json")
}

func keptConfig(path string) (ocispec.ImageConfig, bool) {
	var cfg ocispec.ImageConfig

	if path == "" {
		return cfg, false
	}

	body, err := os.ReadFile(path) //nolint:gosec // our own cache directory
	if err != nil || json.Unmarshal(body, &cfg) != nil {
		return ocispec.ImageConfig{}, false
	}

	return cfg, true
}

// keepConfig writes through a temporary file, so a concurrent build reads the
// old entry or the new one and never half of either.
func keepConfig(path string, cfg ocispec.ImageConfig) {
	if path == "" {
		return
	}

	body, err := json.Marshal(cfg)
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return
	}

	_, err = tmp.Write(body)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}

	if err != nil || os.Rename(tmp.Name(), path) != nil {
		_ = os.Remove(tmp.Name())
	}
}
