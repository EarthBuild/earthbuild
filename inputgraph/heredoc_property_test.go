package inputgraph

import (
	"encoding/hex"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/quick"

	"github.com/EarthBuild/earthbuild/internal/earthfile"
	"github.com/EarthBuild/earthbuild/util/buildkitskipper/hasher"
	"github.com/stretchr/testify/require"
)

type heredocCmdSample struct {
	cmd earthfile.Command
}

func randValidUTF8(r *rand.Rand, maxRunes int) string {
	n := r.Intn(maxRunes + 1)
	if n == 0 {
		return ""
	}

	var b strings.Builder

	b.Grow(n)

	for range n {
		switch r.Intn(5) {
		case 0:
			// ASCII including control chars, quotes, and backslashes.
			b.WriteRune(r.Int31n(0x80))
		case 1:
			b.WriteRune('a' + r.Int31n(26))
		case 2:
			// BMP below UTF-16 surrogates.
			b.WriteRune(r.Int31n(0xD800))
		case 3:
			// BMP above UTF-16 surrogates.
			b.WriteRune(0xE000 + r.Int31n(0x10000-0xE000))
		default:
			// Supplementary plane.
			b.WriteRune(0x10000 + r.Int31n(0x110000-0x10000))
		}
	}

	return b.String()
}

func (heredocCmdSample) Generate(r *rand.Rand, size int) reflect.Value {
	maxLen := min(max(size, 1), 16)

	argCount := r.Intn(4)
	args := make([]string, argCount)

	for i := range args {
		args[i] = randValidUTF8(r, maxLen)
	}

	heredocCount := 1 + r.Intn(4)
	heredocs := make([]earthfile.Heredoc, heredocCount)

	for i := range heredocs {
		heredocs[i] = earthfile.Heredoc{
			Name:    randValidUTF8(r, maxLen),
			Content: randValidUTF8(r, maxLen*2),
			SourceLocation: earthfile.SourceLocation{
				File:        randValidUTF8(r, maxLen),
				StartLine:   r.Intn(1000),
				StartColumn: r.Intn(200),
				EndLine:     r.Intn(1000),
				EndColumn:   r.Intn(200),
			},
			FileDescriptor: r.Uint32(),
			Chomp:          r.Intn(2) == 1,
			Expand:         r.Intn(2) == 1,
		}
	}

	sample := heredocCmdSample{
		cmd: earthfile.Command{
			Name:     earthfile.CmdRun,
			Args:     args,
			Heredocs: heredocs,
			SourceLocation: earthfile.SourceLocation{
				File:        randValidUTF8(r, maxLen),
				StartLine:   r.Intn(1000),
				StartColumn: r.Intn(200),
				EndLine:     r.Intn(1000),
				EndColumn:   r.Intn(200),
			},
			ExecMode: r.Intn(2) == 1,
		},
	}

	return reflect.ValueOf(sample)
}

func hashCommandForTest(cmd earthfile.Command) string {
	l := &loader{hasher: hasher.New()}
	l.hashCommand(cmd)

	return hex.EncodeToString(l.hasher.GetHash())
}

func TestHashCommandHeredocProperties(t *testing.T) {
	t.Parallel()

	cfg := &quick.Config{
		//nolint:gosec // G404 false positive: testing/quick.Config.Rand requires *math/rand.Rand; fixed seed avoids CI flake.
		Rand:     rand.New(rand.NewSource(42)),
		MaxCount: 200,
	}

	err := quick.Check(func(s heredocCmdSample) bool {
		base := s.cmd
		baseHash := hashCommandForTest(base)

		// Deterministic across repeated calls.
		if hashCommandForTest(base) != baseHash {
			return false
		}

		// nil and empty Heredocs slice hash identically.
		nilCmd := base.Clone()
		nilCmd.Heredocs = nil

		emptyCmd := base.Clone()
		emptyCmd.Heredocs = []earthfile.Heredoc{}

		if hashCommandForTest(nilCmd) != hashCommandForTest(emptyCmd) {
			return false
		}

		// Mutating SourceLocation on command or any heredoc does not change hash.
		locCmd := base.Clone()
		locCmd.SourceLocation.StartLine++
		locCmd.SourceLocation.File += "x"

		for i := range locCmd.Heredocs {
			locCmd.Heredocs[i].SourceLocation.StartLine++
			locCmd.Heredocs[i].SourceLocation.File += "x"
		}

		if hashCommandForTest(locCmd) != baseHash {
			return false
		}

		// Mutating any single field of any heredoc changes the hash.
		for i := range base.Heredocs {
			mut := base.Clone()
			mut.Heredocs = slices.Clone(base.Heredocs)
			mut.Heredocs[i].Name += "x"

			if hashCommandForTest(mut) == baseHash {
				return false
			}

			mut = base.Clone()
			mut.Heredocs = slices.Clone(base.Heredocs)
			mut.Heredocs[i].Content += "x"

			if hashCommandForTest(mut) == baseHash {
				return false
			}

			mut = base.Clone()
			mut.Heredocs = slices.Clone(base.Heredocs)
			mut.Heredocs[i].FileDescriptor++

			if hashCommandForTest(mut) == baseHash {
				return false
			}

			mut = base.Clone()
			mut.Heredocs = slices.Clone(base.Heredocs)
			mut.Heredocs[i].Chomp = !mut.Heredocs[i].Chomp

			if hashCommandForTest(mut) == baseHash {
				return false
			}

			mut = base.Clone()
			mut.Heredocs = slices.Clone(base.Heredocs)
			mut.Heredocs[i].Expand = !mut.Heredocs[i].Expand

			if hashCommandForTest(mut) == baseHash {
				return false
			}
		}

		return true
	}, cfg)
	require.NoError(t, err)
}
