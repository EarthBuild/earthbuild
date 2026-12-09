package exec

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/EarthBuild/earthbuild/engine/core"
	"github.com/EarthBuild/earthbuild/engine/image"
	"github.com/EarthBuild/earthbuild/engine/ir"
)

// hostLoad is `WITH DOCKER --load` in a LOCALLY target: the image goes into this
// machine's daemon.
//
// Written to a file on this machine first, because this machine's daemon reads
// one and the store may be on a device only the sandbox can open. Layers come
// the way `SAVE IMAGE` gets them, from the sandbox where it packs its own and
// off the shared directory where it does not.
func (e *Executor) hostLoad(ctx context.Context, n *ir.Node, stack []ir.NodeID) (core.Result, error) {
	if len(n.Op.Args) != 1 || len(stack) == 0 {
		return core.Result{}, fmt.Errorf(
			"%s: a load names one image and the target that builds it", n.Meta.Source)
	}

	// An exit point like any other: this machine's daemon is somewhere else.
	err := e.RefuseLeakedImage(n.Meta.Source, stack)
	if err != nil {
		return core.Result{}, err
	}

	root := e.sb.StoreDir()

	spec, err := e.imageSpec(n, stack, e.BaseDeclarationVia(ctx, root, stack))
	if err != nil {
		return core.Result{}, err
	}

	spec.Layers, err = e.hostLayers(ctx, root, stack)
	if err != nil {
		return core.Result{}, fmt.Errorf("load %s (%s): %w", n.Op.Args[0], n.Meta.Source, err)
	}

	tmp, err := os.MkdirTemp("", "earthbuild-locally-load-*")
	if err != nil {
		return core.Result{}, fmt.Errorf("load %s (%s): %w", n.Op.Args[0], n.Meta.Source, err)
	}

	defer func() { _ = os.RemoveAll(tmp) }()

	at := filepath.Join(tmp, "image")

	err = image.WriteArchive(at, spec)
	if err != nil {
		return core.Result{}, fmt.Errorf("load %s (%s): %w", n.Op.Args[0], n.Meta.Source, err)
	}

	// The load itself is an ordinary host step, so its output, its exit and
	// its environment are a host step's.
	return e.hostRun(ctx, n, []string{"docker", "load", "-i", at + ".tar"})
}

// hostLayers is the trees of a stack, as this process can read them.
func (e *Executor) hostLayers(ctx context.Context, root string, stack []ir.NodeID) ([]image.LayerSource, error) {
	packer, ok := e.sb.(LayerPacker)
	if !ok {
		return layerSources(root, stack)
	}

	// A stack holds declarations as well as trees, and the packer packs trees.
	// Only the sandbox can say which is which when it alone holds the store.
	reader, _ := e.sb.(DeclarationReader)
	out := make([]image.LayerSource, 0, len(stack))

	for _, id := range stack {
		if reader != nil {
			_, declares, err := reader.ReadDeclaration(ctx, id)
			if err != nil {
				return nil, fmt.Errorf("ask whether %s is a declaration: %w", id, err)
			}

			if declares {
				continue
			}
		}

		out = append(out, func(w io.Writer) error { return packer.PackLayer(ctx, id, w) })
	}

	return out, nil
}
