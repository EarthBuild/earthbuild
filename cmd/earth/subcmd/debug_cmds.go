package subcmd

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/EarthBuild/earthbuild/internal/earthfile"
	"github.com/containerd/platforms"
	"github.com/dustin/go-humanize"
	controlapi "github.com/moby/buildkit/api/services/control"
	"github.com/moby/buildkit/client"
	"github.com/urfave/cli/v3"
)

// Debug encapsulates the debug command logic.
type Debug struct {
	cli CLI
}

// NewDebug creates a new Debug command.
func NewDebug(cli CLI) *Debug {
	return &Debug{
		cli: cli,
	}
}

// Cmds returns the list of commands for the debug command.
func (a *Debug) Cmds() []*cli.Command {
	return []*cli.Command{
		{
			Name:        "debug",
			Usage:       "Print debug information about an Earthfile",
			Description: "Print debug information about an Earthfile.",
			ArgsUsage:   "[<path>]",
			Hidden:      true, // Dev purposes only.
			Commands: []*cli.Command{
				{
					Name:        "ast",
					Usage:       "Output the AST",
					UsageText:   "earth [options] debug ast",
					Description: "Output the AST.",
					Action:      a.actionAst,
				},
				{
					Name:        "buildkit-info",
					Usage:       "Print the buildkit info",
					UsageText:   "earth [options] debug buildkit-info",
					Description: "Print the builtkit info.",
					Action:      a.actionBuildkitInfo,
				},
				{
					Name:        "buildkit-disk-usage",
					Usage:       "Print the buildkit disk usage",
					UsageText:   "earth [options] debug buildkit-disk-usage",
					Description: "Print the buildkit disk usage.",
					Action:      a.actionBuildkitDiskUsage,
				},
				{
					Name:        "buildkit-workers",
					Usage:       "Print the buildkit workers",
					UsageText:   "earth [options] debug buildkit-workers",
					Description: "Print the buildkit workers.",
					Action:      a.actionBuildkitWorkers,
				},
				{
					Name:        "buildkit-shutdown-if-idle",
					Usage:       "Shutdown the buildkit if it is idle",
					UsageText:   "earth [options] debug buildkit-shutdown-if-idle",
					Description: "Shutdown the buildkit if it is idle.",
					Action:      a.actionBuildkitShutdownIfIdle,
				},
				{
					Name:        "buildkit-session-history",
					Usage:       "Print the buildkit session history",
					UsageText:   "earth [options] debug buildkit-session-history",
					Description: "Print the buildkit session history.",
					Action:      a.actionBuildkitSessionHistory,
				},
			},
		},
	}
}

func (a *Debug) actionAst(_ context.Context, cmd *cli.Command) error {
	a.cli.SetCommandName("debugAst")

	if cmd.NArg() > 1 {
		return errors.New("invalid number of arguments provided")
	}

	path := "./Earthfile"
	if cmd.NArg() == 1 {
		path = cmd.Args().First()
	}

	ef, err := earthfile.ParseFile(path)
	if err != nil {
		return err
	}

	efDt, err := json.Marshal(ef)
	if err != nil {
		return fmt.Errorf("marshal ast: %w", err)
	}

	fmt.Print(string(efDt))

	return nil
}

func (a *Debug) actionBuildkitSessionHistory(ctx context.Context, cmd *cli.Command) error {
	a.cli.SetCommandName("debugBuildkitSessions")

	bkClient, err := a.cli.GetBuildkitClient(ctx, cmd)
	if err != nil {
		return fmt.Errorf("build new buildkitd client: %w", err)
	}
	defer bkClient.Close()

	history, err := bkClient.SessionHistory(ctx)
	if err != nil {
		return fmt.Errorf("get buildkit session history: %w", err)
	}

	byt, err := sessionHistoryJSON(history)
	if err != nil {
		return err
	}

	fmt.Println(string(byt))

	return nil
}

// sessionHistoryJSON keeps times as RFC 3339 strings: marshalling the protobuf
// type directly would emit timestamppb's raw {"seconds":...,"nanos":...}.
func sessionHistoryJSON(history []*controlapi.SessionHistoryResponse_History) ([]byte, error) {
	type entry struct {
		Start     *time.Time `json:"start,omitzero"`
		End       *time.Time `json:"end,omitzero"`
		SessionID string     `json:"sessionID,omitempty"`
	}

	entries := make([]entry, 0, len(history))
	for _, h := range history {
		e := entry{SessionID: h.GetSessionID()}
		if ts := h.GetStart(); ts != nil {
			e.Start = new(ts.AsTime())
		}

		if ts := h.GetEnd(); ts != nil {
			e.End = new(ts.AsTime())
		}

		entries = append(entries, e)
	}

	byt, err := json.Marshal(entries, jsontext.WithIndent("  "))
	if err != nil {
		return nil, fmt.Errorf("marshal buildkit session history: %w", err)
	}

	return byt, nil
}

