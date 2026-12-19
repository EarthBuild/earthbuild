package guest

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// A store's step seed is made once and kept, private, and differs between
// stores.
//
// A tool that must draw a random value the same way every run - bargo seeds
// const-random-macro with it - keys its cached results by that value. Drawn
// anew in each step, or kept in the step's image, it changed every run and 252
// of midnight-node's actions missed a warm cache. Kept with the store, it lives
// exactly as long as the results keyed by it.
func TestAStoreKeepsOneStepSeed(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	first, err := stepSeed(root)
	if err != nil {
		t.Fatal(err)
	}

	if len(first) != 64 {
		t.Fatalf("the seed is %q; want 64 hex digits", first)
	}

	if _, err := hex.DecodeString(string(first)); err != nil {
		t.Fatalf("the seed is %q, not hex: %v", first, err)
	}

	again, err := stepSeed(root)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(first, again) {
		t.Error("a store gave a second seed, so every result keyed by the first misses")
	}

	info, err := os.Stat(filepath.Join(root, stepSeedFile))
	if err != nil {
		t.Fatal(err)
	}

	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("the kept seed is mode %o; want 600", mode)
	}

	other, err := stepSeed(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Equal(first, other) {
		t.Error("two stores share a seed, so it is no secret")
	}
}
