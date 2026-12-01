// Package main is the primary entry point for the earth CLI executable.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/EarthBuild/earthbuild/engine/timing"

	// TODO(jhorsts): this can be removed when earthbuild/buildkit repo is up to date
	// GRPC_ENFORCE_ALPN_ENABLED is set to "false" via the disable_alpn package import
	// to ensure it happens before other packages initialize.
	_ "github.com/EarthBuild/earthbuild/cmd/earth/disable_alpn"

	"github.com/EarthBuild/earthbuild/cmd/earth/app"
	"github.com/EarthBuild/earthbuild/cmd/earth/base"
	"github.com/EarthBuild/earthbuild/cmd/earth/common"
	eFlag "github.com/EarthBuild/earthbuild/cmd/earth/flag"
	"github.com/EarthBuild/earthbuild/cmd/earth/subcmd"
	"github.com/EarthBuild/earthbuild/conslogging"
	"github.com/EarthBuild/earthbuild/engine/exec"
	"github.com/EarthBuild/earthbuild/engine/guest"
	"github.com/EarthBuild/earthbuild/engine/guestd"
	"github.com/EarthBuild/earthbuild/internal/env"
	"github.com/EarthBuild/earthbuild/internal/telemetry"
	"github.com/EarthBuild/earthbuild/internal/version"
	"github.com/EarthBuild/earthbuild/util/enginetrace"
	"github.com/EarthBuild/earthbuild/util/syncutil"
	"github.com/fatih/color"
	"github.com/joho/godotenv"
	_ "github.com/moby/buildkit/client/connhelper/dockercontainer" // Load "docker-container://" helper.
	"github.com/sirupsen/logrus"
	urfavecli "github.com/urfave/cli/v3"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

// These vars are set by ldflags.
var (
	// Version is the version of this CLI app.
	Version string
	// GitSha contains the git sha used to build this app.
	GitSha string
	// BuiltBy contains information on which build-system was used (e.g. official earth binaries, homebrew, etc).
	BuiltBy string

	// DefaultBuildkitdImage is the default buildkitd image to use.
	DefaultBuildkitdImage string

	// DefaultInstallationName is the name included in the various earth global resources on the system,
	// such as the ~/.<installation name> dir, the buildkitd container name, the docker volume name, etc.
	// When it is not set (go build, go install), cliutil.DefaultInstallationName is used.
	// This should be set to "earth" for official releases.
	DefaultInstallationName string
)

func setExportableVars() {
	version.Version = Version
	version.GitSha = GitSha
	version.BuiltBy = BuiltBy
}

func main() {
	// First of all, and it does not return when it applies: this binary is also
	// the shim that a step's own docker daemon is launched through, because
	// `dockerd` needs a user namespace it is root in and a writable `/run`, and
	// Go cannot run code between clone and exec (E373). On the native backend on
	// Linux the guest runs in this process, so it is this binary that gets
	// re-executed.
	guest.RunDaemonShimIfAsked()
	guest.RunStepShimIfAsked()

	// **This binary is also the sandbox agent.** `earth guestd ...` runs it, and
	// that is how the agent reaches places the CLI is copied into - a nested
	// build inside a step runs a copy of this binary and has nowhere beside it
	// to put a second file.
	//
	// After the shim above and before flag parsing: the shim is the more
	// primitive re-exec and an agent process may need it too, while the agent's
	// own arguments are not the CLI's and must not be parsed as them.
	if len(os.Args) > 1 && os.Args[1] == guestd.Command {
		guestd.Main(os.Args[2:])

		return
	}

	// The daily sweep of idle sandboxes, started detached by a build. Its own
	// process so no build waits on it or exits halfway through a removal.
	if len(os.Args) > 1 && os.Args[1] == exec.HousekeepCommand {
		exec.HousekeepMain()

		return
	}

	// The microVM's network shim, for the same reason and in the same place: it
	// is a re-exec of this binary that makes a namespace and a tap and then
	// becomes the VMM, and its arguments are the VMM's rather than the CLI's.
	if len(os.Args) > 1 && os.Args[1] == exec.NetShimCommand {
		exec.NetShimMain(os.Args[2:])

		return
	}

	// And the thing the shim leaves inside that namespace, which is a re-exec
	// of this binary for the same reason: it has to be *in* the namespace, and
	// the only process that was is the one about to become the VMM.
	if len(os.Args) > 1 && os.Args[1] == exec.NetFDCommand {
		exec.NetFDMain(os.Args[2:])

		return
	}

	// Having got past that, this binary demonstrably dispatches the agent - so
	// the engine may run it as one rather than hunting for a separate file.
	exec.SelfServesAsGuest()

	os.Exit(run())
}