func (a *Debug) actionBuildkitInfo(ctx context.Context, cmd *cli.Command) error {
	a.cli.SetCommandName("debugBuildkitInfo")

	bkClient, err := a.cli.GetBuildkitClient(ctx, cmd)
	if err != nil {
		return fmt.Errorf("build new buildkitd client: %w", err)
	}
	defer bkClient.Close()

	info, err := bkClient.Info(ctx)
	if err != nil {
		return fmt.Errorf("get buildkit info: %w", err)
	}

	fmt.Printf("Buildkit version: %s\n", info.BuildkitVersion.Version)
	fmt.Printf("Buildkit revision: %s\n", info.BuildkitVersion.Revision)
	fmt.Printf("Buildkit package: %s\n", info.BuildkitVersion.Package)
	fmt.Printf("Num sessions: %d\n", info.NumSessions)

	return nil
}

func (a *Debug) actionBuildkitDiskUsage(ctx context.Context, cmd *cli.Command) error {
	a.cli.SetCommandName("debugBuildkitDiskUsage")

	bkClient, err := a.cli.GetBuildkitClient(ctx, cmd)
	if err != nil {
		return fmt.Errorf("build new buildkitd client: %w", err)
	}
	defer bkClient.Close()

	infos, err := bkClient.DiskUsage(ctx)
	if err != nil {
		return fmt.Errorf("get buildkit disk usage: %w", err)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	defer w.Flush()

	fmt.Fprintf(w,
		"ID\tDescription\tSize\tUsageCount\tRecordType\tMutable\tShared\tInUse\tParents\tCreatedAt\tLastUsedAt\n")

	for _, info := range infos {
		var rt string

		switch info.RecordType {
		case client.UsageRecordTypeCacheMount:
			rt = "cache"
		case client.UsageRecordTypeFrontend:
			rt = "frontend"
		case client.UsageRecordTypeGitCheckout:
			rt = "git"
		case client.UsageRecordTypeInternal:
			rt = "internal"
		case client.UsageRecordTypeLocalSource:
			rt = "local-source"
		case client.UsageRecordTypeRegular:
			rt = "regular"
		}

		lua := "nil"
		if info.LastUsedAt != nil {
			lua = info.LastUsedAt.Format(time.RFC3339)
		}

		fmt.Fprintf(
			w, "%s\t%s\t%d\t%d\t%s\t%t\t%t\t%t\t%s\t%s\t%s\n",
			info.ID, info.Description, info.Size, info.UsageCount,
			rt, info.Mutable, info.Shared, info.InUse,
			strings.Join(info.Parents, ","),
			info.CreatedAt.Format(time.RFC3339), lua,
		)
	}

	return nil
}

func (a *Debug) actionBuildkitWorkers(ctx context.Context, cmd *cli.Command) error {
	a.cli.SetCommandName("debugBuildkitWorkers")

	bkClient, err := a.cli.GetBuildkitClient(ctx, cmd)
	if err != nil {
		return fmt.Errorf("build new buildkitd client: %w", err)
	}
	defer bkClient.Close()

	workers, err := bkClient.ListWorkers(ctx)
	if err != nil {
		return fmt.Errorf("get buildkit workers: %w", err)
	}

	for _, info := range workers {
		ps := make([]string, 0, len(info.Platforms))
		for _, p := range info.Platforms {
			ps = append(ps, platforms.Format(p))
		}

		ls := make([]string, 0, len(info.Labels))
		for lk, lv := range info.Labels {
			ls = append(ls, fmt.Sprintf("%s=%s", lk, lv))
		}

		fmt.Printf("Worker %s\n", info.ID)
		fmt.Printf("\tLabels: %s\n", strings.Join(ls, ","))
		fmt.Printf("\tPlatforms: %s\n", strings.Join(ps, ","))
		fmt.Printf("\tVersion: %s\n", info.BuildkitVersion.Version)
		fmt.Printf("\tPackage: %s\n", info.BuildkitVersion.Package)
		fmt.Printf("\tRevision: %s\n", info.BuildkitVersion.Revision)

		fmt.Printf("\tParallelism current: %d\n", info.ParallelismCurrent)
		fmt.Printf("\tParallelism max: %d\n", info.ParallelismMax)
		fmt.Printf("\tParallelism waiting: %d\n", info.ParallelismWaiting)

		fmt.Printf("\tGC Num runs summary: %d\n", info.GCAnalytics.NumRuns)
		fmt.Printf("\tGC Num failures: %d\n", info.GCAnalytics.NumFailures)
		fmt.Printf("\tGC Avg duration: %s\n", info.GCAnalytics.AvgDuration)
		fmt.Printf("\tGC Avg records cleared: %d\n", info.GCAnalytics.AvgRecordsCleared)
		fmt.Printf("\tGC Avg size cleared: %s\n", humanizeBytes(info.GCAnalytics.AvgSizeCleared))
		fmt.Printf("\tGC Avg records before: %d\n", info.GCAnalytics.AvgRecordsBefore)
		fmt.Printf("\tGC Avg size before: %s\n", humanizeBytes(info.GCAnalytics.AvgSizeBefore))
		fmt.Printf("\tGC All-time runs: %d\n", info.GCAnalytics.AllTimeRuns)
		fmt.Printf("\tGC All-time max duration: %s\n", humanizeDuration(info.GCAnalytics.AllTimeMaxDuration))
		fmt.Printf("\tGC All-time duration: %s\n", humanizeDuration(info.GCAnalytics.AllTimeDuration))

		if info.GCAnalytics.CurrentStartTime != nil {
			fmt.Printf("\tGC Current start time: %s\n", humanizeTime(info.GCAnalytics.CurrentStartTime))
			fmt.Printf("\tGC Current num records before: %d\n", info.GCAnalytics.CurrentNumRecordsBefore)
			fmt.Printf("\tGC Current size before: %s\n", humanizeBytes(info.GCAnalytics.CurrentSizeBefore))
		} else {
			fmt.Printf("\tNo GC run currently ongoing\n")
		}

		if info.GCAnalytics.LastStartTime != nil {
			fmt.Printf("\tGC Last start time: %s\n", humanizeTime(info.GCAnalytics.LastStartTime))
			fmt.Printf("\tGC Last end time: %s\n", humanizeTime(info.GCAnalytics.LastEndTime))
			fmt.Printf(
				"\tGC Last duration: %s\n",
				humanizeDuration(info.GCAnalytics.LastEndTime.Sub(*info.GCAnalytics.LastStartTime)),
			)
			fmt.Printf("\tGC Last num records before: %d\n", info.GCAnalytics.LastNumRecordsBefore)
			fmt.Printf("\tGC Last size before: %s\n", humanizeBytes(info.GCAnalytics.LastSizeBefore))
			fmt.Printf("\tGC Last num records cleared: %d\n", info.GCAnalytics.LastNumRecordsCleared)
			fmt.Printf("\tGC Last size cleared: %s\n", humanizeBytes(info.GCAnalytics.LastSizeCleared))
			fmt.Printf("\tGC Last success: %v\n", info.GCAnalytics.LastSuccess)
		} else {
			fmt.Printf("\tGC has not run yet\n")
		}
	}

	return nil
}

func (a *Debug) actionBuildkitShutdownIfIdle(ctx context.Context, cmd *cli.Command) error {
	a.cli.SetCommandName("debugBuildkitShutdownIfIdle")

	bkClient, err := a.cli.GetBuildkitClient(ctx, cmd)
	if err != nil {
		return fmt.Errorf("build new buildkitd client: %w", err)
	}
	defer bkClient.Close()

	ok, numSessions, err := bkClient.ShutdownIfIdle(ctx)
	if err != nil {
		return fmt.Errorf("shutdown buildkit if idle: %w", err)
	}

	fmt.Printf("Shutting down: %t\n", ok)
	fmt.Printf("Num sessions: %d\n", numSessions)

	return nil
}

func humanizeDuration(d time.Duration) string {
	return fmt.Sprintf("%v", d.Round(time.Second))
}

func humanizeTime(t *time.Time) string {
	if t == nil {
		return "nil"
	}

	if t.IsZero() {
		return "zero"
	}

	return t.Format(time.RFC3339)
}

func humanizeBytes(v int64) string {
	var bytes uint64

	if v > 0 {
		bytes = uint64(v)
	}

	return humanize.Bytes(bytes)
}
