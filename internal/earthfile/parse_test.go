package earthfile

import (
	"encoding/json/v2"
	"os"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse_Statements(t *testing.T) {
	t.Parallel()

	tests := []struct {
		check     func(*require.Assertions, Tree, error)
		note      string
		earthfile string
	}{
		{
			note: "it parses SET commands",
			earthfile: `
VERSION 0.7

foo:
    LET foo = bar
    SET foo = baz
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				foo := s.Targets[0]
				r.Len(foo.Recipe, 2)
				set := foo.Recipe[1]
				r.NotNil(set.Command)
				r.Equal(CmdSet, set.Command.Name)
				r.Equal([]string{"foo", "=", "baz"}, set.Command.Args)
			},
		},
		{
			note: "it parses RUN commands with heredocs",
			earthfile: `
VERSION 0.8

build:
    RUN <<EOF
    set -e
    apk update
EOF
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				b := s.Targets[0]
				r.Len(b.Recipe, 1)
				run := b.Recipe[0]
				r.NotNil(run.Command)
				r.Equal(CmdRun, run.Command.Name)
				r.Equal([]string{"<<EOF"}, run.Command.Args)
				r.Len(run.Command.Heredocs, 1)
				r.Equal("EOF", run.Command.Heredocs[0].Name)
				r.Equal("    set -e\n    apk update\n", run.Command.Heredocs[0].Content)
				r.False(run.Command.Heredocs[0].Chomp)
				r.True(run.Command.Heredocs[0].Expand)
			},
		},
		{
			note: "it parses RUN commands with custom interpreter and tab-chomping heredoc preserving raw tabs",
			earthfile: `
VERSION 0.8

build:
    RUN python3 <<-EOF
	import json
	print("hello")
	EOF
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				b := s.Targets[0]
				r.Len(b.Recipe, 1)
				run := b.Recipe[0]
				r.NotNil(run.Command)
				r.Equal(CmdRun, run.Command.Name)
				r.Equal([]string{"python3", "<<-EOF"}, run.Command.Args)
				r.Len(run.Command.Heredocs, 1)
				r.Equal("EOF", run.Command.Heredocs[0].Name)
				r.Equal("\timport json\n\tprint(\"hello\")\n", run.Command.Heredocs[0].Content)
				r.True(run.Command.Heredocs[0].Chomp)
				r.True(run.Command.Heredocs[0].Expand)
			},
		},
		{
			note: "it parses COPY commands with heredocs",
			earthfile: `
VERSION 0.8

build:
    COPY <<'EOF' /etc/app/config.json
    {"key": "value"}
EOF
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				b := s.Targets[0]
				r.Len(b.Recipe, 1)
				cp := b.Recipe[0]
				r.NotNil(cp.Command)
				r.Equal(CmdCopy, cp.Command.Name)
				r.Equal([]string{"<<'EOF'", "/etc/app/config.json"}, cp.Command.Args)
				r.Len(cp.Command.Heredocs, 1)

				wantContent := "    {\"key\": \"value\"}\n"

				r.Equal("EOF", cp.Command.Heredocs[0].Name)
				r.Equal(wantContent, cp.Command.Heredocs[0].Content)
				r.False(cp.Command.Heredocs[0].Expand)
			},
		},
		{
			note: "it parses COPY commands with chained heredocs",
			earthfile: `
VERSION 0.8

build:
    COPY <<EOF1 <<EOF2 /dest
file 1
EOF1
file 2
EOF2
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				b := s.Targets[0]
				r.Len(b.Recipe, 1)
				cp := b.Recipe[0]
				r.NotNil(cp.Command)
				r.Equal(CmdCopy, cp.Command.Name)
				r.Equal([]string{"<<EOF1", "<<EOF2", "/dest"}, cp.Command.Args)
				r.Len(cp.Command.Heredocs, 2)
				r.Equal("EOF1", cp.Command.Heredocs[0].Name)
				r.Equal("file 1\n", cp.Command.Heredocs[0].Content)
				r.Equal("EOF2", cp.Command.Heredocs[1].Name)
				r.Equal("file 2\n", cp.Command.Heredocs[1].Content)
			},
		},
		{
			note: "it rejects COPY when destination is a heredoc",
			earthfile: `
VERSION 0.8

build:
    COPY /foo <<EOF
    content
EOF
`,
			check: func(r *require.Assertions, _ Tree, err error) {
				r.Error(err)
				r.Contains(err.Error(), "COPY cannot accept a heredoc as a destination")
			},
		},
		{
			note: "it ignores heredoc-like syntax on non-RUN/COPY and exec-form commands",
			earthfile: `
VERSION 0.8

build:
    WORKDIR <<EOF
    CMD ["echo", "<<EOF"]
    ENTRYPOINT ["app", "<<banner>>"]
    VOLUME ["<<vol>>"]
    LABEL msg=<<hello>>
    RUN ["<<EOF"]
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				recipe := s.Targets[0].Recipe
				r.Len(recipe, 6)

				r.Equal(CmdWorkdir, recipe[0].Command.Name)
				r.Equal([]string{"<<EOF"}, recipe[0].Command.Args)
				r.Empty(recipe[0].Command.Heredocs)

				r.Equal(CmdCmd, recipe[1].Command.Name)
				r.True(recipe[1].Command.ExecMode)
				r.Equal([]string{"echo", "<<EOF"}, recipe[1].Command.Args)
				r.Empty(recipe[1].Command.Heredocs)

				r.Equal(CmdEntrypoint, recipe[2].Command.Name)
				r.True(recipe[2].Command.ExecMode)
				r.Equal([]string{"app", "<<banner>>"}, recipe[2].Command.Args)
				r.Empty(recipe[2].Command.Heredocs)

				r.Equal(CmdVolume, recipe[3].Command.Name)
				r.True(recipe[3].Command.ExecMode)
				r.Equal([]string{"<<vol>>"}, recipe[3].Command.Args)
				r.Empty(recipe[3].Command.Heredocs)

				r.Equal(CmdLabel, recipe[4].Command.Name)
				r.Equal([]string{"msg", "=", "<<hello>>"}, recipe[4].Command.Args)
				r.Empty(recipe[4].Command.Heredocs)

				r.Equal(CmdRun, recipe[5].Command.Name)
				r.True(recipe[5].Command.ExecMode)
				r.Equal([]string{"<<EOF"}, recipe[5].Command.Args)
				r.Empty(recipe[5].Command.Heredocs)
			},
		},
		{
			note: "it parses ARG with heredoc-like syntax as a regular argument",
			earthfile: `
VERSION 0.8

build:
    ARG X=<<EOF
    RUN echo $X
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				r.Len(s.Targets[0].Recipe, 2)
				argCmd := s.Targets[0].Recipe[0].Command
				r.NotNil(argCmd)
				r.Equal(CmdArg, argCmd.Name)
				r.Empty(argCmd.Heredocs)
			},
		},
		{
			note: "it parses RUN with arithmetic shift inside $((...)) or non-digit prefix without triggering heredocs",
			earthfile: `
VERSION 0.8

build:
    RUN echo $((1<<2)) a<<2
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				r.Len(s.Targets[0].Recipe, 1)
				runCmd := s.Targets[0].Recipe[0].Command
				r.NotNil(runCmd)
				r.Equal(CmdRun, runCmd.Name)
				r.Equal([]string{"echo", "$((1<<2))", "a<<2"}, runCmd.Args)
				r.Empty(runCmd.Heredocs)
			},
		},
		{
			note: "it parses IF with shift operator without triggering heredocs",
			earthfile: `
VERSION 0.8

build:
    IF [ 1<<2 -eq 4 ]
        RUN echo ok
    END
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
			},
		},
		{
			note:      "it rejects unterminated heredoc at EOF without newline",
			earthfile: "VERSION 0.8\n\nbuild:\n    RUN <<EOF",
			check: func(r *require.Assertions, _ Tree, err error) {
				r.Error(err)
				r.Contains(err.Error(), "unterminated heredoc")
			},
		},
		{
			note: "it parses LET commands",
			earthfile: `
VERSION 0.7

LET foo = bar

foo:
    LET bacon = eggs
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.BaseRecipe, 1)
				global := s.BaseRecipe[0]
				r.NotNil(global.Command)
				r.Equal(CmdLet, global.Command.Name)
				r.Equal([]string{"foo", "=", "bar"}, global.Command.Args)
				r.Len(s.Targets, 1)
				foo := s.Targets[0]
				r.Len(foo.Recipe, 1)
				let := foo.Recipe[0]
				r.NotNil(let.Command)
				r.Equal(CmdLet, let.Command.Name)
				r.Equal([]string{"bacon", "=", "eggs"}, let.Command.Args)
			},
		},
		{
			note: "it safely ignores comments outside of documentation",
			earthfile: `
# this is an early comment.

# VERSION does not get documentation.
VERSION 0.6 # Trailing comments do not cause parsing errors at the top level
WORKDIR /tmp

# a comment before an IF or a FOR does not cause parser errors
IF foo
    RUN echo foo
END

bar:

baz:
    # comments in an otherwise empty target should be
    # ignored.

# foo - Comments between targets should not be parsed as
# documentation, even if they start with the target's name.

foo: # inline  comments do not consume newlines
    # RUN does not get documentation.
    RUN echo foo

    ARG foo=bar # inline comments should also be ignored.

    # Lonely comment blocks in
    # targets should be ignored.

    # Even if they don't have a trailing newline.`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 3)
				foo := s.Targets[2]
				r.Equal("foo", foo.Name)
				r.Empty(foo.Docs)
			},
		},
		{
			note: "targets with leading whitespace cause errors",
			earthfile: `
VERSION 0.6

  foo:
    RUN echo foo
`,
			check: func(r *require.Assertions, _ Tree, err error) {
				r.Error(err)
				r.ErrorContains(err, "must start at the beginning of the line")
			},
		},
		{
			note: "it parses a basic target",
			earthfile: `
VERSION 0.6

foo:
    RUN echo foo
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Version.Args, 1)
				r.Equal("0.6", s.Version.Args[0])
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Equal("foo", target.Name)
				r.Len(target.Recipe, 1)
				recipe := target.Recipe[0]
				r.NotNil(recipe.Command)
				r.Equal(CmdRun, recipe.Command.Name)
				r.Equal([]string{"echo", "foo"}, recipe.Command.Args)
			},
		},
		{
			note: "nested quotes inside of shellouts do not break parent quotes",
			earthfile: `
VERSION 0.6

foo:
    RUN echo "$(echo "foo     bar")"
    ENV FOO="$(echo "foo     bar")"
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Equal("foo", target.Name)
				r.Len(target.Recipe, 2)
				run := target.Recipe[0]
				r.NotNil(run.Command)
				r.Equal(CmdRun, run.Command.Name)
				r.Equal([]string{"echo", `"$(echo "foo     bar")"`}, run.Command.Args)

				env := target.Recipe[1]
				r.Equal(CmdEnv, env.Command.Name)
				r.Equal([]string{"FOO", "=", `"$(echo "foo     bar")"`}, env.Command.Args)
			},
		},
		{
			note: "nested shellouts inside of shellouts do not break parent shellouts",
			earthfile: `
VERSION 0.6

foo:
    RUN echo $(echo $(echo -n foo) $(echo -n bar))
    ENV FOO=$(echo $(echo -n foo) $(echo -n bar))
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Equal("foo", target.Name)
				r.Len(target.Recipe, 2)
				run := target.Recipe[0]
				r.NotNil(run.Command)
				r.Equal(CmdRun, run.Command.Name)
				r.Equal([]string{"echo", "$(echo $(echo -n foo) $(echo -n bar))"}, run.Command.Args)

				env := target.Recipe[1]
				r.Equal(CmdEnv, env.Command.Name)
				r.Equal([]string{"FOO", "=", "$(echo $(echo -n foo) $(echo -n bar))"}, env.Command.Args)
			},
		},
		{
			note: "nested parens inside of quotes do not break parent shellouts",
			earthfile: `
VERSION 0.6

foo:
    ARG foo = "$(echo "()")"
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Equal("foo", target.Name)
				r.Len(target.Recipe, 1)
				run := target.Recipe[0]
				r.NotNil(run.Command)
				r.Equal(CmdArg, run.Command.Name)
				r.Equal([]string{"foo", "=", `"$(echo "()")"`}, run.Command.Args)
			},
		},
		{
			note: "ENV and ARG values retain inner whitespace",
			earthfile: `
VERSION 0.6

foo:
    ARG foo = $ ( foo )
    ENV foo = $ ( foo )
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Equal("foo", target.Name)
				r.Len(target.Recipe, 2)
				arg := target.Recipe[0]
				r.NotNil(arg.Command)
				r.Equal(CmdArg, arg.Command.Name)
				r.Equal([]string{"foo", "=", "$ ( foo )"}, arg.Command.Args)

				env := target.Recipe[1]
				r.Equal(CmdEnv, env.Command.Name)
				r.Equal([]string{"foo", "=", "$ ( foo )"}, env.Command.Args)
			},
		},
		{
			note: "it successfully parses unindented comments mid-recipe",
			earthfile: `
VERSION 0.7

foo:
    RUN some_command
# Comment regarding something
    SAVE ARTIFACT /stuff
`,
			check: func(r *require.Assertions, _ Tree, err error) {
				r.NoError(err)
			},
		},
		{
			note: "it parses target documentation",
			earthfile: `
VERSION 0.6

# foo echoes 'foo'
foo:
    RUN echo foo
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Equal("foo", target.Name)
				r.Equal("foo echoes 'foo'\n", target.Docs)
			},
		},
		{
			note: "it respects leading whitespace in documentation",
			earthfile: `
VERSION 0.7

# foo outputs formatted JSON
#
# Sample output:
#
#     $ earth +foo --json='{"a":"b","c":"d"}'
#     {
#         "a": "b",
#         "c": "d"
#     }
foo:
    ARG json
    RUN echo $json | jq .
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Equal("foo", target.Name)
				r.Equal(`foo outputs formatted JSON

Sample output:

    $ earth +foo --json='{"a":"b","c":"d"}'
    {
        "a": "b",
        "c": "d"
    }
`, target.Docs)
			},
		},
		{
			note: "it parses documentation on later targets",
			earthfile: `
VERSION 0.6

bar:
    RUN echo bar

# foo echoes 'foo'
foo:
    RUN echo foo
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 2)
				target := s.Targets[1]
				r.Equal("foo", target.Name)
				r.Equal("foo echoes 'foo'\n", target.Docs)
			},
		},
		{
			note: "it parses multiline documentation",
			earthfile: `
VERSION 0.6

# foo echoes 'foo'
#
# and that's all.
foo:
    RUN echo foo
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Equal("foo", target.Name)
				r.Equal("foo echoes 'foo'\n\nand that's all.\n", target.Docs)
			},
		},
		{
			note: "it does not parse comments with empty lines after them as documentation",
			earthfile: `
VERSION 0.6

# foo echoes 'foo'

foo:
    RUN echo foo
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Equal("foo", target.Name)
				r.Empty(target.Docs)
			},
		},
		{
			note: "it does not check the comment against the target name",
			earthfile: `
VERSION 0.6

# echoes 'foo'
foo:
    RUN echo foo
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Equal("foo", target.Name)
				r.Equal("echoes 'foo'\n", target.Docs)
			},
		},
		{
			note: "it skips comments that have different indentation",
			earthfile: `
VERSION 0.6

foo:
    RUN echo foo
    # this is a trailing comment in foo
# bar is a documented target
bar:
    RUN echo bar
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 2)
				target := s.Targets[1]
				r.Equal("bar", target.Name)
				r.Equal("bar is a documented target\n", target.Docs)
			},
		},
		{
			note: "it does not treat comments in otherwise-empty targets as documentation for the next target",
			earthfile: `
VERSION 0.7


foo:
    # bar is not a documentation line

bar:
    RUN echo bar
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 2)
				target := s.Targets[1]
				r.Equal("bar", target.Name)
				r.Empty(target.Docs)
			},
		},
		{
			note: "it parses documentation on ARGs",
			earthfile: `
VERSION 0.6

foo:
    # foo is the argument that will be echoed
    ARG foo = bar
    RUN echo $foo
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Len(target.Recipe, 2)
				arg := target.Recipe[0]
				r.NotNil(arg.Command)
				r.Equal(CmdArg, arg.Command.Name)
				r.Equal("foo is the argument that will be echoed\n", arg.Command.Docs)
			},
		},
		{
			note: "it parses multiline documentation on global ARGs",
			earthfile: `
VERSION 0.7
FROM alpine:3.18

# globalArg is a documented global arg
# with multiple lines.
ARG --global globalArg
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.BaseRecipe, 2)
				arg := s.BaseRecipe[1]
				r.NotNil(arg.Command)
				r.Equal(CmdArg, arg.Command.Name)
				r.Equal("globalArg is a documented global arg\nwith multiple lines.\n", arg.Command.Docs)
			},
		},
		{
			note: "it parses ARG with --description flag",
			earthfile: `
VERSION 0.8

build:
    ARG --description="Environment stage (dev, staging, prod)" ENV=prod
    ARG --required --description="Database connection URL" DB_URL
    ARG --description='Single-quoted description' SINGLE_QUOTED="default"
    ARG --description=issue#765 HASH_ARG=val
    FROM alpine:3.18
    RUN echo "Building for ${ENV}"
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Len(target.Recipe, 6)

				arg0 := target.Recipe[0]
				r.NotNil(arg0.Command)
				r.Equal(CmdArg, arg0.Command.Name)
				r.Equal(
					[]string{`--description="Environment stage (dev, staging, prod)"`, "ENV", "=", "prod"},
					arg0.Command.Args,
				)

				arg1 := target.Recipe[1]
				r.NotNil(arg1.Command)
				r.Equal(CmdArg, arg1.Command.Name)
				r.Equal(
					[]string{"--required", `--description="Database connection URL"`, "DB_URL"},
					arg1.Command.Args,
				)

				arg2 := target.Recipe[2]
				r.NotNil(arg2.Command)
				r.Equal(CmdArg, arg2.Command.Name)
				r.Equal(
					[]string{"--description='Single-quoted description'", "SINGLE_QUOTED", "=", "\"default\""},
					arg2.Command.Args,
				)

				arg3 := target.Recipe[3]
				r.NotNil(arg3.Command)
				r.Equal(CmdArg, arg3.Command.Name)
				r.Equal(
					[]string{"--description=issue#765", "HASH_ARG", "=", "val"},
					arg3.Command.Args,
				)
			},
		},
		{
			note: "it parses documentation on SAVE ARTIFACT",
			earthfile: `
VERSION 0.6

foo:
    RUN echo foo > bar.txt
    # bar.txt will contain the output of this target
    SAVE ARTIFACT bar.txt
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Len(target.Recipe, 2)
				arg := target.Recipe[1]
				r.NotNil(arg.Command)
				r.Equal(CmdSaveArtifact, arg.Command.Name)
				r.Equal("bar.txt will contain the output of this target\n", arg.Command.Docs)
			},
		},
		{
			note: "it parses documentation on SAVE IMAGE",
			earthfile: `
VERSION 0.6

foo:
    RUN echo foo > bar.txt
    # foo is an image that contains a bar.txt file
    SAVE IMAGE foo
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Len(target.Recipe, 2)
				arg := target.Recipe[1]
				r.NotNil(arg.Command)
				r.Equal(CmdSaveImage, arg.Command.Name)
				r.Equal("foo is an image that contains a bar.txt file\n", arg.Command.Docs)
			},
		},
		{
			note: "complex character sequences in single quotes",
			earthfile: `VERSION 0.8

target:
  RUN find . -type f -iname '*.md' | xargs -n 1 sed -i 's/{[^}]*}//g'
  RUN find . -type f -iname '*.md' | xargs vale --config /etc/vale/vale.ini --output line --minAlertLevel error
`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				r.Len(s.Targets[0].Recipe, 2)
			},
		},
		{
			note: "regression test for single-quoted #",
			earthfile: `VERSION 0.8

test:
    FROM debian:9
    RUN set -x \
     && sed -i \
            -e 's, universe multiverse, universe # multiverse,' \
            /etc/apt/sources.list
    SAVE IMAGE --push blah`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Len(target.Recipe, 3)
				// Confirm that the single-quoted string is intact
				r.Contains(target.Recipe[1].Command.Args, `'s, universe multiverse, universe # multiverse,'`)
			},
		},
		{
			note: "regression test for escaped # in $()",
			earthfile: `VERSION 0.8

thebug:
    FROM alpine:3.24.0
    ARG myarg=$(echo "a#b#c" | cut -f2 -d\#)
    RUN touch /some-file
    RUN echo "myarg is \"$myarg\""
    RUN test -f /some-file`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Len(target.Recipe, 5)
				// Confirm that the escaped expression is intact
				r.Contains(target.Recipe[1].Command.Args, `$(echo "a#b#c" | cut -f2 -d\#)`)
			},
		},
		{
			note: "regression test for single-quoted string in shell expression",
			earthfile: `VERSION 0.8
FROM alpine:3.24.0

arg-plain:
    ARG val=$(echo run | tr -d '"')
    RUN echo $val`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Len(target.Recipe, 2)
				// Confirm that the single-quoted string is intact
				r.Contains(target.Recipe[0].Command.Args, `$(echo run | tr -d '"')`)
			},
		},
		{
			note: "regression test for single-quoted string in RUN",
			earthfile: `VERSION 0.8
FROM alpine:3.24.0

run-plain:
    RUN echo run | tr -d '"'`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Len(target.Recipe, 1)
			},
		},
		{
			note: "regression test for escaped double-quoted strings in shell expression",
			earthfile: `VERSION 0.8
FROM alpine:3.24.0

arg-esc:
    ARG val=$(echo single | tr -d "\"")
    RUN echo $val`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Len(target.Recipe, 2)
				// Confirm that the single-quoted string is intact
				r.Contains(target.Recipe[0].Command.Args, `$(echo single | tr -d "\"")`)
			},
		},
		{
			note: "regression test for escaped \\ & double-quotes in shell expression",
			earthfile: `VERSION 0.8
FROM alpine:3.24.0

arg-esc:
    ARG val=$(echo single | tr -d "\\\"")
    RUN echo $val`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Len(target.Recipe, 2)
				// Confirm that the single-quoted string is intact
				r.Contains(target.Recipe[0].Command.Args, `$(echo single | tr -d "\\\"")`)
			},
		},
		{
			note: "regression test for single-quoted commands",
			earthfile: `VERSION 0.8

FROM alpine:3.24.0

test:
  RUN 'echo "message'
  RUN 'echo "message"'`,
			check: func(r *require.Assertions, s Tree, err error) {
				r.NoError(err)
				r.Len(s.Targets, 1)
				target := s.Targets[0]
				r.Len(target.Recipe, 2)
				// Confirm that the single-quoted strings are intact
				r.Contains(target.Recipe[0].Command.Args, `'echo "message'`)
				r.Contains(target.Recipe[1].Command.Args, `'echo "message"'`)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.note, func(t *testing.T) {
			t.Parallel()

			s, err := Parse("Earthfile", test.earthfile)
			test.check(require.New(t), s, err)
		})
	}
}

