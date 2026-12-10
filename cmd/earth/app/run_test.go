package app

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRedactSecretsFromArgs(t *testing.T) {
	t.Parallel()

	for _, testCase := range []struct {
		args     []string
		expected []string
	}{
		{
			args:     []string{"earth", "--secret", "foo=bar"},
			expected: []string{"earth", "--secret", "foo=XXXXX"},
		},
		{
			args:     []string{"earth", "--secret", "foo=bar", "--ci"},
			expected: []string{"earth", "--secret", "foo=XXXXX", "--ci"},
		},
		{
			args:     []string{"earth", "--secret", "foo", "--ci"},
			expected: []string{"earth", "--secret", "foo", "--ci"},
		},
		{
			args:     []string{"earth", "-s", "foo=bar"},
			expected: []string{"earth", "-s", "foo=XXXXX"},
		},
		{
			args:     []string{"earth", "-s", "foo=bar", "--ci"},
			expected: []string{"earth", "-s", "foo=XXXXX", "--ci"},
		},
		{
			args:     []string{"earth", "-s", "foo", "--ci"},
			expected: []string{"earth", "-s", "foo", "--ci"},
		},
	} {
		actual := redactSecretsFromArgs(testCase.args)
		require.ElementsMatch(t, testCase.expected, actual)
	}
}

func TestRunExitCodeRegex(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		errStr string
		want   bool
	}{
		{name: "non-zero exit", errStr: `process "/bin/sh -c false" did not complete successfully: exit code: 1`, want: true},
		{name: "zero exit", errStr: `process "/bin/sh -c true" did not complete successfully: exit code: 0`, want: false},
		{
			name:   "with target suffix",
			errStr: "process \"/bin/sh -c false\" did not complete successfully: exit code: 2\n\tin\t+target",
			want:   true,
		},
		// buildkit v0.16+ replaces the exit code with ENOMEM when the cgroup's oom_kill count is set.
		{
			name:   "oom killed",
			errStr: `process "/bin/sh -c x" did not complete successfully: cannot allocate memory`,
			want:   true,
		},
		{name: "unrelated", errStr: "failed to solve: some other error", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, runExitCodeRegex.MatchString(tc.errStr))
		})
	}
}

const (
	testBuildArgFlag = "--build-arg"
	testSecretValue  = "k=+v"
	testFooTarget    = "+foo"
	testGitBranch    = "--git-branch"
	testArtifactFlag = "--artifact"
)

var testValueFlags = map[string]bool{"--secret": true, "-s": true, testBuildArgFlag: true, testGitBranch: true}

func TestFirstTargetArg(t *testing.T) {
	t.Parallel()

	const (
		remoteTarget = "github.com/foo/bar+baz"
		artifact     = "+target/file"
	)

	for _, testCase := range []struct {
		name string
		want string
		args []string
	}{
		{name: "single target", args: []string{"earth", "+target"}, want: "+target"},
		{name: "flags before target", args: []string{"earth", "--verbose", "+build"}, want: "+build"},
		{name: "flags after target", args: []string{"earth", "+test", "--ci"}, want: "+test"},
		{name: "first of multiple targets", args: []string{"earth", "+first", "+second"}, want: "+first"},
		{
			name: "local target", args: []string{"earth", "./services/service1+compile"},
			want: "./services/service1+compile",
		},
		{name: "import target", args: []string{"earth", "foo+bar"}, want: "foo+bar"},
		{name: "remote target", args: []string{"earth", remoteTarget}, want: remoteTarget},
		{name: "artifact target", args: []string{"earth", testArtifactFlag, artifact}, want: artifact},
		{
			name: "artifact target with destination", args: []string{"earth", "-a", artifact, "./out"},
			want: artifact,
		},
		{name: "no target", args: []string{"earth", "--version"}, want: ""},
		{name: "empty args", args: []string{}, want: ""},
		{name: "only program name", args: []string{"earth"}, want: ""},
		{name: "secret value", args: []string{"earth", "--secret", testSecretValue, "+t"}, want: "+t"},
		{name: "short secret value", args: []string{"earth", "-s", testSecretValue, "+t"}, want: "+t"},
		{name: "build-arg value", args: []string{"earth", testBuildArgFlag, testSecretValue, "+t"}, want: "+t"},
		{
			name: "artifact flag as option value", args: []string{"earth", testGitBranch, testArtifactFlag, "+t"},
			want: "+t",
		},
		{name: "skips non-targets", args: []string{"earth", "not-a-target", "+actual"}, want: "+actual"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			require.Equal(t, testCase.want, firstTargetArg(testCase.args, testValueFlags))
		})
	}
}

