package exec

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/ir"
)

// An image whose whole stack the guest holds is not fetched again, whether or
// not it declares anything.
//
// The cheap path asked only about layers, so it refused every image with a
// declaration - nearly every image, `alpine` among them - and a warm
// midnight-node build fetched alpine from Docker Hub every time: 1.6s of 3s.
// It now asks about the declaration too. A guest that cannot answer for one
// (older than this) says it does not hold it, and the image is fetched as
// before.
func TestAnImageWhoseWholeStackIsHeldIsNotFetched(t *testing.T) {
	t.Parallel()

	layers := []ir.NodeID{{1}, {2}}
	declares := ir.NodeID{9}

	shared := filepath.Join(t.TempDir(), "imagecache", "alpine")
	rememberImageStack(shared, layers)
	rememberDeclaration(shared, declares)

	holds := func(held ...ir.NodeID) storeHas {
		return func(_ context.Context, ids []ir.NodeID) ([]ir.NodeID, error) {
			var out []ir.NodeID

			for _, id := range ids {
				for _, h := range held {
					if id == h {
						out = append(out, id)
					}
				}
			}

			return out, nil
		}
	}

	got, ok := heldImage(context.Background(), shared, holds(layers[0], layers[1], declares))
	if !ok {
		t.Fatal("a guest holding the layers and the declaration fetched the image again")
	}

	if len(got.Layers) != 2 || got.Declares != declares {
		t.Errorf("held stack %v declaring %v; want %v declaring %v",
			got.Layers, got.Declares, layers, declares)
	}

	if _, ok := heldImage(context.Background(), shared, holds(layers[0], layers[1])); ok {
		t.Error("a guest that holds the layers but not the declaration was trusted," +
			"\n  so a step would stand on an element nobody wrote")
	}

	bare := filepath.Join(t.TempDir(), "imagecache", "scratch")
	rememberImageStack(bare, layers)

	got, ok = heldImage(context.Background(), bare, holds(layers[0], layers[1]))
	if !ok || got.Declares != (ir.NodeID{}) {
		t.Errorf("an image declaring nothing, held whole, was not taken: %v, %v", got, ok)
	}
}
