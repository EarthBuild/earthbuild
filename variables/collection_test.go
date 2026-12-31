package variables_test

import (
	"testing"

	"github.com/EarthBuild/earthbuild/features"
	"github.com/EarthBuild/earthbuild/internal/earthfile"
	"github.com/EarthBuild/earthbuild/util/platutil"
	"github.com/EarthBuild/earthbuild/variables"
	specs "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"
)

func TestCollection(t *testing.T) {
	t.Parallel()

	type testCtx struct {
		coll     *variables.Collection
		features *features.Features
	}

	registerBaseSpecs := func(t *testing.T, getCtx func(t *testing.T) testCtx) {
		t.Helper()

		t.Run("builtins are used for newly registered variables", func(t *testing.T) {
			tc := getCtx(t)
			name := "EARTHLY_VERSION"
			_, ok := tc.coll.Get(name, variables.WithActive())
			require.False(t, ok)

			_, _, err := tc.coll.DeclareVar("EARTHLY_VERSION", variables.AsArg())
			require.NoError(t, err)

			v, ok := tc.coll.Get(name, variables.WithActive())
			require.True(t, ok)
			require.Equal(t, "some version", v)
		})
	}

	t.Run("Defaults", func(t *testing.T) {
		t.Parallel()

		getCtx := func(t *testing.T) testCtx {
			t.Helper()

			f, _, err := features.Get(&earthfile.Version{Args: []string{"0.7"}})
			require.NoError(t, err)
			_, err = f.ProcessFlags()
			require.NoError(t, err)

			tc := testCtx{features: f}
			tc.coll = variables.NewCollection(variables.NewCollectionOpt{
				PlatformResolver: platutil.NewResolver(specs.Platform{
					Architecture: "foo",
					OS:           "bar",
					OSVersion:    "baz",
					OSFeatures:   []string{"stub"},
					Variant:      "bacon",
				}),
				BuiltinArgs: variables.DefaultArgs{
					EarthVersion: "some version",
				},
				Features: tc.features,
			})

			return tc
		}

		registerBaseSpecs(t, getCtx)
	})

	t.Run("ArgScopeSet", func(t *testing.T) {
		t.Parallel()

		getCtx := func(t *testing.T) testCtx {
			t.Helper()

			f, _, err := features.Get(&earthfile.Version{Args: []string{"0.7"}})
			require.NoError(t, err)
			_, err = f.ProcessFlags()
			require.NoError(t, err)

			tc := testCtx{features: f}
			tc.features.ArgScopeSet = true
			tc.coll = variables.NewCollection(variables.NewCollectionOpt{
				PlatformResolver: platutil.NewResolver(specs.Platform{
					Architecture: "foo",
					OS:           "bar",
					OSVersion:    "baz",
					OSFeatures:   []string{"stub"},
					Variant:      "bacon",
				}),
				BuiltinArgs: variables.DefaultArgs{
					EarthVersion: "some version",
				},
				Features: tc.features,
			})

			return tc
		}

		registerBaseSpecs(t, getCtx)

		t.Run("non-ARG variables ignore builtin values", func(t *testing.T) {
			t.Parallel()

			tc := getCtx(t)
			name := "EARTHLY_VERSION"
			_, ok := tc.coll.Get(name, variables.WithActive())
			require.False(t, ok)

			_, _, err := tc.coll.DeclareVar("EARTHLY_VERSION")
			require.NoError(t, err)

			v, ok := tc.coll.Get(name, variables.WithActive())

			require.True(t, ok)
			require.Empty(t, v)
		})
	})
}

func TestCollectionExpandOld(t *testing.T) {
	t.Parallel()

	// Each subtest gets its own Collection: effective() fills its cache lazily without a lock.
	newColl := func(t *testing.T) *variables.Collection {
		t.Helper()

		f, _, err := features.Get(&earthfile.Version{Args: []string{"0.7"}})
		require.NoError(t, err)
		_, err = f.ProcessFlags()
		require.NoError(t, err)

		overriding := variables.NewScope()
		overriding.Add("FOO", "bar", variables.WithActive())

		return variables.NewCollection(variables.NewCollectionOpt{
			PlatformResolver: platutil.NewResolver(specs.Platform{OS: "linux", Architecture: "amd64"}),
			OverridingVars:   overriding,
			Features:         f,
		})
	}

	tests := []struct {
		name string
		word string
		want string
	}{
		{name: "plain", word: "$FOO", want: "bar"},
		{name: "braced", word: "x-${FOO}-y", want: "x-bar-y"},
		{name: "default for unset", word: "${MISSING:-dflt}", want: "dflt"},
		{name: "unset expands empty", word: "a$MISSING", want: "a"},
		{name: "escaped", word: `\$FOO`, want: "$FOO"},
		{name: "no shelling out", word: "$(echo hi)", want: "$(echo hi)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, newColl(t).ExpandOld(tt.word))
		})
	}
}

func TestCollectionExpandHeredoc(t *testing.T) {
	t.Parallel()

	newColl := func(t *testing.T) *variables.Collection {
		t.Helper()

		f, _, err := features.Get(&earthfile.Version{Args: []string{"0.8"}})
		require.NoError(t, err)
		_, err = f.ProcessFlags()
		require.NoError(t, err)

		overriding := variables.NewScope()
		overriding.Add("FOO", "bar", variables.WithActive())
		overriding.Add("foo", "lower", variables.WithActive())

		return variables.NewCollection(variables.NewCollectionOpt{
			PlatformResolver: platutil.NewResolver(specs.Platform{OS: "linux", Architecture: "amd64"}),
			OverridingVars:   overriding,
			Features:         f,
		})
	}

	tests := []struct {
		name        string
		word        string
		want        string
		errContains string
		wantErr     bool
	}{
		{name: "double quotes preserved", word: "\"quotes in file\"\n", want: "\"quotes in file\"\n"},
		{name: "single quotes preserved and var inside single quotes expands", word: "'$FOO'\n", want: "'bar'\n"},
		{name: "backslash newline unescapes", word: "\\\n", want: "\n"},
		{name: "double backslash collapses to single backslash", word: "\\\\\n", want: "\\\n"},
		{name: "escaped dollar preserved as literal", word: "\\$\n\\$FOO\n", want: "$\n$FOO\n"},
		{name: "shell-out syntax stays literal", word: "$(CC) $((1+2))\n", want: "$(CC) $((1+2))\n"},
		{name: "escaped plus handled via dockerfile rules", word: "\\+foo \\\\+bar\n", want: "+foo \\+bar\n"},
		{name: "active variable and braced modifier expand", word: "$FOO ${FOO} ${MISSING:-dflt}\n", want: "bar bar dflt\n"},
		{name: "variable lookup is case-sensitive", word: "$foo $FOO ${foo} ${FOO} $Foo\n", want: "lower bar lower bar \n"},
		{name: "unset variable expands empty", word: "a$MISSING\n", want: "a\n"},
		{name: "CRLF preserved", word: "k=$FOO\r\n", want: "k=bar\r\n"},
		{
			name:        "unset required parameter returns error",
			word:        "${MISSING:?required}\n",
			wantErr:     true,
			errContains: "required",
		},
		{
			name:    "unclosed parameter brace returns error",
			word:    "${FOO\n",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := newColl(t).ExpandHeredoc(tt.word)
			if tt.wantErr {
				require.Error(t, err)

				if tt.errContains != "" {
					require.Contains(t, err.Error(), tt.errContains)
				}

				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}
