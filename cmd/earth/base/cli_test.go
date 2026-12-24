package base

import (
	"sync/atomic"
	"testing"

	"github.com/EarthBuild/earthbuild/config"
	"github.com/EarthBuild/earthbuild/conslogging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestDeferredFuncs(t *testing.T) {
	t.Parallel()

	t.Run("execute deferred funcs runs all registered hooks", func(t *testing.T) {
		t.Parallel()

		cli := NewCLI(new(conslogging.ConsoleLogger))

		var executed atomic.Int32

		cli.AddDeferredFunc(func() {
			executed.Add(1)
		})
		cli.AddDeferredFunc(func() {
			executed.Add(10)
		})

		cli.ExecuteDeferredFuncs()
		assert.Equal(t, int32(11), executed.Load())
	})
}

func TestInitBuildkit(t *testing.T) {
	t.Parallel()

	t.Run("remote TCP host with missing CA certificate returns error", func(t *testing.T) {
		t.Parallel()

		c := NewCLI(new(conslogging.ConsoleLogger))
		c.SetCfg(&config.Config{
			Global: config.GlobalConfig{
				TLSEnabled: true,
				TLSCACert:  "/nonexistent/ca.pem",
			},
		})
		c.Flags().BuildkitHost = "tcp://remote.buildkit.example.com:8372"

		cmd := new(cli.Command)
		err := c.InitBuildkit(cmd)
		require.ErrorContains(t, err, "requires existing CA certificate")
	})
}

// TestInitBuildkitRefreshesSettingsFromConfig guards against stale buildkitd settings:
// `earth prune --reset` re-runs InitBuildkit on the same CLI and restarts buildkitd with
// whatever the settings hold, so a config change must be reflected on the next call.
func TestInitBuildkitRefreshesSettingsFromConfig(t *testing.T) {
	t.Parallel()

	c := NewCLI(new(conslogging.ConsoleLogger))
	c.Flags().BuildkitHost = "unix:///var/run/docker.sock"

	c.SetCfg(&config.Config{
		Global: config.GlobalConfig{
			BuildkitMaxParallelism:     4,
			BuildkitCacheSizeMb:        1000,
			BuildkitCacheKeepDurationS: 3600,
		},
	})
	require.NoError(t, c.InitBuildkit(new(cli.Command)))

	first := c.Flags().BuildkitdSettings
	assert.Equal(t, 4, first.MaxParallelism)
	assert.Equal(t, 1000, first.CacheSizeMb)
	assert.Equal(t, 3600, first.CacheKeepDuration)

	// Simulate the user editing config.yml and re-running prune --reset.
	c.SetCfg(&config.Config{
		Global: config.GlobalConfig{
			BuildkitMaxParallelism:     8,
			BuildkitCacheSizeMb:        2000,
			BuildkitCacheKeepDurationS: 7200,
		},
	})
	require.NoError(t, c.InitBuildkit(new(cli.Command)))

	second := c.Flags().BuildkitdSettings
	assert.Equal(t, 8, second.MaxParallelism)
	assert.Equal(t, 2000, second.CacheSizeMb)
	assert.Equal(t, 7200, second.CacheKeepDuration)

	// The settings hash drives whether the running container is replaced, so it must change too.
	firstHash, err := first.Hash()
	require.NoError(t, err)
	secondHash, err := second.Hash()
	require.NoError(t, err)
	assert.NotEqual(t, firstHash, secondHash)
}
