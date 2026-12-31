package variables_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/EarthBuild/earthbuild/features"
	"github.com/EarthBuild/earthbuild/internal/earthfile"
	"github.com/EarthBuild/earthbuild/util/platutil"
	"github.com/EarthBuild/earthbuild/variables"
	specs "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func FuzzExpandHeredoc(f *testing.F) {
	ftrs, _, err := features.Get(&earthfile.Version{Args: []string{"0.8"}})
	require.NoError(f, err)
	_, err = ftrs.ProcessFlags()
	require.NoError(f, err)

	overriding := variables.NewScope()
	overriding.Add("FOO", "bar", variables.WithActive())
	overriding.Add("EMPTY", "", variables.WithActive())
	overriding.Add("USD", "$LITERAL", variables.WithActive())
	overriding.Add("QUOTED", `"a'b"`, variables.WithActive())

	coll := variables.NewCollection(variables.NewCollectionOpt{
		PlatformResolver: platutil.NewResolver(specs.Platform{OS: "linux", Architecture: "amd64"}),
		OverridingVars:   overriding,
		Features:         ftrs,
	})
	// Warm effectiveCache once before entering f.Fuzz so reads stay lock-free.
	_, _ = coll.Get("FOO", variables.WithActive())

	for _, seed := range []string{
		"",
		"$FOO",
		"${FOO}",
		"$MISSING",
		"$EMPTY",
		"$USD",
		"$QUOTED",
		`'$FOO' "$FOO"`,
		"$(echo hi)",
		`\$FOO \\ $FOO`,
		"\x00$FOO\r\n",
		"\xff",
		"${MISSING:?err}",
		"${FOO",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, in string) {
		out1, err1 := coll.ExpandHeredoc(in)
		out2, err2 := coll.ExpandHeredoc(in)

		assert.Equal(t, err1 != nil, err2 != nil, "non-deterministic error for %q", in)
		assert.Equal(t, out1, out2, "non-deterministic output for %q", in)

		if err1 == nil && utf8.ValidString(in) && !strings.ContainsAny(in, `$`+`\`) {
			assert.Equal(t, in, out1, "input without $ or \\ modified: %q -> %q", in, out1)
		}
	})
}