func TestParse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  Tree
	}{
		{
			name: "basic target",
			input: `VERSION 0.8
build:
  FROM alpine:3.18
  RUN echo hello
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								Command: &Command{
									Name: "FROM",
									Args: []string{"alpine:3.18"},
								},
							},
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", "hello"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "if block",
			input: `VERSION 0.8
build:
  IF [ "$VAR" = "1" ]
    RUN echo "yes"
  ELSE IF [ "$VAR" = "2" ]
    RUN echo "no"
  ELSE
    RUN echo "maybe"
  END
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								If: &IfStatement{
									Expression: []string{"[", "\"$VAR\"", "=", "\"1\"", "]"},
									IfBody: Block{
										{
											Command: &Command{
												Name: "RUN",
												Args: []string{"echo", "\"yes\""},
											},
										},
									},
									ElseIf: []ElseIfStatement{
										{
											Expression: []string{"[", "\"$VAR\"", "=", "\"2\"", "]"},
											Body: Block{
												{
													Command: &Command{
														Name: "RUN",
														Args: []string{"echo", "\"no\""},
													},
												},
											},
										},
									},
									ElseBody: &Block{
										{
											Command: &Command{
												Name: "RUN",
												Args: []string{"echo", "\"maybe\""},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "if block exec mode",
			input: `VERSION 0.8
build:
  IF ["test", "-f", "/foo"]
    RUN echo "yes"
  ELSE IF ["test", "-d", "/bar"]
    RUN echo "no"
  END
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								If: &IfStatement{
									Expression: []string{"test", "-f", "/foo"},
									ExecMode:   true,
									IfBody: Block{
										{
											Command: &Command{
												Name: "RUN",
												Args: []string{"echo", "\"yes\""},
											},
										},
									},
									ElseIf: []ElseIfStatement{
										{
											Expression: []string{"test", "-d", "/bar"},
											ExecMode:   true,
											Body: Block{
												{
													Command: &Command{
														Name: "RUN",
														Args: []string{"echo", "\"no\""},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "for block",
			input: `VERSION 0.8
build:
  FOR arg IN foo bar
    RUN echo $arg
  END
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								For: &ForStatement{
									Args: []string{"arg", "IN", "foo", "bar"},
									Body: Block{
										{
											Command: &Command{
												Name: "RUN",
												Args: []string{"echo", "$arg"},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "try block",
			input: `VERSION 0.8
build:
  TRY
    RUN echo "try"
  CATCH
    RUN echo "catch"
  FINALLY
    RUN echo "finally"
  END
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								Try: &TryStatement{
									TryBody: Block{
										{
											Command: &Command{
												Name: "RUN",
												Args: []string{"echo", "\"try\""},
											},
										},
									},
									CatchBody: &Block{
										{
											Command: &Command{
												Name: "RUN",
												Args: []string{"echo", "\"catch\""},
											},
										},
									},
									FinallyBody: &Block{
										{
											Command: &Command{
												Name: "RUN",
												Args: []string{"echo", "\"finally\""},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "with block",
			input: `VERSION 0.8
build:
  WITH DOCKER --pull alpine:3.18
    RUN echo "with"
  END
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								With: &WithStatement{
									Command: Command{
										Name: "DOCKER",
										Args: []string{"--pull", "alpine:3.18"},
									},
									Body: Block{
										{
											Command: &Command{
												Name: "RUN",
												Args: []string{"echo", "\"with\""},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "wait block",
			input: `VERSION 0.8
build:
  WAIT
    RUN echo "wait"
  END
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								Wait: &WaitStatement{
									Body: Block{
										{
											Command: &Command{
												Name: "RUN",
												Args: []string{"echo", "\"wait\""},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "user command and function definitions",
			input: `VERSION 0.8
COMMAND my-command
  FROM alpine:3.18
  RUN echo "cmd"

FUNCTION my-func
  FROM alpine:3.18
  RUN echo "func"
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Functions: []Function{
					{
						Name: "COMMAND my-command",
						Recipe: Block{
							{
								Command: &Command{
									Name: "FROM",
									Args: []string{"alpine:3.18"},
								},
							},
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", "\"cmd\""},
								},
							},
						},
					},
					{
						Name: "FUNCTION my-func",
						Recipe: Block{
							{
								Command: &Command{
									Name: "FROM",
									Args: []string{"alpine:3.18"},
								},
							},
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", "\"func\""},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "line continuation and comments",
			input: `VERSION 0.8
# this is a comment
build:
  RUN echo "hello \
    world $(echo 'nested') and $VAR" # inline comment
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "build",
						Docs: "this is a comment\n",
						Recipe: Block{
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", "\"hello world $(echo 'nested') and $VAR\""},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "it parses SET commands",
			input: `VERSION 0.7
foo:
  LET foo = bar
  SET foo = baz
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.7"},
				},
				Targets: []Target{
					{
						Name: "foo",
						Recipe: Block{
							{
								Command: &Command{
									Name: "LET",
									Args: []string{"foo", "=", "bar"},
								},
							},
							{
								Command: &Command{
									Name: "SET",
									Args: []string{"foo", "=", "baz"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "it parses LET commands",
			input: `VERSION 0.7
LET foo = bar
foo:
  LET bacon = eggs
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.7"},
				},
				BaseRecipe: Block{
					{
						Command: &Command{
							Name: "LET",
							Args: []string{"foo", "=", "bar"},
						},
					},
				},
				Targets: []Target{
					{
						Name: "foo",
						Recipe: Block{
							{
								Command: &Command{
									Name: "LET",
									Args: []string{"bacon", "=", "eggs"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "nested quotes inside of shellouts",
			input: `VERSION 0.6
foo:
  RUN echo "$(echo "foo     bar")"
  ENV FOO="$(echo "foo     bar")"
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.6"},
				},
				Targets: []Target{
					{
						Name: "foo",
						Recipe: Block{
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", `"$(echo "foo     bar")"`},
								},
							},
							{
								Command: &Command{
									Name: "ENV",
									Args: []string{"FOO", "=", `"$(echo "foo     bar")"`},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "nested shellouts inside of shellouts",
			input: `VERSION 0.6
foo:
  RUN echo $(echo $(echo -n foo) $(echo -n bar))
  ENV FOO=$(echo $(echo -n foo) $(echo -n bar))
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.6"},
				},
				Targets: []Target{
					{
						Name: "foo",
						Recipe: Block{
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", "$(echo $(echo -n foo) $(echo -n bar))"},
								},
							},
							{
								Command: &Command{
									Name: "ENV",
									Args: []string{"FOO", "=", "$(echo $(echo -n foo) $(echo -n bar))"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "it parses documentation on ARGs",
			input: `VERSION 0.6
foo:
  # foo is the argument that will be echoed
  ARG foo = bar
  RUN echo $foo
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.6"},
				},
				Targets: []Target{
					{
						Name: "foo",
						Recipe: Block{
							{
								Command: &Command{
									Name: "ARG",
									Docs: "foo is the argument that will be echoed\n",
									Args: []string{"foo", "=", "bar"},
								},
							},
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", "$foo"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "it parses multiline documentation on global ARGs",
			input: `VERSION 0.7
FROM alpine:3.18
# globalArg is a documented global arg
# with multiple lines.
ARG --global globalArg
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.7"},
				},
				BaseRecipe: Block{
					{
						Command: &Command{
							Name: "FROM",
							Args: []string{"alpine:3.18"},
						},
					},
					{
						Command: &Command{
							Name: "ARG",
							Docs: "globalArg is a documented global arg\nwith multiple lines.\n",
							Args: []string{"--global", "globalArg"},
						},
					},
				},
			},
		},
		{
			name: "complex character sequences in single quotes",
			input: `VERSION 0.8
target:
  RUN find . -type f -iname '*.md' | xargs -n 1 sed -i 's/{[^}]*}//g'
  RUN find . -type f -iname '*.md' | xargs vale --config /etc/vale/vale.ini --output line --minAlertLevel error
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "target",
						Recipe: Block{
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{
										"find", ".", "-type", "f", "-iname", "'*.md'",
										"|", "xargs", "-n", "1", "sed", "-i", "'s/{[^}]*}//g'",
									},
								},
							},
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{
										"find", ".", "-type", "f", "-iname", "'*.md'", "|", "xargs", "vale",
										"--config", "/etc/vale/vale.ini", "--output", "line",
										"--minAlertLevel", "error",
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "regression test for single-quoted #",
			input: `VERSION 0.8
test:
  FROM debian:9
  RUN set -x \
   && sed -i \
          -e 's, universe multiverse, universe # multiverse,' \
          /etc/apt/sources.list
  SAVE IMAGE --push blah
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "test",
						Recipe: Block{
							{
								Command: &Command{
									Name: "FROM",
									Args: []string{"debian:9"},
								},
							},
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{
										"set", "-x", "&&", "sed", "-i", "-e",
										"'s, universe multiverse, universe # multiverse,'",
										"/etc/apt/sources.list",
									},
								},
							},
							{
								Command: &Command{
									Name: "SAVE IMAGE",
									Args: []string{"--push", "blah"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "regression test for escaped # in $()",
			input: `VERSION 0.8
thebug:
  FROM alpine:3.24.0
  ARG myarg=$(echo "a#b#c" | cut -f2 -d\#)
  RUN touch /some-file
  RUN echo "myarg is \"$myarg\""
  RUN test -f /some-file
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "thebug",
						Recipe: Block{
							{
								Command: &Command{
									Name: "FROM",
									Args: []string{"alpine:3.24.0"},
								},
							},
							{
								Command: &Command{
									Name: "ARG",
									Args: []string{"myarg", "=", `$(echo "a#b#c" | cut -f2 -d\#)`},
								},
							},
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"touch", "/some-file"},
								},
							},
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", `"myarg is \"$myarg\""`},
								},
							},
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"test", "-f", "/some-file"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "ARG with value containing equals sign",
			input: `VERSION 0.8
test:
  ARG MY_URL=https://example.com?foo=bar
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "test",
						Recipe: Block{
							{
								Command: &Command{
									Name: "ARG",
									Args: []string{"MY_URL", "=", "https://example.com?foo=bar"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "ARG with value starting with no spaces and containing spaces",
			input: `VERSION 0.8
test:
  ARG BUILD_TAGS=dfrunmount dfrunsecurity dfsecrets dfssh
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "test",
						Recipe: Block{
							{
								Command: &Command{
									Name: "ARG",
									Args: []string{"BUILD_TAGS", "=", "dfrunmount dfrunsecurity dfsecrets dfssh"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "regression test for single-quoted commands",
			input: `VERSION 0.8
FROM alpine:3.24.0
test:
  RUN 'echo "message'
  RUN 'echo "message"'
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				BaseRecipe: Block{
					{
						Command: &Command{
							Name: "FROM",
							Args: []string{"alpine:3.24.0"},
						},
					},
				},
				Targets: []Target{
					{
						Name: "test",
						Recipe: Block{
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"'echo \"message'"},
								},
							},
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"'echo \"message\"'"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "empty target followed by function definition",
			input: `VERSION 0.8
build:
FUNCTION my-func
  FROM alpine:3.18
  RUN echo "func"
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name:   "build",
						Recipe: nil,
					},
				},
				Functions: []Function{
					{
						Name: "FUNCTION my-func",
						Recipe: Block{
							{
								Command: &Command{
									Name: "FROM",
									Args: []string{"alpine:3.18"},
								},
							},
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", "\"func\""},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "line continuations inside single-quoted strings",
			input: `VERSION 0.8
test:
  RUN echo '{ \
      "a": "1", \
      "b": "2" \
  }' > /x.json
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "test",
						Recipe: Block{
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", `'{ "a": "1", "b": "2" }'`, ">", "/x.json"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "line continuations inside double-quoted strings",
			input: `VERSION 0.8
test:
  RUN echo "one \
    two"
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "test",
						Recipe: Block{
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", `"one two"`},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "escaped quotes and line continuations",
			input: `VERSION 0.8
test:
  RUN echo \"\
    hello
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "test",
						Recipe: Block{
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", `\"hello`},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "line continuations inside double-quoted strings with inline comment",
			input: `VERSION 0.8
test:
  RUN echo "foo \ # comment
    bar"
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "test",
						Recipe: Block{
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", `"foo bar"`},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "line continuations inside double-quoted strings with comment-only line",
			input: `VERSION 0.8
test:
  RUN echo "foo \
    # comment
    bar"
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "test",
						Recipe: Block{
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", `"foo bar"`},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "line continuations inside double-quoted strings with blank continuation line",
			input: `VERSION 0.8
test:
  RUN echo "foo \

    bar"
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "test",
						Recipe: Block{
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"echo", `"foo bar"`},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "nested WITH inside IF",
			input: `VERSION 0.8
build:
  IF [ "$VAR" = "1" ]
    WITH DOCKER --pull alpine:3.18
      RUN echo "yes"
    END
  END
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								If: &IfStatement{
									Expression: []string{"[", "\"$VAR\"", "=", "\"1\"", "]"},
									IfBody: Block{
										{
											With: &WithStatement{
												Command: Command{
													Name: "DOCKER",
													Args: []string{"--pull", "alpine:3.18"},
												},
												Body: Block{
													{
														Command: &Command{
															Name: "RUN",
															Args: []string{"echo", "\"yes\""},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "hash sign in middle of parameter expansion",
			input: `VERSION 0.8
build:
  RUN GOARM=${VARIANT#v} go build -o main main.go
`,
			want: Tree{
				Version: &Version{
					Args: []string{"0.8"},
				},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								Command: &Command{
									Name: "RUN",
									Args: []string{"GOARM=${VARIANT#v}", "go", "build", "-o", "main", "main.go"},
								},
							},
						},
					},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			actual, err := Parse("Earthfile", tc.input)
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}

			if diff := cmp.Diff(tc.want, actual, cmpopts.IgnoreTypes(SourceLocation{})); diff != "" {
				t.Errorf("AST mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		input     string
		wantError string
	}{
		{
			name: "if block missing END",
			input: `VERSION 0.8
build:
  IF [ "$VAR" = "1" ]
    RUN echo "yes"
`,
			wantError: "expected END to close IF statement",
		},
		{
			name: "for block missing END",
			input: `VERSION 0.8
build:
  FOR arg IN foo bar
    RUN echo $arg
`,
			wantError: "expected END to close FOR statement",
		},
		{
			name: "try block missing END",
			input: `VERSION 0.8
build:
  TRY
    RUN echo "try"
`,
			wantError: "expected END to close TRY statement",
		},
		{
			name: "with block missing END",
			input: `VERSION 0.8
build:
  WITH DOCKER --pull alpine:3.18
    RUN echo "with"
`,
			wantError: "expected END to close WITH statement",
		},
		{
			name: "wait block missing END",
			input: `VERSION 0.8
build:
  WAIT
    RUN echo "wait"
`,
			wantError: "expected END to close WAIT statement",
		},
		// The version validator funnels every unsupported VERSION value (bad
		// major/minor/patch, or an unrecognised trailing token) to the same
		// message. Spelled out rather than derived from getValidVersionsFormatted
		// so these tests pin the user-facing wording. Feature-flag validation
		// (e.g. VERSION --referenced-save-only=false) lives in the features
		// package and is unit-tested there.
		{
			name:      "invalid major version",
			input:     "VERSION 1.0\n",
			wantError: "Earthfile:1:1: invalid VERSION in Earthfile, supported versions are 0.6, 0.7, or 0.8",
		},
		{
			name:      "invalid minor version",
			input:     "VERSION 0.4\n", // versioning was only added since 0.5
			wantError: "Earthfile:1:1: invalid VERSION in Earthfile, supported versions are 0.6, 0.7, or 0.8",
		},
		{
			name:      "invalid patch version",
			input:     "VERSION 0.5.1\n", // patch version is not supported
			wantError: "Earthfile:1:1: invalid VERSION in Earthfile, supported versions are 0.6, 0.7, or 0.8",
		},
		{
			name:      "flag after version number",
			input:     "VERSION 0.8 --try\n", // flags must precede the version number
			wantError: "Earthfile:1:1: invalid VERSION in Earthfile, supported versions are 0.6, 0.7, or 0.8",
		},
		{
			name:      "empty version args",
			input:     "VERSION\n",
			wantError: "Earthfile:1:1: unexpected VERSION arguments",
		},
		{
			name: "invalid version with leading comment",
			input: `# A comment
VERSION 99.0
`,
			wantError: "Earthfile:2:1: invalid VERSION in Earthfile",
		},
		{
			name: "duplicate target",
			input: `VERSION 0.8
build:
  RUN echo 1
build:
  RUN echo 2
`,
			wantError: "Earthfile:4:1: duplicate target \"build\"",
		},
		{
			name: "reserved target",
			input: `VERSION 0.8
base:
  RUN echo 1
`,
			wantError: "Earthfile:2:1: invalid target \"base\": base is a reserved target name",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := Parse("Earthfile", tc.input)
			require.Error(t, err)

			var earthErr *Error
			require.ErrorAs(t, err, &earthErr)
			require.ErrorContains(t, err, tc.wantError)
		})
	}
}

func TestError_Structured(t *testing.T) {
	t.Parallel()

	t.Run("syntax error preserves line and column", func(t *testing.T) {
		t.Parallel()

		_, err := Parse("MyEarthfile", "VERSION 0.8\nbuild:\n  IF [ \"$VAR\" = \"1\" ]\n    RUN echo 1\n")
		require.Error(t, err)

		var earthErr *Error
		require.ErrorAs(t, err, &earthErr)
		require.Equal(t, &Error{
			Location: SourceLocation{
				File:        "MyEarthfile",
				StartLine:   5,
				StartColumn: 1,
				EndLine:     5,
				EndColumn:   1,
			},
			Msg: "expected END to close IF statement, got EOF",
		}, earthErr)
	})

	t.Run("lexer error preserves point location without expanding column", func(t *testing.T) {
		t.Parallel()

		_, err := Parse("MyEarthfile", "VERSION 0.8\nbuild:\n  UNKNOWN_CMD\n")
		require.Error(t, err)

		var earthErr *Error
		require.ErrorAs(t, err, &earthErr)
		require.Equal(t, &Error{
			Location: SourceLocation{
				File:        "MyEarthfile",
				StartLine:   3,
				StartColumn: 3,
				EndLine:     3,
				EndColumn:   3,
			},
			Msg: `unknown command keyword: "UNKNOWN_CMD"`,
		}, earthErr)
	})

	t.Run("validator error preserves location", func(t *testing.T) {
		t.Parallel()

		_, err := Parse("Earthfile", "VERSION\n")
		require.Error(t, err)

		var earthErr *Error
		require.ErrorAs(t, err, &earthErr)
		require.Equal(t, &Error{
			Location: SourceLocation{
				File:        "Earthfile",
				StartLine:   1,
				StartColumn: 1,
				EndLine:     1,
				EndColumn:   8,
			},
			Msg: "unexpected VERSION arguments; should be VERSION [flags] <major-version>.<minor-version>",
		}, earthErr)
	})

	t.Run("error formatting with location", func(t *testing.T) {
		t.Parallel()

		earthErr := &Error{
			Location: SourceLocation{
				File:        "Earthfile",
				StartLine:   10,
				StartColumn: 5,
			},
			Msg: "some error",
		}
		require.Equal(t, "Earthfile:10:5: some error", earthErr.Error())
	})

	t.Run("error formatting without location", func(t *testing.T) {
		t.Parallel()

		earthErr := &Error{Msg: "some error"}
		require.Equal(t, "some error", earthErr.Error())
	})

	t.Run("error formatting with line only", func(t *testing.T) {
		t.Parallel()

		earthErr := &Error{
			Location: SourceLocation{
				File:      "Earthfile",
				StartLine: 10,
			},
			Msg: "some error",
		}
		require.Equal(t, "Earthfile:10: some error", earthErr.Error())
	})

	t.Run("error formatting with location and empty message", func(t *testing.T) {
		t.Parallel()

		earthErr := &Error{
			Location: SourceLocation{
				File:        "Earthfile",
				StartLine:   10,
				StartColumn: 5,
			},
		}
		require.Equal(t, "Earthfile:10:5", earthErr.Error())
	})

	t.Run("lexer error in version argument", func(t *testing.T) {
		t.Parallel()

		_, err := Parse("Earthfile", "VERSION \"unclosed\n")
		require.Error(t, err)

		var earthErr *Error
		require.ErrorAs(t, err, &earthErr)
		require.Equal(t, &Error{
			Location: SourceLocation{
				File:        "Earthfile",
				StartLine:   1,
				StartColumn: 9,
				EndLine:     1,
				EndColumn:   9,
			},
			Msg: "unclosed double quote",
		}, earthErr)
	})

	t.Run("expected block indentation error", func(t *testing.T) {
		t.Parallel()

		_, err := Parse("Earthfile", "VERSION 0.8\nbuild:\nRUN echo 1\n")
		require.Error(t, err)

		var earthErr *Error
		require.ErrorAs(t, err, &earthErr)
		require.Equal(t, &Error{
			Location: SourceLocation{
				File:        "Earthfile",
				StartLine:   3,
				StartColumn: 1,
				EndLine:     3,
				EndColumn:   4,
			},
			Msg: "expected block indentation, got RUN",
		}, earthErr)
	})

	t.Run("error formatting with nil receiver", func(t *testing.T) {
		t.Parallel()

		var earthErr *Error
		require.Equal(t, "<nil>", earthErr.Error())
	})
}

func TestItem_String(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want string
		item item
	}{
		{
			name: "EOF",
			want: "EOF",
			item: item{Typ: itemEOF},
		},
		{
			name: "error",
			want: "syntax error",
			item: item{Typ: itemError, Val: "syntax error"},
		},
		{
			name: "NL",
			want: "newline",
			item: item{Typ: itemNL},
		},
		{
			name: "eol comment",
			want: "newline",
			item: item{Typ: itemEOLComment},
		},
		{
			name: "indent",
			want: "indent",
			item: item{Typ: itemIndent},
		},
		{
			name: "dedent",
			want: "dedent",
			item: item{Typ: itemDedent},
		},
		{
			name: "whitespace",
			want: "whitespace",
			item: item{Typ: itemWS},
		},
		{
			name: "command with val",
			want: "RUN",
			item: item{Typ: itemRun, Val: "RUN"},
		},
		{
			name: "atom with val",
			want: "target",
			item: item{Typ: itemAtom, Val: "target"},
		},
		{
			name: "token without val",
			want: "token(14)",
			item: item{Typ: itemRun},
		},
		{
			name: "unknown token type",
			want: "token(9999)",
			item: item{Typ: itemType(9999)},
		},
		{
			name: "itemAdd with val",
			want: "ADD",
			item: item{Typ: itemAdd, Val: "ADD"},
		},
		{
			name: "itemCache with val",
			want: "CACHE",
			item: item{Typ: itemCache, Val: "CACHE"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, tc.item.String())
		})
	}
}

func TestSourceLocation_IsZero(t *testing.T) {
	t.Parallel()

	t.Run("zero value returns true", func(t *testing.T) {
		t.Parallel()

		var loc SourceLocation
		require.True(t, loc.IsZero())
	})

	t.Run("empty file returns true", func(t *testing.T) {
		t.Parallel()

		loc := SourceLocation{
			StartLine:   1,
			StartColumn: 1,
		}
		require.True(t, loc.IsZero())
	})

	t.Run("non-positive line returns true", func(t *testing.T) {
		t.Parallel()

		loc := SourceLocation{
			File:      "Earthfile",
			StartLine: 0,
		}
		require.True(t, loc.IsZero())
	})

	t.Run("populated location returns false", func(t *testing.T) {
		t.Parallel()

		loc := SourceLocation{
			File:        "Earthfile",
			StartLine:   1,
			StartColumn: 2,
			EndLine:     3,
			EndColumn:   4,
		}
		require.False(t, loc.IsZero())
	})
}

func FuzzParse(f *testing.F) {
	f.Add(`VERSION 0.8
FROM alpine:latest
RUN echo hello
`)

	f.Add(`VERSION 0.8
target:
  FROM DOCKERFILE .
  RUN echo 123
  SAVE ARTIFACT ./file AS LOCAL ./dest
  SAVE IMAGE img:latest
  GIT CLONE repo dest
`)

	f.Add(`VERSION 0.8
target:
  IF [ "$foo" = "bar" ]
    RUN echo bar
  ELSE IF [ "$foo" = "baz" ]
    RUN echo baz
  ELSE
    RUN echo else
  END
  FOR x IN a b c
    RUN echo $x
  END
  TRY
    RUN command
  CATCH
    RUN catch
  FINALLY
    RUN finally
  END
`)

	f.Add(`# Standalone comment
VERSION 0.8
ARG --global global_arg = 1

FUNCTION my-func:
  ARG --required func_arg
  RUN echo $func_arg

target:
  DO +my-func --func_arg=val # EOL comment
`)

	f.Add(`VERSION 0.8
LET a = b
SET a = c
target:
  ENV env_var = val
  ARG arg_var = val
`)

	f.Add(`VERSION 0.8
target:
  RUN <<EOF
echo bare
EOF
  RUN \
    <<EOF 3<<IN1 4<<-'IN2' cat
hello
EOF
fd3
IN1
	fd4
	IN2
`)

	f.Add(`VERSION 0.8
target:
  COPY <<EOF1 <<-'EOF2' \
    /dest/
line1
EOF1
	line2
	EOF2
`)

	f.Add("VERSION 0.8\nbuild:\n  WITH RUN <<EOF\n  END\n")
	f.Add("VERSION 0.8\nbuild:\n  WITH COPY <<EOF\n  END\n")

	f.Fuzz(func(t *testing.T, input string) {
		ef, err := Parse("Earthfile", input)
		if err != nil {
			return
		}

		assertBlockHeredocInvariants(t, ef.BaseRecipe)

		for _, target := range ef.Targets {
			assertBlockHeredocInvariants(t, target.Recipe)
		}

		for _, fn := range ef.Functions {
			assertBlockHeredocInvariants(t, fn.Recipe)
		}
	})
}

func assertBlockHeredocInvariants(t *testing.T, block Block) {
	t.Helper()

	for _, stmt := range block {
		if stmt.Command != nil {
			assertCommandHeredocInvariants(t, stmt.Command)
		}

		if stmt.With != nil {
			assert.Empty(t, stmt.With.Command.Heredocs)
			assertBlockHeredocInvariants(t, stmt.With.Body)
		}

		if stmt.If != nil {
			assertBlockHeredocInvariants(t, stmt.If.IfBody)

			for _, ei := range stmt.If.ElseIf {
				assertBlockHeredocInvariants(t, ei.Body)
			}

			if stmt.If.ElseBody != nil {
				assertBlockHeredocInvariants(t, *stmt.If.ElseBody)
			}
		}

		if stmt.Try != nil {
			assertBlockHeredocInvariants(t, stmt.Try.TryBody)

			if stmt.Try.CatchBody != nil {
				assertBlockHeredocInvariants(t, *stmt.Try.CatchBody)
			}

			if stmt.Try.FinallyBody != nil {
				assertBlockHeredocInvariants(t, *stmt.Try.FinallyBody)
			}
		}

		if stmt.For != nil {
			assertBlockHeredocInvariants(t, stmt.For.Body)
		}

		if stmt.Wait != nil {
			assertBlockHeredocInvariants(t, stmt.Wait.Body)
		}
	}
}

func assertCommandHeredocInvariants(t *testing.T, cmd *Command) {
	t.Helper()

	if !CanContainHeredoc(cmd.Name) || cmd.ExecMode {
		assert.Empty(t, cmd.Heredocs)

		return
	}

	var decls []HeredocDecl

	for _, arg := range cmd.Args {
		if decl, ok := ParseHeredocDecl(arg); ok {
			decls = append(decls, decl)
		}
	}

	require.Len(t, cmd.Heredocs, len(decls))

	for i, decl := range decls {
		assert.True(t, cmd.Heredocs[i].MatchesDecl(decl))
	}

	if cmd.Name == CmdCopy && len(cmd.Heredocs) > 0 {
		require.NotEmpty(t, cmd.Args)
		_, lastIsDecl := ParseHeredocDecl(cmd.Args[len(cmd.Args)-1])
		assert.False(t, lastIsDecl)
	}
}

func BenchmarkParse(b *testing.B) {
	content, err := os.ReadFile("../../Earthfile") // root earthfile
	if err != nil {
		b.Fatal(err)
	}

	for b.Loop() {
		_, err := Parse("Earthfile", string(content))
		if err != nil {
			b.Fatal(err)
		}
	}
}

func TestSourceLocation_String(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want string
		loc  SourceLocation
	}{
		{
			name: "empty location",
			loc:  SourceLocation{},
			want: "",
		},
		{
			name: "valid location",
			loc: SourceLocation{
				File:        "Earthfile",
				StartLine:   10,
				StartColumn: 5,
			},
			want: "Earthfile:10:5",
		},
		{
			name: "line only (zero column)",
			loc: SourceLocation{
				File:      "Earthfile",
				StartLine: 10,
			},
			want: "Earthfile:10",
		},
		{
			name: "line only (negative column)",
			loc: SourceLocation{
				File:        "Earthfile",
				StartLine:   10,
				StartColumn: -1,
			},
			want: "Earthfile:10",
		},
		{
			name: "non-positive line",
			loc: SourceLocation{
				File:        "Earthfile",
				StartLine:   0,
				StartColumn: 5,
			},
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, tc.loc.String())
		})
	}
}

func TestStatement_Location(t *testing.T) {
	t.Parallel()

	loc := SourceLocation{File: "Earthfile", StartLine: 3, StartColumn: 1}

	tests := []struct {
		name string
		stmt Statement
		want SourceLocation
	}{
		{
			name: "empty statement returns zero location",
			stmt: Statement{},
			want: SourceLocation{},
		},
		{
			name: "command statement",
			stmt: Statement{Command: &Command{SourceLocation: loc}},
			want: loc,
		},
		{
			name: "with statement",
			stmt: Statement{With: &WithStatement{SourceLocation: loc}},
			want: loc,
		},
		{
			name: "if statement",
			stmt: Statement{If: &IfStatement{SourceLocation: loc}},
			want: loc,
		},
		{
			name: "try statement",
			stmt: Statement{Try: &TryStatement{SourceLocation: loc}},
			want: loc,
		},
		{
			name: "for statement",
			stmt: Statement{For: &ForStatement{SourceLocation: loc}},
			want: loc,
		},
		{
			name: "wait statement",
			stmt: Statement{Wait: &WaitStatement{SourceLocation: loc}},
			want: loc,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			require.Equal(t, tc.want, tc.stmt.Location())
		})
	}
}

func TestCommand_Clone(t *testing.T) {
	t.Parallel()

	t.Run("deep copies args and preserves location", func(t *testing.T) {
		t.Parallel()

		original := Command{
			Name: "RUN",
			Args: []string{"echo", "hello"},
			Heredocs: []Heredoc{
				{
					Name:    "EOF",
					Content: "echo hello\n",
					Expand:  true,
				},
			},
			SourceLocation: SourceLocation{
				File:        "Earthfile",
				StartLine:   10,
				StartColumn: 2,
				EndLine:     10,
				EndColumn:   14,
			},
			ExecMode: true,
		}

		cloned := original.Clone()
		require.Equal(t, original, cloned)

		// Mutate cloned slices to verify independence
		cloned.Args[0] = "printf"
		cloned.Heredocs[0].Name = "END"
		cloned.Heredocs[0].Content = "printf world\n"

		require.Equal(t, "echo", original.Args[0])
		require.Equal(t, "printf", cloned.Args[0])
		require.Equal(t, "EOF", original.Heredocs[0].Name)
		require.Equal(t, "echo hello\n", original.Heredocs[0].Content)
		require.Equal(t, "END", cloned.Heredocs[0].Name)
		require.Equal(t, "printf world\n", cloned.Heredocs[0].Content)
	})

	t.Run("handles nil args", func(t *testing.T) {
		t.Parallel()

		original := Command{
			Name: "WAIT",
		}

		cloned := original.Clone()
		require.Nil(t, cloned.Args)
		require.Nil(t, cloned.Heredocs)
	})
}

func TestParse_IfSourceLocation(t *testing.T) {
	t.Parallel()

	input := `VERSION 0.8
build:
  IF [ "$VAR" = "1" ]
    RUN echo "yes"
  END
`
	tree, err := Parse("Earthfile", input)
	require.NoError(t, err)
	require.Len(t, tree.Targets, 1)
	require.Len(t, tree.Targets[0].Recipe, 1)

	ifStmt := tree.Targets[0].Recipe[0].If
	require.NotNil(t, ifStmt)
	require.Equal(t, SourceLocation{
		File:        "Earthfile",
		StartLine:   3,
		StartColumn: 3,
		EndLine:     5,
		EndColumn:   6,
	}, ifStmt.SourceLocation)
}

func TestParse_FunctionSourceLocation(t *testing.T) {
	t.Parallel()

	input := `VERSION 0.8
FUNCTION my-func
  FROM alpine:3.18
  RUN echo "func"
`
	tree, err := Parse("Earthfile", input)
	require.NoError(t, err)
	require.Len(t, tree.Functions, 1)

	fn := tree.Functions[0]
	require.Equal(t, SourceLocation{
		File:        "Earthfile",
		StartLine:   2,
		StartColumn: 1,
		EndLine:     5,
		EndColumn:   1,
	}, fn.SourceLocation)
}

func TestParse_ElseIfSourceLocation(t *testing.T) {
	t.Parallel()

	input := `VERSION 0.8
build:
  IF [ "$VAR" = "1" ]
    RUN echo "yes"
  ELSE IF [ "$VAR" = "2" ]
    RUN echo "two"
  ELSE IF [ "$VAR" = "3" ]
  END
`
	tree, err := Parse("Earthfile", input)
	require.NoError(t, err)
	require.Len(t, tree.Targets, 1)
	require.Len(t, tree.Targets[0].Recipe, 1)

	ifStmt := tree.Targets[0].Recipe[0].If
	require.NotNil(t, ifStmt)
	require.Equal(t, SourceLocation{
		File:        "Earthfile",
		StartLine:   3,
		StartColumn: 3,
		EndLine:     8,
		EndColumn:   6,
	}, ifStmt.SourceLocation)
	require.Len(t, ifStmt.ElseIf, 2)

	require.Equal(t, SourceLocation{
		File:        "Earthfile",
		StartLine:   5,
		StartColumn: 3,
		EndLine:     7,
		EndColumn:   3,
	}, ifStmt.ElseIf[0].SourceLocation)

	require.Equal(t, SourceLocation{
		File:        "Earthfile",
		StartLine:   7,
		StartColumn: 3,
		EndLine:     7,
		EndColumn:   27,
	}, ifStmt.ElseIf[1].SourceLocation)
}

func TestValidateAndAssignHeredocs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		cmd      *Command
		name     string
		wantErr  string
		heredocs []Heredoc
	}{
		{
			name: "rejects COPY heredoc destination",
			cmd: &Command{
				Name: CmdCopy,
				Args: []string{"/foo", "<<EOF"},
			},
			heredocs: []Heredoc{{Content: "hello\n"}},
			wantErr:  "COPY cannot accept a heredoc as a destination",
		},
		{
			name: "rejects declaration count mismatch",
			cmd: &Command{
				Name: CmdRun,
				Args: []string{"cat", "<<EOF"},
			},
			heredocs: []Heredoc{
				{Content: "echo hello"},
				{Content: "echo world"},
			},
			wantErr: "number of heredocs (2) does not match number of declarations (1)",
		},
		{
			name: "rejects zero heredoc bodies for declaration",
			cmd: &Command{
				Name: CmdRun,
				Args: []string{"<<EOF"},
			},
			wantErr: "number of heredocs (0) does not match number of declarations (1)",
		},
		{
			name: "allows zero heredocs without declarations",
			cmd: &Command{
				Name: CmdRun,
				Args: []string{"echo", "hi"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := &parser{lex: &lexer{name: "Earthfile"}}

			err := p.validateAndAssignHeredocs(item{}, tt.cmd, tt.heredocs)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Empty(t, tt.cmd.Heredocs)
		})
	}
}

func TestParse_HeredocSourceLocation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		earthfile    string
		wantHeredocs []SourceLocation
		wantCmdStart int
		wantCmdEnd   int
	}{
		{
			name: "RUN single heredoc",
			earthfile: `VERSION 0.8
build:
  RUN <<EOF
    echo "hello"
    echo "world"
EOF
`,
			wantCmdStart: 3,
			wantCmdEnd:   6,
			wantHeredocs: []SourceLocation{
				{StartLine: 4, EndLine: 6},
			},
		},
		{
			name: "COPY chained heredocs",
			earthfile: `VERSION 0.8
build:
  COPY <<EOF1 <<EOF2 ./dest/
file 1
EOF1
file 2
EOF2
`,
			wantCmdStart: 3,
			wantCmdEnd:   7,
			wantHeredocs: []SourceLocation{
				{StartLine: 4, EndLine: 5},
				{StartLine: 6, EndLine: 7},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tree, err := Parse("Earthfile", tt.earthfile)
			require.NoError(t, err)
			require.Len(t, tree.Targets, 1)
			require.Len(t, tree.Targets[0].Recipe, 1)
			cmd := tree.Targets[0].Recipe[0].Command
			require.NotNil(t, cmd)
			assert.Equal(t, tt.wantCmdStart, cmd.SourceLocation.StartLine)
			assert.Equal(t, tt.wantCmdEnd, cmd.SourceLocation.EndLine)
			require.Len(t, cmd.Heredocs, len(tt.wantHeredocs))

			for idx, wantLoc := range tt.wantHeredocs {
				assert.Equal(t, wantLoc.StartLine, cmd.Heredocs[idx].SourceLocation.StartLine)
				assert.Equal(t, wantLoc.EndLine, cmd.Heredocs[idx].SourceLocation.EndLine)
			}
		})
	}
}

func TestParse_HeredocExtendedForms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		earthfile    string
		wantCmdName  Cmd
		wantArgs     []string
		wantHeredocs []Heredoc
	}{
		{
			name: "RUN with header trailing comment and multiple leading and trailing args",
			earthfile: `VERSION 0.8
build:
  RUN python3 -u <<EOF arg1 "arg 2" # run inline python script
print("hi")
EOF
`,
			wantCmdName: CmdRun,
			wantArgs:    []string{"python3", "-u", "<<EOF", "arg1", "\"arg 2\""},
			wantHeredocs: []Heredoc{
				{
					Name:    "EOF",
					Content: "print(\"hi\")\n",
					Expand:  true,
				},
			},
		},
		{
			name: "RUN with backslash line continuations on header line",
			earthfile: `VERSION 0.8
build:
  RUN --no-cache \
      python3 \
      <<'EOF' \
      --flag
import sys
EOF
`,
			wantCmdName: CmdRun,
			wantArgs:    []string{"--no-cache", "python3", "<<'EOF'", "--flag"},
			wantHeredocs: []Heredoc{
				{
					Name:    "EOF",
					Content: "import sys\n",
					Expand:  false,
				},
			},
		},
		{
			name: "COPY with filename delimiters, trailing comment, and terminator at EOF",
			earthfile: "VERSION 0.8\nbuild:\n" +
				"  COPY <<app.conf <<'sub/app.conf' <<'[init]' /etc/ # copy configs\n" +
				"k=1\napp.conf\nk=2\nsub/app.conf\nk=3\n[init]",
			wantCmdName: CmdCopy,
			wantArgs:    []string{"<<app.conf", "<<'sub/app.conf'", "<<'[init]'", "/etc/"},
			wantHeredocs: []Heredoc{
				{Name: "app.conf", Content: "k=1\n", Expand: true},
				{Name: "sub/app.conf", Content: "k=2\n", Expand: false},
				{Name: "[init]", Content: "k=3\n", Expand: false},
			},
		},
		{
			name: "COPY with <<<file treated as ordinary file token",
			earthfile: `VERSION 0.8
build:
  COPY <<<file /dest
`,
			wantCmdName:  CmdCopy,
			wantArgs:     []string{"<<<file", "/dest"},
			wantHeredocs: nil,
		},
		{
			name: "RUN with multiple heredocs and FD redirects",
			earthfile: `VERSION 0.8
build:
  RUN <<EOF 3<<IN1 4<<-'IN2' awk -f -
BEGIN { print 1 }
EOF
hello
IN1
	world
	IN2
`,
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<EOF", "3<<IN1", "4<<-'IN2'", "awk", "-f", "-"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "BEGIN { print 1 }\n", Expand: true},
				{Name: "IN1", FileDescriptor: 3, Content: "hello\n", Expand: true},
				{Name: "IN2", FileDescriptor: 4, Content: "\tworld\n", Chomp: true, Expand: false},
			},
		},
		{
			name: "RUN with whitespace after << and <<- and negative delimiter",
			earthfile: `VERSION 0.8
build:
  RUN cat << EOF ; cat <<-  'END' ; cat << -NEG
first
EOF
	second
END
third
-NEG
`,
			wantCmdName: CmdRun,
			wantArgs:    []string{"cat", "<< EOF", ";", "cat", "<<-  'END'", ";", "cat", "<< -NEG"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "first\n", Expand: true},
				{Name: "END", Content: "\tsecond\n", Chomp: true, Expand: false},
				{Name: "-NEG", Content: "third\n", Expand: true},
			},
		},
		{
			name:        "RUN with attached line continuation across heredoc delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<EOF\\\n-ext\nbody\nEOF-ext\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<EOF-ext"},
			wantHeredocs: []Heredoc{
				{Name: "EOF-ext", Content: "body\n", Expand: true},
			},
		},
		{
			name: "RUN heredoc works under VERSION 0.7",
			earthfile: `VERSION 0.7
build:
  RUN <<-EOF
	hello
	EOF
`,
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<-EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "\thello\n", Chomp: true, Expand: true},
			},
		},
		{
			name:        "RUN heredoc with POSIX single-quoted delimiter ending in backslash",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<'EOF\\'\nbody\nEOF\\\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<'EOF\\'"},
			wantHeredocs: []Heredoc{
				{Name: "EOF\\", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "COPY heredoc with POSIX single-quoted delimiter ending in backslash",
			earthfile:   "VERSION 0.8\nbuild:\n  COPY <<'a\\' /dest\nbody\na\\\n",
			wantCmdName: CmdCopy,
			wantArgs:    []string{"<<'a\\'", "/dest"},
			wantHeredocs: []Heredoc{
				{Name: "a\\", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN heredoc with partially single-quoted delimiter ending in backslash",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<eo'f\\'\nbody\neof\\\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<eo'f\\'"},
			wantHeredocs: []Heredoc{
				{Name: "eof\\", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN heredoc with POSIX single quote followed by double quote",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<'a\\'\"b\"\nbody\na\\b\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<'a\\'\"b\""},
			wantHeredocs: []Heredoc{
				{Name: "a\\b", Content: "body\n", Expand: false},
			},
		},
		{
			name:         "non-heredoc single quote keeps legacy backslash escape",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo 'a\\'b'\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "'a\\'b'"},
			wantHeredocs: nil,
		},
		{
			name:        "RUN heredoc with literal tab inside single-quoted delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<'a\tb'\nbody\na\tb\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<'a\tb'"},
			wantHeredocs: []Heredoc{
				{Name: "a\tb", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "COPY heredoc with literal tab inside double-quoted delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  COPY <<\"a\tb\" /dest\nbody\na\tb\n",
			wantCmdName: CmdCopy,
			wantArgs:    []string{"<<\"a\tb\"", "/dest"},
			wantHeredocs: []Heredoc{
				{Name: "a\tb", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN heredoc with backslash-escaped tab in unquoted delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<a\\\tb\nbody\na\tb\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<a\\\tb"},
			wantHeredocs: []Heredoc{
				{Name: "a\tb", Content: "body\n", Expand: true},
			},
		},
		{
			name:        "RUN heredoc with double-quoted $( delimiter treats $( literally",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"$(EOF\"\nbody\n$(EOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<\"$(EOF\""},
			wantHeredocs: []Heredoc{
				{Name: "$(EOF", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "COPY heredoc with double-quoted $( delimiter treats $( literally",
			earthfile:   "VERSION 0.8\nbuild:\n  COPY <<\"$(EOF\" /dest\nbody\n$(EOF\n",
			wantCmdName: CmdCopy,
			wantArgs:    []string{"<<\"$(EOF\"", "/dest"},
			wantHeredocs: []Heredoc{
				{Name: "$(EOF", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN heredoc with double-quoted $(') delimiter treats $( literally",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"$(')\"\nbody\n$(')\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<\"$(')\""},
			wantHeredocs: []Heredoc{
				{Name: "$(')", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN heredoc with unquoted $( delimiter treats $( literally",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<$(EOF\nbody\n$(EOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<$(EOF"},
			wantHeredocs: []Heredoc{
				{Name: "$(EOF", Content: "body\n", Expand: true},
			},
		},
		{
			name:         "normal RUN double-quoted shell-out keeps shell substitution",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo \"$(echo hi)\"\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "\"$(echo hi)\""},
			wantHeredocs: nil,
		},
		{
			name:        "RUN heredoc with keyword COPY delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<COPY\necho hi\nCOPY\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<COPY"},
			wantHeredocs: []Heredoc{
				{Name: "COPY", Content: "echo hi\n", Expand: true},
			},
		},
		{
			name:        "COPY with swapped/crossed multi-heredoc delimiters preserves declaration order",
			earthfile:   "VERSION 0.8\nbuild:\n  COPY <<X <<Y /dest/\nY\nX\nX\nY\n",
			wantCmdName: CmdCopy,
			wantArgs:    []string{"<<X", "<<Y", "/dest/"},
			wantHeredocs: []Heredoc{
				{Name: "X", Content: "Y\n", Expand: true},
				{Name: "Y", Content: "X\n", Expand: true},
			},
		},
		{
			name:        "RUN with double-quoted heredoc delimiter continuation and trailing space",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"EO\\ \nF\"\nbody\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<\"EOF\""},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with double-quoted heredoc delimiter CRLF continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"EO\\\r\nF\"\nbody\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<\"EOF\""},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with double-quoted heredoc delimiter containing backslash-hash",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"a\\#b\"\nbody\na\\#b\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<\"a\\#b\""},
			wantHeredocs: []Heredoc{
				{Name: "a\\#b", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with double-quoted heredoc delimiter containing backslash-space-hash",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"a\\ #b\"\nbody\na\\ #b\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<\"a\\ #b\""},
			wantHeredocs: []Heredoc{
				{Name: "a\\ #b", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "COPY with double-quoted heredoc delimiter containing backslash-hash",
			earthfile:   "VERSION 0.8\nbuild:\n  COPY <<\"a\\#b\" /dest\nbody\na\\#b\n",
			wantCmdName: CmdCopy,
			wantArgs:    []string{"<<\"a\\#b\"", "/dest"},
			wantHeredocs: []Heredoc{
				{Name: "a\\#b", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with double-quoted heredoc delimiter containing backslash-hash and quoted body",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"a\\#b\"\necho \"hi\"\na\\#b\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<\"a\\#b\""},
			wantHeredocs: []Heredoc{
				{Name: "a\\#b", Content: "echo \"hi\"\n", Expand: false},
			},
		},
		{
			name:        "RUN with double-quoted heredoc delimiter containing backslash-hash and continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"a\\#b\\\nc\"\nbody\na\\#bc\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<\"a\\#bc\""},
			wantHeredocs: []Heredoc{
				{Name: "a\\#bc", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with double-quoted heredoc delimiter followed by unquoted continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"a\\#b\"\\\nc\nbody\na\\#bc\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<\"a\\#b\"c"},
			wantHeredocs: []Heredoc{
				{Name: "a\\#bc", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "COPY with double-quoted heredoc delimiter followed by unquoted continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  COPY <<\"a\\#b\"\\\n.conf /dest\nbody\na\\#b.conf\n",
			wantCmdName: CmdCopy,
			wantArgs:    []string{"<<\"a\\#b\".conf", "/dest"},
			wantHeredocs: []Heredoc{
				{Name: "a\\#b.conf", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with double-quoted backslash-space-hash delimiter and unquoted continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"a\\ #b\"\\\nc\nbody\na\\ #bc\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<\"a\\ #b\"c"},
			wantHeredocs: []Heredoc{
				{Name: "a\\ #bc", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with double-quoted heredoc delimiter preserves hash on continued line",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"a\\\n#b\"\nbody\na#b\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<\"a#b\""},
			wantHeredocs: []Heredoc{
				{Name: "a#b", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with mixed POSIX single and double quotes and unquoted continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<'a\\'\"b\\#c\"\\\nd\nbody\na\\b\\#cd\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<'a\\'\"b\\#c\"d"},
			wantHeredocs: []Heredoc{
				{Name: "a\\b\\#cd", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with double-quoted heredoc delimiter and unquoted continuation comment containing <",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"a\\#b\"\\ # comment with <\n'c\\'\nbody\na\\#bc\\\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<\"a\\#b\"'c\\'"},
			wantHeredocs: []Heredoc{
				{Name: "a\\#bc\\", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with single-quoted heredoc delimiter continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<'E\\\nOF'\nbody\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<'EOF'"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "COPY with single-quoted heredoc delimiter continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  COPY <<'E\\\nOF' /dest\nbody\nEOF\n",
			wantCmdName: CmdCopy,
			wantArgs:    []string{"<<'EOF'", "/dest"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with single-quoted heredoc delimiter continuation and trailing space",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<'E\\ \nOF'\nbody\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<'EOF'"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with single-quoted heredoc delimiter CRLF continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<'E\\\r\nOF'\nbody\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<'EOF'"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with single-quoted heredoc delimiter literal backslash before continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<'a\\\\\nb'\nbody\na\\b\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{`<<'a\b'`},
			wantHeredocs: []Heredoc{
				{Name: `a\b`, Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with double-quoted heredoc delimiter escaped backslash followed by continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"a\\\\\\\nb\"\nbody\na\\b\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{`<<"a\\b"`},
			wantHeredocs: []Heredoc{
				{Name: `a\b`, Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with space before hyphen heredoc delimiter preserves literal hyphen",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN << -EOF\nbody\n-EOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<< -EOF"},
			wantHeredocs: []Heredoc{
				{Name: "-EOF", Content: "body\n", Chomp: false, Expand: true},
			},
		},
		{
			name:        "RUN with continuation before hyphen heredoc delimiter enables chomp",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\\\n-EOF\n\tbody\n\tEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<-EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "\tbody\n", Chomp: true, Expand: true},
			},
		},
		{
			name:        "RUN with indented continuation before hyphen heredoc delimiter enables chomp",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\\\n  -EOF\n\tbody\n\tEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<-EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "\tbody\n", Chomp: true, Expand: true},
			},
		},
		{
			name:        "RUN with continuation before hyphen and space-separated delimiter enables chomp",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\\\n- EOF\n\tbody\n\tEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<- EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "\tbody\n", Chomp: true, Expand: true},
			},
		},
		{
			name:        "RUN with chomp before continuation preserves chomp",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<-\\\nEOF\n\tbody\n\tEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<-EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "\tbody\n", Chomp: true, Expand: true},
			},
		},
		{
			name:        "RUN with escaped backslash before hyphen heredoc delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\\\\-EOF\nbody\n\\-EOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{`<<\\-EOF`},
			wantHeredocs: []Heredoc{
				{Name: `\-EOF`, Content: "body\n", Chomp: false, Expand: true},
			},
		},
		{
			name:        "RUN with continuation between fd and lt-lt is a valid heredoc",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN 3\\\n<<EOF\nbody\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"3<<EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", FileDescriptor: 3, Content: "body\n", Expand: true},
			},
		},
		{
			name:        "RUN with continuation after fd and space before delimiter is a valid heredoc",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN 3\\\n<< EOF\nbody\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"3<< EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", FileDescriptor: 3, Content: "body\n", Expand: true},
			},
		},
		{
			name:        "RUN with continuation between lt bytes is a valid heredoc",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <\\\n<EOF\nbody\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "body\n", Expand: true},
			},
		},
		{
			name:        "RUN with continuation between lt bytes and space before delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <\\\n< EOF\nbody\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<< EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "body\n", Expand: true},
			},
		},
		{
			name:        "RUN with continuation between lt bytes and double-quoted delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <\\\n<\"EOF\"\nbody\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{`<<"EOF"`},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with continuation after fd and single-quoted trailing backslash delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN 3\\\n<<'a\\'\nbody\na\\\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{`3<<'a\'`},
			wantHeredocs: []Heredoc{
				{Name: `a\`, FileDescriptor: 3, Content: "body\n", Expand: false},
			},
		},
		{
			name:        "RUN with continuation between lt bytes and dollar-paren delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <\\\n<$(EOF\nbody\n$(EOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<$(EOF"},
			wantHeredocs: []Heredoc{
				{Name: "$(EOF", Content: "body\n", Expand: true},
			},
		},
		{
			name:        "RUN echo with continuation heredoc before second heredoc",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN echo <\\\n<FAKE <<REAL\none\nFAKE\ntwo\nREAL\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"echo", "<<FAKE", "<<REAL"},
			wantHeredocs: []Heredoc{
				{Name: "FAKE", Content: "one\n", Expand: true},
				{Name: "REAL", Content: "two\n", Expand: true},
			},
		},
		{
			name:         "RUN with empty delimiter after continuation is not a heredoc",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN <<\\\n\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"<<"},
			wantHeredocs: nil,
		},
		{
			name:        "COPY with trailing escaped space heredoc delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  COPY <<a\\  /dest\nbody\na \n",
			wantCmdName: CmdCopy,
			wantArgs:    []string{`<<a\ `, "/dest"},
			wantHeredocs: []Heredoc{
				{Name: "a ", Content: "body\n", Expand: true},
			},
		},
		{
			name:        "RUN with escaped backslash before literal hash delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<a\\\\#b\nbody\na\\#b\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{`<<a\\#b`},
			wantHeredocs: []Heredoc{
				{Name: `a\#b`, Content: "body\n", Expand: true},
			},
		},
		{
			name:         "RUN with delimiter backslash-hash comment at EOF is not a heredoc",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN <<a\\#comment",
			wantCmdName:  CmdRun,
			wantArgs:     []string{`<<a\#comment`},
			wantHeredocs: nil,
		},
		{
			name:         "RUN with delimiter backslash-space-hash comment at EOF is not a heredoc",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN <<a\\ #comment",
			wantCmdName:  CmdRun,
			wantArgs:     []string{`<<a\ #comment`},
			wantHeredocs: nil,
		},
		{
			name:         "RUN with continued-line comment at EOF does not leak into heredoc operator",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN <<\\\n#comment",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"<<"},
			wantHeredocs: nil,
		},
		{
			name:         "RUN with continued-line comment at EOF does not leak into preceding arg",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo a\\\n#comment",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "a"},
			wantHeredocs: nil,
		},
		{
			name:         "RUN double-quoted string with continued-line comment at EOF keeps closing quote",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo \"foo \\\n    #bar\"",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", `"foo #bar"`},
			wantHeredocs: nil,
		},
		{
			name:        "RUN with CRLF heredoc header and terminator succeeds",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<EOF\r\nbody\r\nEOF\r\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "body\r\n", Expand: true},
			},
		},
		{
			name:         "RUN heredoc operator with space and blank continuation has no heredocs",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN << \\\n\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"<<"},
			wantHeredocs: nil,
		},
		{
			name:        "RUN heredoc operator with space and continuation before real heredoc",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN << \\\n# comment\n<<REAL\nhi\nREAL\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<", "<<REAL"},
			wantHeredocs: []Heredoc{
				{Name: "REAL", Content: "hi\n", Expand: true},
			},
		},
		{
			name:         "RUN heredoc operator with space backslash space comment at EOF",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN << \\ # comment",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"<<"},
			wantHeredocs: nil,
		},
		{
			name:         "RUN heredoc operator with space backslash space comment before bare CR",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN << \\ # comment\r",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"<<"},
			wantHeredocs: nil,
		},
		{
			name:         "RUN heredoc operator with space and trailing spaces at EOF",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN << \\   ",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"<<"},
			wantHeredocs: nil,
		},
		{
			name:         "RUN heredoc operator with space and escaped lt is not a heredoc",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN << \\<EOF",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"<<", "\\<EOF"},
			wantHeredocs: nil,
		},
		{
			name:        "COPY heredoc operator with space and escaped space delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  COPY << \\  /dest\nhi\n \n",
			wantCmdName: CmdCopy,
			wantArgs:    []string{"<< \\ ", "/dest"},
			wantHeredocs: []Heredoc{
				{Name: " ", Content: "hi\n", Expand: true},
			},
		},
		{
			name:        "COPY chained heredocs with space after op and escaped space delimiter",
			earthfile:   "VERSION 0.8\nbuild:\n  COPY << \\  <<EOF /dest\nfirst\n \nsecond\nEOF\n",
			wantCmdName: CmdCopy,
			wantArgs:    []string{"<< \\ ", "<<EOF", "/dest"},
			wantHeredocs: []Heredoc{
				{Name: " ", Content: "first\n", Expand: true},
				{Name: "EOF", Content: "second\n", Expand: true},
			},
		},
		{
			name:        "RUN heredoc with space after op and escaped space delimiter before lt redirection",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN cat << \\  <input.txt\nhi\n \n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"cat", "<< \\ ", "<input.txt"},
			wantHeredocs: []Heredoc{
				{Name: " ", Content: "hi\n", Expand: true},
			},
		},
		{
			name:        "RUN heredoc space before continuation and hyphen delimiter keeps chomp false",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN << \\\n-EOF\n\tbody\n-EOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<< -EOF"},
			wantHeredocs: []Heredoc{
				{Name: "-EOF", Content: "\tbody\n", Chomp: false, Expand: true},
			},
		},
		{
			name:        "RUN heredoc single-quoted trailing backslash followed by unquoted continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<'a\\'\\\nb\nhi\na\\b\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"<<'a\\'b"},
			wantHeredocs: []Heredoc{
				{Name: `a\b`, Content: "hi\n", Expand: false},
			},
		},
		{
			name:         "RUN single-quoted non-heredoc lt inside continuation preserves literal text without phantom heredoc",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo <<'a\\\n#<bad\\\nb'\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "<<'a#<badb'"},
			wantHeredocs: nil,
		},
		{
			name:        "RUN single-quoted non-heredoc lt inside continuation paired with valid heredoc",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN cat <<'a\\\n#<bad\\\nb' <<EOF\nhello\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"cat", "<<'a#<badb'", "<<EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "hello\n", Expand: true},
			},
		},
		{
			name:         "RUN double-quoted non-heredoc lt inside continuation preserves literal text without phantom heredoc",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo <<\"a\\\n#<bad\\\nb\"\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "<<\"a#<badb\""},
			wantHeredocs: nil,
		},
		{
			name:        "RUN double-quoted non-heredoc lt inside continuation paired with valid heredoc",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN cat <<\"a\\\n#<bad\\\nb\" <<EOF\nhello\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"cat", "<<\"a#<badb\"", "<<EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "hello\n", Expand: true},
			},
		},
		{
			name:         "RUN control byte inside quoted continuation preserves literal text without phantom heredoc",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo <<'a\\\n#\x01\\\nb'\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "<<'a#\x01b'"},
			wantHeredocs: nil,
		},
		{
			name:        "RUN control byte inside quoted continuation paired with valid heredoc",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN cat <<'a\\\n#\x01\\\nb' <<EOF\nhello\nEOF\n",
			wantCmdName: CmdRun,
			wantArgs:    []string{"cat", "<<'a#\x01b'", "<<EOF"},
			wantHeredocs: []Heredoc{
				{Name: "EOF", Content: "hello\n", Expand: true},
			},
		},
		{
			name:         "RUN escaped quote before lt strips comment continuation via legacy replaceEscape",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo <<\\\"<a\"b\\\n#comment\nc\"\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "<<\\\"<a\"bc\""},
			wantHeredocs: nil,
		},
		{
			name:         "RUN here-string strips comment continuation via legacy replaceEscape",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN cat <<<'a\\\n#comment\nb'\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"cat", "<<<'ab'"},
			wantHeredocs: nil,
		},
		{
			name:         "RUN non-heredoc quoted lt followed by double-quoted continuation strips comment",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo <<'a<b'\"c\\\n#comment\nd\"\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "<<'a<b'\"cd\""},
			wantHeredocs: nil,
		},
		{
			name:         "RUN non-heredoc quoted lt followed by single-quoted backslash keeps quotes synchronized",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo <<'a<b''c\\'d'\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "<<'a<b''c\\'d'"},
			wantHeredocs: nil,
		},
		{
			name:         "RUN non-heredoc quoted lt followed by subshell continuation strips comment",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo <<'a<b'$(echo \"x\\\n#comment\ny\")\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "<<'a<b'$(echo \"xy\")"},
			wantHeredocs: nil,
		},
		{
			name:         "RUN non-heredoc unquoted control byte before double-quoted continuation strips comment",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo <<\x01\"a\\\n#comment\nb\"\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "<<\x01\"ab\""},
			wantHeredocs: nil,
		},
		{
			name:         "RUN non-heredoc escaped control byte before double-quoted continuation strips comment",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo <<\\\x01\"a\\\n#comment\nb\"\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "<<\\\x01\"ab\""},
			wantHeredocs: nil,
		},
		{
			name:         "RUN non-heredoc quoted control byte followed by double-quoted continuation strips comment",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo <<'a\x01b'\"c\\\n#comment\nd\"\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "<<'a\x01b'\"cd\""},
			wantHeredocs: nil,
		},
		{
			name:         "RUN non-heredoc quoted control byte before single-quoted backslash strips comment",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo <<'a\x01b''c\\'d'\"e\\\n#comment\nf\"\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "<<'a\x01b''c\\'d'\"ef\""},
			wantHeredocs: nil,
		},
		{
			name:         "RUN non-heredoc quoted control byte followed by subshell continuation strips comment",
			earthfile:    "VERSION 0.8\nbuild:\n  RUN echo <<'a\x01b'$(echo \"x\\\n#comment\ny\")\n",
			wantCmdName:  CmdRun,
			wantArgs:     []string{"echo", "<<'a\x01b'$(echo \"xy\")"},
			wantHeredocs: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tree, err := Parse("Earthfile", tt.earthfile)
			require.NoError(t, err)
			require.Len(t, tree.Targets, 1)
			require.Len(t, tree.Targets[0].Recipe, 1)

			cmd := tree.Targets[0].Recipe[0].Command
			require.NotNil(t, cmd)
			assert.Equal(t, tt.wantCmdName, cmd.Name)
			assert.Equal(t, tt.wantArgs, cmd.Args)

			for i := range cmd.Heredocs {
				cmd.Heredocs[i].SourceLocation = SourceLocation{}
			}

			assert.Equal(t, tt.wantHeredocs, cmd.Heredocs)
		})
	}
}

func TestParse_HeredocTerminatorRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		earthfile   string
		wantContent string
		wantErr     string
		wantChomp   bool
		wantExpand  bool
	}{
		{
			name:        "leading spaces and trailing whitespace do not terminate non-chomped heredoc",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<EOF\n  EOF\n    EOF\nEOF \nEOF\t\n\tEOF\nEOF\n",
			wantContent: "  EOF\n    EOF\nEOF \nEOF\t\n\tEOF\n",
			wantExpand:  true,
		},
		{
			name:        "leading spaces and trailing whitespace do not terminate tab-chomped heredoc",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<-EOF\n  EOF\n\t  EOF\n\tEOF \n\tEOF\t\n\tEOF\n",
			wantContent: "  EOF\n\t  EOF\n\tEOF \n\tEOF\t\n",
			wantChomp:   true,
			wantExpand:  true,
		},
		{
			name:        "tab-chomped space-padded delimiter terminates cleanly",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<-' EOF '\nbody\n\t EOF \n",
			wantContent: "body\n",
			wantChomp:   true,
			wantExpand:  false,
		},
		{
			name:      "leading spaces fail to terminate <<EOF",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<EOF\n  EOF\n",
			wantErr:   `unterminated heredoc "EOF"`,
		},
		{
			name:      "leading spaces fail to terminate <<-EOF",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<-EOF\n  EOF\n",
			wantErr:   `unterminated heredoc "EOF"`,
		},
		{
			name:      "leading tabs fail to terminate <<EOF",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<EOF\n\tEOF\n",
			wantErr:   `unterminated heredoc "EOF"`,
		},
		{
			name:      "two-heredoc RUN with second unterminated reports lexer error",
			earthfile: "VERSION 0.8\nbuild:\n  RUN cat <<EOF1 <<EOF2\none\nEOF1\ntwo\n",
			wantErr:   `unterminated heredoc "EOF2" (opened at line 3)`,
		},
		{
			name:      "two-heredoc COPY with second unterminated reports lexer error",
			earthfile: "VERSION 0.8\nbuild:\n  COPY <<EOF1 <<EOF2 /dest/\none\nEOF1\ntwo\n",
			wantErr:   `unterminated heredoc "EOF2" (opened at line 3)`,
		},
		{
			name:      "heredoc delimiter rejects unclosed trailing single quote after backslash",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<'a\\'b'\nbody\n",
			wantErr:   "unclosed single quote",
		},
		{
			name:      "run heredoc delimiter rejects unclosed single quote at LF",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<'EOF\n    # don't do this\n    RUN echo ok\n",
			wantErr:   "unclosed single quote",
		},
		{
			name:      "run heredoc delimiter rejects unclosed double quote at LF",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<\"EOF\n    # say \"hi\n    RUN echo ok\n",
			wantErr:   "unclosed double quote",
		},
		{
			name:      "copy heredoc delimiter rejects unclosed single quote at LF",
			earthfile: "VERSION 0.8\nbuild:\n  COPY <<'EOF\n' /dest\n",
			wantErr:   "unclosed single quote",
		},
		{
			name:      "run heredoc delimiter rejects unclosed single quote at CRLF",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<'EOF\r\n# don't\r\n",
			wantErr:   "unclosed single quote",
		},
		{
			name:        "run heredoc double-quoted delimiter allows explicit backslash line continuation",
			earthfile:   "VERSION 0.8\nbuild:\n  RUN <<\"EO\\\nF\"\nbody\nEOF\n",
			wantContent: "body\n",
			wantExpand:  false,
		},
		{
			name:      "run heredoc double-quoted delimiter rejects continuation with comment",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<\"EO\\ # comment\nF\"\nbody\nEOF\n",
			wantErr:   "unclosed double quote",
		},
		{
			name:      "run heredoc double-quoted delimiter with backslash-hash rejects unclosed quote before quoted body",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<\"a\\#b\necho \"hi\"\n",
			wantErr:   "unclosed double quote",
		},
		{
			name:      "run heredoc single-quoted delimiter rejects backslash followed by bare CR",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<'E\\\rOF'\nbody\n",
			wantErr:   "unclosed single quote",
		},
		{
			name:      "run heredoc double-quoted delimiter rejects escaped backslash before newline",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<\"a\\\\\nb\"\nbody\n",
			wantErr:   "unclosed double quote",
		},
		{
			name:      "run bare CR after unquoted backslash does not swallow CR into continuation",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<a\\\rb\n",
			wantErr:   `unknown command keyword: "b"`,
		},
		{
			name:      "run bare CR after backslash-hash comment is not a heredoc",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<\\#comment\rbody\n#comment\n",
			wantErr:   `unknown command keyword: "body"`,
		},
		{
			name:      "run bare CR after delimiter backslash-hash comment is not a heredoc",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<a\\#comment\rb\n",
			wantErr:   `unknown command keyword: "b"`,
		},
		{
			name:      "run bare CR after continuation comment does not act as continuation line break",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<a\\ # comment\rb\n",
			wantErr:   `unknown command keyword: "b"`,
		},
		{
			name:      "run bare CR after multi-space continuation comment is not a heredoc",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<a\\   #comment\rb\n",
			wantErr:   `unknown command keyword: "b"`,
		},
		{
			name:      "copy rejects continuation heredoc as destination",
			earthfile: "VERSION 0.8\nbuild:\n  COPY <<REAL <\\\n<dest\nbody\nREAL\ndestbody\ndest\n",
			wantErr:   "COPY cannot accept a heredoc as a destination",
		},
		{
			name:      "run continued-line comment before bare CR breaks line instead of forming heredoc",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<\\\n  #comment\rb\n",
			wantErr:   `unknown command keyword: "b"`,
		},
		{
			name:      "run heredoc continued-line comment at EOF reports original delimiter",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<EOF\\\n#comment",
			wantErr:   `unterminated heredoc "EOF"`,
		},
		{
			name:      "run two heredocs with continued-line comment before body delimiter reports body unterminated",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<REAL <<\\\n#comment\nbody\nREAL\n",
			wantErr:   `unterminated heredoc "body" (opened at line 3)`,
		},
		{
			name:      "run two heredocs with continued-line comment ending in bare CR errors via header check",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<REAL <<\\\n#comment\rb\nREAL\n",
			wantErr:   `heredoc "REAL" header must end with LF or CRLF (opened at line 3)`,
		},
		{
			name:      "run heredoc header ending with bare CR rejected",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<EOF\rbody\nEOF\n",
			wantErr:   `heredoc "EOF" header must end with LF or CRLF (opened at line 3)`,
		},
		{
			name:      "run heredoc header with comment ending with bare CR rejected",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<EOF # comment\rbody\nEOF\n",
			wantErr:   `heredoc "EOF" header must end with LF or CRLF (opened at line 3)`,
		},
		{
			name:      "run heredoc continued-line comment ending with bare CR rejected",
			earthfile: "VERSION 0.8\nbuild:\n  RUN <<EOF\\\n  #comment\rb\n",
			wantErr:   `heredoc "EOF" header must end with LF or CRLF (opened at line 3)`,
		},
		{
			name:      "run heredoc escaped space delimiter ending with bare CR rejected",
			earthfile: "VERSION 0.8\nbuild:\n  RUN << \\ \rb\n \n",
			wantErr:   `heredoc " " header must end with LF or CRLF (opened at line 3)`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tree, err := Parse("Earthfile", tt.earthfile)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			require.Len(t, tree.Targets, 1)
			require.Len(t, tree.Targets[0].Recipe, 1)
			cmd := tree.Targets[0].Recipe[0].Command
			require.NotNil(t, cmd)
			require.Len(t, cmd.Heredocs, 1)
			assert.Equal(t, tt.wantContent, cmd.Heredocs[0].Content)
			assert.Equal(t, tt.wantChomp, cmd.Heredocs[0].Chomp)
			assert.Equal(t, tt.wantExpand, cmd.Heredocs[0].Expand)
		})
	}
}

func TestHeredoc_JSONMarshalV2(t *testing.T) {
	t.Parallel()

	zeroH := Heredoc{Name: "EOF", Content: "hi\n"}
	zeroBytes, err := json.Marshal(zeroH)
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":"EOF","content":"hi\n"}`, string(zeroBytes))

	fullH := Heredoc{
		Name:           "IN1",
		Content:        "\thi\n",
		FileDescriptor: 3,
		Chomp:          true,
		Expand:         true,
	}
	fullBytes, err := json.Marshal(fullH)
	require.NoError(t, err)
	assert.JSONEq(
		t,
		`{"name":"IN1","content":"\thi\n","fileDescriptor":3,"chomp":true,"expand":true}`,
		string(fullBytes),
	)
}

func TestParse_HeredocNestedBlocks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		earthfile string
		want      Tree
	}{
		{
			name: "IF block with column-0 <<EOF and <<-EOF followed by indented statements",
			earthfile: "VERSION 0.8\n" +
				"build:\n" +
				"  IF [ \"$A\" = \"1\" ]\n" +
				"    RUN <<EOF\n" +
				"col0-if\n" +
				"EOF\n" +
				"    RUN <<-EOF\n" +
				"\tindented-if\n" +
				"EOF\n" +
				"    RUN echo after-heredoc-in-if\n" +
				"  END\n" +
				"  RUN echo after-if\n",
			want: Tree{
				Version: &Version{Args: []string{"0.8"}},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								If: &IfStatement{
									Expression: []string{"[", "\"$A\"", "=", "\"1\"", "]"},
									IfBody: Block{
										{
											Command: &Command{
												Name: CmdRun,
												Args: []string{"<<EOF"},
												Heredocs: []Heredoc{
													{Name: "EOF", Content: "col0-if\n", Expand: true},
												},
											},
										},
										{
											Command: &Command{
												Name: CmdRun,
												Args: []string{"<<-EOF"},
												Heredocs: []Heredoc{
													{Name: "EOF", Content: "\tindented-if\n", Chomp: true, Expand: true},
												},
											},
										},
										{
											Command: &Command{
												Name: CmdRun,
												Args: []string{"echo", "after-heredoc-in-if"},
											},
										},
									},
								},
							},
							{
								Command: &Command{
									Name: CmdRun,
									Args: []string{"echo", "after-if"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "FOR block with column-0 <<EOF and <<-EOF followed by indented statements",
			earthfile: "VERSION 0.8\n" +
				"build:\n" +
				"  FOR item IN a b\n" +
				"    RUN <<EOF\n" +
				"col0-for\n" +
				"EOF\n" +
				"    RUN <<-EOF\n" +
				"\tindented-for\n" +
				"EOF\n" +
				"    RUN echo after-heredoc-in-for\n" +
				"  END\n" +
				"  RUN echo after-for\n",
			want: Tree{
				Version: &Version{Args: []string{"0.8"}},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								For: &ForStatement{
									Args: []string{"item", "IN", "a", "b"},
									Body: Block{
										{
											Command: &Command{
												Name: CmdRun,
												Args: []string{"<<EOF"},
												Heredocs: []Heredoc{
													{Name: "EOF", Content: "col0-for\n", Expand: true},
												},
											},
										},
										{
											Command: &Command{
												Name: CmdRun,
												Args: []string{"<<-EOF"},
												Heredocs: []Heredoc{
													{Name: "EOF", Content: "\tindented-for\n", Chomp: true, Expand: true},
												},
											},
										},
										{
											Command: &Command{
												Name: CmdRun,
												Args: []string{"echo", "after-heredoc-in-for"},
											},
										},
									},
								},
							},
							{
								Command: &Command{
									Name: CmdRun,
									Args: []string{"echo", "after-for"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "TRY FINALLY block with column-0 <<EOF and <<-EOF followed by indented statements",
			earthfile: "VERSION 0.8\n" +
				"build:\n" +
				"  TRY\n" +
				"    RUN <<EOF\n" +
				"col0-try\n" +
				"EOF\n" +
				"    RUN echo after-heredoc-in-try\n" +
				"  FINALLY\n" +
				"    RUN <<-EOF\n" +
				"\tcol0-finally\n" +
				"EOF\n" +
				"    RUN echo after-heredoc-in-finally\n" +
				"  END\n" +
				"  RUN echo after-try\n",
			want: Tree{
				Version: &Version{Args: []string{"0.8"}},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								Try: &TryStatement{
									TryBody: Block{
										{
											Command: &Command{
												Name: CmdRun,
												Args: []string{"<<EOF"},
												Heredocs: []Heredoc{
													{Name: "EOF", Content: "col0-try\n", Expand: true},
												},
											},
										},
										{
											Command: &Command{
												Name: CmdRun,
												Args: []string{"echo", "after-heredoc-in-try"},
											},
										},
									},
									FinallyBody: &Block{
										{
											Command: &Command{
												Name: CmdRun,
												Args: []string{"<<-EOF"},
												Heredocs: []Heredoc{
													{Name: "EOF", Content: "\tcol0-finally\n", Chomp: true, Expand: true},
												},
											},
										},
										{
											Command: &Command{
												Name: CmdRun,
												Args: []string{"echo", "after-heredoc-in-finally"},
											},
										},
									},
								},
							},
							{
								Command: &Command{
									Name: CmdRun,
									Args: []string{"echo", "after-try"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "FUNCTION block with column-0 <<EOF and <<-EOF followed by indented statements",
			earthfile: "VERSION 0.8\n" +
				"FUNCTION MY_FUNC\n" +
				"  RUN <<EOF\n" +
				"col0-func\n" +
				"EOF\n" +
				"  RUN <<-EOF\n" +
				"\tindented-func\n" +
				"EOF\n" +
				"  RUN echo after-heredoc-in-func\n",
			want: Tree{
				Version: &Version{Args: []string{"0.8"}},
				Functions: []Function{
					{
						Name: "FUNCTION MY_FUNC",
						Recipe: Block{
							{
								Command: &Command{
									Name: CmdRun,
									Args: []string{"<<EOF"},
									Heredocs: []Heredoc{
										{Name: "EOF", Content: "col0-func\n", Expand: true},
									},
								},
							},
							{
								Command: &Command{
									Name: CmdRun,
									Args: []string{"<<-EOF"},
									Heredocs: []Heredoc{
										{Name: "EOF", Content: "\tindented-func\n", Chomp: true, Expand: true},
									},
								},
							},
							{
								Command: &Command{
									Name: CmdRun,
									Args: []string{"echo", "after-heredoc-in-func"},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "IF block with keyword END heredoc delimiter closes on block END",
			earthfile: "VERSION 0.8\n" +
				"build:\n" +
				"  IF [ \"$A\" = \"1\" ]\n" +
				"    RUN <<END\n" +
				"echo hi\n" +
				"END\n" +
				"  END\n",
			want: Tree{
				Version: &Version{Args: []string{"0.8"}},
				Targets: []Target{
					{
						Name: "build",
						Recipe: Block{
							{
								If: &IfStatement{
									Expression: []string{"[", "\"$A\"", "=", "\"1\"", "]"},
									IfBody: Block{
										{
											Command: &Command{
												Name: CmdRun,
												Args: []string{"<<END"},
												Heredocs: []Heredoc{
													{Name: "END", Content: "echo hi\n", Expand: true},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := Parse("Earthfile", tt.earthfile)
			require.NoError(t, err)
			assert.Empty(t, cmp.Diff(tt.want, got, cmpopts.IgnoreTypes(SourceLocation{})))
		})
	}
}

func TestParse_WithSubcommandIgnoresHeredoc(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		earthfile string
		wantCmd   Cmd
		wantArgs  []string
	}{
		{
			name:      "WITH RUN",
			earthfile: "VERSION 0.8\nbuild:\n  WITH RUN <<EOF\n  END\n",
			wantCmd:   CmdRun,
			wantArgs:  []string{"<<EOF"},
		},
		{
			name:      "WITH COPY",
			earthfile: "VERSION 0.8\nbuild:\n  WITH COPY <<EOF\n  END\n",
			wantCmd:   CmdCopy,
			wantArgs:  []string{"<<EOF"},
		},
		{
			name:      "WITH RUN uses legacy escape handling",
			earthfile: "VERSION 0.8\nbuild:\n  WITH RUN <<'a\\\n#c\nb'\n  END\n",
			wantCmd:   CmdRun,
			wantArgs:  []string{"<<'ab'"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := Parse("Earthfile", tt.earthfile)
			require.NoError(t, err)
			require.Len(t, got.Targets, 1)
			require.Len(t, got.Targets[0].Recipe, 1)

			withStmt := got.Targets[0].Recipe[0].With
			require.NotNil(t, withStmt)
			assert.Equal(t, tt.wantCmd, withStmt.Command.Name)
			assert.Equal(t, tt.wantArgs, withStmt.Command.Args)
			assert.Empty(t, withStmt.Command.Heredocs)
		})
	}
}
