package guest

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// stepSeedFile is where a store keeps its step seed, in its root.
const stepSeedFile = "step-seed"

// StepSeedName is the file beside a step's action socket that holds the seed.
const StepSeedName = "seed"

// stepSeed is the store's step seed: 32 random bytes in hex, made once.
//
// **A secret of the store's, handed to a step that asked for actions.** A tool
// that draws a random value at build time and must draw the same one every run
// (bargo seeds const-random-macro with it) keys its results by that value, so
// the value must live as long as the results do: with the store. Not one fixed
// for everybody - ahash keys its hasher from it - and no more secret than the
// store itself, which holds every action keyed by it.
func stepSeed(root string) ([]byte, error) {
	at := filepath.Join(root, stepSeedFile)
	if _, err := os.Stat(at); err == nil {
		return keptSeed(at, 64)
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("draw a step seed: %w", err)
	}

	seed := []byte(hex.EncodeToString(raw))

	// Written whole beside it and linked into place, which fails if a seed is
	// there already: a step starting alongside reads a whole seed or none.
	tmp, err := os.CreateTemp(root, stepSeedFile+".*")
	if err != nil {
		return nil, fmt.Errorf("keep a step seed: %w", err)
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	_, err = tmp.Write(seed)
	if err == nil {
		err = tmp.Sync()
	}

	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		return nil, fmt.Errorf("keep a step seed: %w", err)
	}

	err = os.Link(tmp.Name(), at)
	if errors.Is(err, fs.ErrExist) {
		return keptSeed(at, len(seed))
	}

	if err != nil {
		return nil, fmt.Errorf("keep a step seed: %w", err)
	}

	return seed, nil
}

func keptSeed(at string, want int) ([]byte, error) {
	kept, err := os.ReadFile(at) //nolint:gosec // the store's own root
	if err != nil {
		return nil, fmt.Errorf("read the step seed: %w", err)
	}

	if len(kept) != want {
		return nil, fmt.Errorf("%s holds %d bytes, not a seed of %d"+
			"\n  remove it and one is made again, at the cost of every cached result keyed by it",
			at, len(kept), want)
	}

	return kept, nil
}
