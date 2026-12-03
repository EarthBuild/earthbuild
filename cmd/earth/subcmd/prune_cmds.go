package subcmd

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/EarthBuild/earthbuild/buildkitd"
	"github.com/EarthBuild/earthbuild/cmd/earth/flag"
	"github.com/EarthBuild/earthbuild/util/flagutil"
	"github.com/dustin/go-humanize"
	"github.com/moby/buildkit/client"
	"github.com/urfave/cli/v3"
	"golang.org/x/sync/errgroup"
)

// Prune encapsulates the prune command logic.
type Prune struct {
	cli CLI

	all          bool
	reset        bool
	keepDuration flagutil.Duration
	targetSize   flagutil.ByteSizeValue
}

// NewPrune creates a new Prune command.
func NewPrune(cli CLI) *Prune {
	return &Prune{
		cli: cli,
	}
}

// Cmds returns the list of commands for the prune command.
func (a *Prune) Cmds() []*cli.Command {
	return []*cli.Command{
		{
			Name:  "prune",
			Usage: "Prune earth build cache",
			Description: `Prune earth build cache in one of two forms.
	Standard Form:
		Issues a prune command on the BuildKit daemon.
	Reset Form:
		Restarts the BuildKit daemon and instructs it to complete delete the cache
		directory on startup.`,
			Action: a.action,
			Flags: []cli.Flag{
				&cli.BoolFlag{
					Name:        "all",
					Aliases:     []string{"a"},
					Sources:     flag.EarthEnvVars("PRUNE_ALL"),
					Usage:       "Prune all cache via BuildKit daemon",
					Destination: &a.all,
				},
				&cli.BoolFlag{
					Name:        "reset",
					Sources:     flag.EarthEnvVars("PRUNE_RESET"),
					Usage:       `Reset cache entirely by restarting BuildKit daemon and wiping cache dir.`,
					Destination: &a.reset,
				},
				&cli.GenericFlag{
					Name: "age",
					Usage: `Prune cache older than the specified duration passed in as a string;
						duration is specified with an integer value followed by a m, h, or d suffix which represents minutes, hours, or days respectively, e.g. 24h, or 1d`, //nolint:lll
					Value: &a.keepDuration,
				},
				&cli.GenericFlag{
					Name:  "size",
					Usage: "Prune cache to specified size, starting from oldest",
					Value: &a.targetSize,
				},
			},
		},
	}
}

func (a *Prune) action(ctx context.Context, cmd *cli.Command) error {
	a.cli.SetCommandName("prune")

	if cmd.NArg() != 0 {
		return errors.New("invalid arguments")
	}

	if a.reset {
		err := a.cli.InitBuildkit(cmd)
		if err != nil {
			return err
		}

		err = buildkitd.ResetCache(
			ctx, a.cli.Log(), a.cli.Flags().BuildkitdImage, a.cli.Flags().ContainerName,
			a.cli.Flags().Engine, a.cli.Flags().BuildkitdSettings,
		)
		if err != nil {
			return fmt.Errorf("reset cache: %w", err)
		}

		return nil
	}

	opts, err := a.pruneOptions()
	if err != nil {
		return err
	}

	bkClient, err := a.cli.GetBuildkitClient(ctx, cmd)
	if err != nil {
		return fmt.Errorf("prune new buildkitd client: %w", err)
	}
	defer bkClient.Close()

	ch := make(chan client.UsageInfo, 1)
	eg, ctx := errgroup.WithContext(ctx)
	eg.Go(func() error {
		err = bkClient.Prune(ctx, ch, opts...)
		if err != nil {
			return fmt.Errorf("buildkit prune: %w", err)
		}

		close(ch)

		return nil
	})

	total := uint64(0)

	eg.Go(func() error {
		for {
			select {
			case usageInfo, ok := <-ch:
				if !ok {
					return nil
				}

				a.cli.Log().Printf("%s\t%s\n", usageInfo.ID, humanize.Bytes(uint64(usageInfo.Size)))
				total += uint64(usageInfo.Size) // #nosec G115
			case <-ctx.Done():
				return nil
			}
		}
	})

	err = eg.Wait()
	if err != nil {
		return fmt.Errorf("err group: %w", err)
	}

	a.cli.Log().Printf("Freed %s\n", humanize.Bytes(total))

	return nil
}

func (a *Prune) pruneOptions() ([]client.PruneOption, error) {
	var opts []client.PruneOption

	if a.all {
		opts = append(opts, client.PruneAll)
	}

	if a.keepDuration > 0 || a.targetSize > 0 {
		// A wrapped-negative size makes buildkit's keepBytes 0, i.e. prune everything.
		if a.targetSize > math.MaxInt64 {
			return nil, fmt.Errorf("invalid --size %s: exceeds the maximum of %d bytes", &a.targetSize, math.MaxInt64)
		}

		targetSize := int64(a.targetSize)
		// BuildKit v0.17 renamed wire field 4 (keepBytes) to reservedSpace and added
		// maxUsedSpace (field 5). Setting both ReservedSpace and MaxUsedSpace to
		// targetSize (with MinFreeSpace 0) preserves --size on v0.16 daemons while
		// yielding the exact same keepBytes on v0.17 daemons.
		opts = append(opts, client.WithKeepOpt(time.Duration(a.keepDuration), targetSize, targetSize, 0))
	}

	return opts, nil
}
