package store

import (
	"sync"
	"time"

	"github.com/EarthBuild/earthbuild/engine/ir"
)

// CollectOlderThan brings the store to `want` bytes free while a build runs,
// taking only layers last used before `since`.
//
// **What a build has not touched, it is not standing on.** A build marks every
// layer it writes or is told the store holds (Index.Note, Index.Touch), so with
// `since` the moment the oldest build still running began, everything older is
// another build's leftovers. That is one timestamp of bookkeeping where a held
// set would be one entry per layer - and collection at startup alone could not
// carry a build writing more than the headroom it began with: `+aeneas-tools`
// wrote 100+ GiB against 8 GiB, beside 490 GiB of other builds' layers.
//
// `mu` is held by whatever marks a layer used, so a layer cannot be marked
// between being judged old and being removed. Least recently used first, as at
// startup; it stops at `want`, or when nothing old is left.
func CollectOlderThan(
	root string, want uint64, since time.Time, mu sync.Locker,
	free func(string) (uint64, error),
) (Report, error) {
	index, err := OpenIndex(root)
	if err != nil {
		return Report{}, err
	}

	if free == nil {
		free = Free
	}

	busy := &inFlight{
		keep: func(id ir.NodeID) bool { return !index.Used(id).Before(since) },
		mu:   mu,
	}

	return collectFree(root, want, nil, nil, free, busy)
}