func TestPrivilegedModeMessages(t *testing.T) {
	t.Parallel()

	missingFlagErr := errors.New(
		"build target: build main: unlazy force execution: failed to load LLB: security.insecure is not allowed")
	daemonErr := errors.New(
		"granting entitlement security.insecure is not allowed by build daemon configuration")

	t.Run("missing flag with target", func(t *testing.T) {
		t.Parallel()

		errMsg, helpMsg := privilegedModeMessages(missingFlagErr, []string{"earth", testFooTarget}, testValueFlags)

		require.Equal(t, "This build requires privileged mode.", errMsg)
		require.Contains(t, helpMsg, "earth -P +foo")
		require.Contains(t, helpMsg, "EARTH_ALLOW_PRIVILEGED=true")
		require.NotContains(t, helpMsg, "allow_privileged", "there is no such config option")
	})

	t.Run("missing flag with local and remote targets", func(t *testing.T) {
		t.Parallel()

		for _, target := range []string{"./dir+foo", "github.com/org/repo+foo", "github.com/org/repo:v1+foo"} {
			_, helpMsg := privilegedModeMessages(missingFlagErr, []string{"earth", "--strict", target}, testValueFlags)

			require.Contains(t, helpMsg, "earth -P "+target, target)
			require.Contains(t, helpMsg, "Add the -P flag to your original command", target)
		}
	})

	t.Run("missing flag without target", func(t *testing.T) {
		t.Parallel()

		_, helpMsg := privilegedModeMessages(missingFlagErr, []string{"earth"}, testValueFlags)

		require.Contains(t, helpMsg, "earth -P +your-target")
	})

	t.Run("missing flag with artifact target", func(t *testing.T) {
		t.Parallel()

		_, helpMsg := privilegedModeMessages(missingFlagErr, []string{"earth", testArtifactFlag, "+foo/bar"}, testValueFlags)

		require.Contains(t, helpMsg, "earth -P --artifact +foo/bar")
		require.NotContains(t, helpMsg, "earth -P +foo/bar")
	})

	t.Run("missing flag with image target", func(t *testing.T) {
		t.Parallel()

		_, helpMsg := privilegedModeMessages(missingFlagErr,
			[]string{"earth", "--image", "github.com/foo/bar+baz"}, testValueFlags)

		require.Contains(t, helpMsg, "earth -P --image github.com/foo/bar+baz")
	})

	t.Run("option values are not the retry target", func(t *testing.T) {
		t.Parallel()

		_, helpMsg := privilegedModeMessages(missingFlagErr,
			[]string{"earth", "-s", testSecretValue, testBuildArgFlag, "a=+b", testFooTarget}, testValueFlags)

		require.Contains(t, helpMsg, "earth -P +foo")
		require.NotContains(t, helpMsg, "+v")
		require.NotContains(t, helpMsg, "+b")
	})

	t.Run("artifact flag as option value is not artifact mode", func(t *testing.T) {
		t.Parallel()

		_, helpMsg := privilegedModeMessages(missingFlagErr,
			[]string{"earth", testGitBranch, testArtifactFlag, testFooTarget}, testValueFlags)

		require.Contains(t, helpMsg, "earth -P "+testFooTarget)
		require.NotContains(t, helpMsg, testArtifactFlag)
	})

	t.Run("daemon disallows entitlement", func(t *testing.T) {
		t.Parallel()

		errMsg, helpMsg := privilegedModeMessages(daemonErr, []string{"earth", "-P", testFooTarget}, testValueFlags)

		require.Contains(t, errMsg, "daemon")
		require.Contains(t, helpMsg, "insecure-entitlements")
		require.NotContains(t, helpMsg, "earth -P +foo", "-P cannot fix a daemon-side restriction")
	})
}
