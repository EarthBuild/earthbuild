package subcmd

import (
	"math"
	"testing"
	"time"

	"github.com/EarthBuild/earthbuild/util/flagutil"
	"github.com/moby/buildkit/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPruneOptions(t *testing.T) {
	t.Parallel()

	opts, err := (&Prune{}).pruneOptions()
	require.NoError(t, err)
	assert.Empty(t, opts)

	opts, err = (&Prune{all: true, keepDuration: flagutil.Duration(time.Hour), targetSize: 1 << 30}).pruneOptions()
	require.NoError(t, err)

	var got client.PruneInfo
	for _, o := range opts {
		o.SetPruneOption(&got)
	}
	// --size must land in MaxUsedSpace, not the ReservedSpace floor.
	assert.Equal(t, client.PruneInfo{All: true, KeepDuration: time.Hour, MaxUsedSpace: 1 << 30}, got)

	// int64 overflow would wrap negative and buildkit would then prune everything.
	_, err = (&Prune{targetSize: math.MaxInt64 + 1}).pruneOptions()
	require.ErrorContains(t, err, "--size")
}
