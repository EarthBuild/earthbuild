package inputgraph

import (
	"encoding/hex"
	"math"
	"testing"
	"unicode/utf8"

	"github.com/EarthBuild/earthbuild/internal/earthfile"
	"github.com/EarthBuild/earthbuild/util/buildkitskipper/hasher"
	"github.com/stretchr/testify/assert"
)

func hashCommandForTest(cmd earthfile.Command) string {
	l := &loader{hasher: hasher.New()}
	l.hashCommand(cmd)

	return hex.EncodeToString(l.hasher.GetHash())
}

func FuzzHashCommandHeredoc(f *testing.F) {
	seeds := []struct {
		cmdName      string
		arg          string
		h1Name       string
		h1Content    string
		h2Name       string
		h2Content    string
		h1FD         uint32
		execMode     bool
		h1Chomp      bool
		h1Expand     bool
		extraHeredoc bool
	}{
		{
			cmdName:   string(earthfile.CmdRun),
			arg:       "sh",
			execMode:  false,
			h1Name:    "EOF",
			h1Content: "echo café\n",
			h1FD:      0,
			h1Chomp:   false,
			h1Expand:  true,
		},
		{
			cmdName:      string(earthfile.CmdRun),
			arg:          "cat",
			execMode:     true,
			h1Name:       "IN1",
			h1Content:    "\tline über\n",
			h1FD:         3,
			h1Chomp:      true,
			h1Expand:     false,
			extraHeredoc: true,
			h2Name:       "IN2",
			h2Content:    "second café\r\n",
		},
		{
			cmdName:   string(earthfile.CmdCopy),
			arg:       "/etc/café.conf",
			execMode:  false,
			h1Name:    "café.conf",
			h1Content: "key=über\n",
			h1FD:      math.MaxUint32,
			h1Chomp:   true,
			h1Expand:  true,
		},
		{
			cmdName:      string(earthfile.CmdCopy),
			arg:          "/dest/",
			execMode:     true,
			h1Name:       "a.txt",
			h1Content:    "",
			h1FD:         1,
			h1Chomp:      false,
			h1Expand:     false,
			extraHeredoc: true,
			h2Name:       "b.txt",
			h2Content:    "\x00\xff",
		},
	}

	for _, s := range seeds {
		f.Add(
			s.cmdName,
			s.arg,
			s.execMode,
			s.h1Name,
			s.h1Content,
			s.h1FD,
			s.h1Chomp,
			s.h1Expand,
			s.extraHeredoc,
			s.h2Name,
			s.h2Content,
		)
	}

	f.Fuzz(func(
		t *testing.T,
		cmdName, arg string,
		execMode bool,
		h1Name, h1Content string,
		h1FD uint32,
		h1Chomp, h1Expand bool,
		extraHeredoc bool,
		h2Name, h2Content string,
	) {
		if !utf8.ValidString(arg) {
			return
		}

		heredocs := []earthfile.Heredoc{
			{
				Name:           h1Name,
				Content:        h1Content,
				FileDescriptor: h1FD,
				Chomp:          h1Chomp,
				Expand:         h1Expand,
				SourceLocation: earthfile.SourceLocation{
					File:        "Earthfile",
					StartLine:   10,
					StartColumn: 5,
					EndLine:     12,
					EndColumn:   3,
				},
			},
		}

		if extraHeredoc {
			heredocs = append(heredocs, earthfile.Heredoc{
				Name:           h2Name,
				Content:        h2Content,
				FileDescriptor: h1FD ^ 1,
				Chomp:          !h1Chomp,
				Expand:         !h1Expand,
				SourceLocation: earthfile.SourceLocation{
					File:        "Earthfile",
					StartLine:   13,
					StartColumn: 1,
					EndLine:     15,
					EndColumn:   3,
				},
			})
		}

		base := earthfile.Command{
			Name:     earthfile.Cmd(cmdName),
			Args:     []string{arg},
			Heredocs: heredocs,
			ExecMode: execMode,
			SourceLocation: earthfile.SourceLocation{
				File:        "Earthfile",
				StartLine:   9,
				StartColumn: 5,
				EndLine:     15,
				EndColumn:   3,
			},
		}
		baseHash := hashCommandForTest(base)

		// 1. Determinism.
		assert.Equal(t, baseHash, hashCommandForTest(base), "hash must be deterministic")

		// 2. nil and empty Heredocs slice hash identically.
		nilCmd := base.Clone()
		nilCmd.Heredocs = nil

		emptyCmd := base.Clone()
		emptyCmd.Heredocs = []earthfile.Heredoc{}

		assert.Equal(t, hashCommandForTest(nilCmd), hashCommandForTest(emptyCmd),
			"nil and empty Heredocs must hash identically")

		// 3. Mutating SourceLocation on command or any heredoc does not change the hash.
		locCmd := base.Clone()
		locCmd.SourceLocation.StartLine++
		locCmd.SourceLocation.File += "x"

		for i := range locCmd.Heredocs {
			locCmd.Heredocs[i].SourceLocation.StartLine++
			locCmd.Heredocs[i].SourceLocation.File += "x"
		}

		assert.Equal(t, baseHash, hashCommandForTest(locCmd), "SourceLocation mutation must not change hash")

		// 4. Mutating any single field of any heredoc changes the hash.
		for i := range base.Heredocs {
			mut := base.Clone()
			mut.Heredocs[i].Name += "x"
			assert.NotEqual(t, baseHash, hashCommandForTest(mut), "heredoc[%d].Name mutation must change hash", i)

			mut = base.Clone()
			mut.Heredocs[i].Content += "x"
			assert.NotEqual(t, baseHash, hashCommandForTest(mut), "heredoc[%d].Content mutation must change hash", i)

			mut = base.Clone()
			mut.Heredocs[i].FileDescriptor++
			assert.NotEqual(t, baseHash, hashCommandForTest(mut), "heredoc[%d].FileDescriptor mutation must change hash", i)

			mut = base.Clone()
			mut.Heredocs[i].Chomp = !mut.Heredocs[i].Chomp
			assert.NotEqual(t, baseHash, hashCommandForTest(mut), "heredoc[%d].Chomp mutation must change hash", i)

			mut = base.Clone()
			mut.Heredocs[i].Expand = !mut.Heredocs[i].Expand
			assert.NotEqual(t, baseHash, hashCommandForTest(mut), "heredoc[%d].Expand mutation must change hash", i)
		}
	})
}