// run executes the CLI and returns an exit code to pass to [os.Exit].
func run() (code int) {
	// Phase 0 measurement harness; a no-op unless EARTH_ENGINE_TRACE is set.
	defer enginetrace.Dump(os.Stderr)

	// Registered first, so it ends last: this covers every other defer, and is
	// the phase to compare the rest against. A build whose phases do not add up
	// to this one has its cost somewhere nothing is measuring, which is how the
	// container-frontend probe stayed invisible while costing a third of a
	// cached build (E871).
	defer timing.Phase("process", "")()

	// set up OpenTelemetry
	ctx := context.Background()

	shutdown, err := telemetry.Setup(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error setting up OpenTelemetry: %s\n", err.Error())
	} else {
		defer func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			shutdownErr := shutdown(shutdownCtx)
			if shutdownErr != nil {
				fmt.Fprintf(os.Stderr, "Warning: OpenTelemetry shutdown failed; continuing: %s\n", shutdownErr)
			}
		}()
	}

	ctx = telemetry.WithTraceparent(ctx)

	ctx, span := telemetry.Tracer().Start(ctx, "main")
	defer span.End()

	defer func() {
		span.SetAttributes(semconv.ProcessExitCode(code))
	}()

	// main

	setExportableVars()

	ctx, cancel := context.WithCancel(ctx)
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	defer func() {
		signal.Stop(sigChan)
		cancel()
	}()

	lastSignal := &syncutil.Signal{}

	go func() {
		for sig := range sigChan {
			if lastSignal.Get() != nil {
				// This is the second time we have received a signal. Quit immediately.
				fmt.Printf("Received second signal %s. Forcing exit.\n", sig.String())

				code = 9

				return
			}

			lastSignal.Set(sig)
			cancel()
			fmt.Printf("Received signal %s. Cleaning up before exiting...\n", sig.String())

			go func() {
				// Wait for 30 seconds before forcing an exit.
				time.Sleep(30 * time.Second)
				fmt.Printf("Timed out cleaning up. Forcing exit.\n")

				code = 9
			}()
		}
	}()
	// Occasional spurious warnings show up - these are coming from imported libraries. Discard them.
	logrus.StandardLogger().Out = io.Discard

	// Load .env into current global env's. This is mainly for applying earth settings.
	// Separate call is made for build args and secrets.
	envFile := eFlag.DefaultEnvFile
	envFileOverride := false

	if envFileFromEnv, ok := env.Lookup("ENV_FILE"); ok {
		envFile = envFileFromEnv
		envFileOverride = true
	}

	envFileFromArgOK := true
	flagSet := flag.NewFlagSet(common.GetBinaryName(), flag.ContinueOnError)
	flagSet.SetOutput(io.Discard)

	cli := base.NewCLI(
		new(conslogging.ConsoleLogger),
		base.WithVersion(Version),
		base.WithGitSHA(GitSha),
		base.WithBuiltBy(BuiltBy),
		base.WithDefaultBuildkitdImage(DefaultBuildkitdImage),
		base.WithDefaultInstallationName(DefaultInstallationName),
	)
	buildApp := subcmd.NewBuild(cli)
	rootApp := subcmd.NewRoot(cli, buildApp)

	for _, f := range cli.Flags().RootFlags(DefaultInstallationName, DefaultBuildkitdImage) {
		for _, name := range f.Names() {
			if _, ok := f.(*urfavecli.BoolFlag); ok {
				flagSet.Bool(name, false, "")
			} else {
				flagSet.String(name, "", "")
			}
		}
	}

	if envFileFromArgOK {
		err = flagSet.Parse(os.Args[1:])
		if err == nil {
			flagSet.Visit(func(f *flag.Flag) {
				if f.Name == eFlag.EnvFileFlag {
					envFile = f.Value.String()
					envFileOverride = true
				}
			})
		}
	}

	err = godotenv.Load(envFile)
	if err != nil {
		// ignore ErrNotExist when using default .env file
		if envFileOverride || !errors.Is(err, os.ErrNotExist) {
			fmt.Printf("Error loading dot-env file %s: %s\n", envFile, err.Error())
			return 1
		}
	}

	// The color package handles NO_COLOR natively. Only unset it for FORCE_COLOR.
	if isForceColor() {
		color.NoColor = false
	}

	padding := conslogging.DefaultPadding

	customPadding, ok := env.Lookup("TARGET_PADDING")
	if ok {
		targetPadding, err := strconv.Atoi(customPadding)
		if err == nil {
			padding = targetPadding
		}
	}

	fullTarget, ok := os.LookupEnv("EARTH_FULL_TARGET")
	if ok {
		v, err := strconv.ParseBool(fullTarget)
		if err != nil {
			fmt.Printf("Invalid value for EARTH_FULL_TARGET (%q): %s.\n", fullTarget, err.Error())
			return 1
		}

		if v {
			padding = conslogging.NoPadding
		}
	}

	logging := conslogging.Current(padding, conslogging.Info, cli.Flags().GithubAnnotations)

	cli.SetLog(logging)
	earth := app.NewEarthApp(cli, rootApp, buildApp)

	return earth.Run(ctx, lastSignal)
}

// isForceColor returns true if the FORCE_COLOR environment variable is set to a truthy value.
// It uses a permissive boolean parser to support common truthy/falsy conventions.
func isForceColor() bool {
	forceColor := os.Getenv("FORCE_COLOR")
	if forceColor == "" {
		return false
	}

	v, err := parseBool(forceColor)
	if err != nil {
		fmt.Printf("read FORCE_COLOR from env: %q\n",
			forceColor)

		return false
	}

	return v
}

func parseBool(val string) (bool, error) {
	b, err := strconv.ParseBool(val)
	if err == nil {
		return b, nil
	}

	i, err := strconv.Atoi(val)
	if err == nil {
		return i != 0, nil
	}

	switch strings.ToLower(val) {
	case "yes", "y", "on":
		return true, nil
	case "no", "n", "off":
		return false, nil
	}

	return false, fmt.Errorf("invalid boolean value, "+
		"want (1, t, T, TRUE, true, True, 0, f, F, FALSE, false, False, yes, y, on, no, n, off, or integer): %q",
		val)
}
