package earthfile2llb

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/EarthBuild/earthbuild/domain"
	"github.com/EarthBuild/earthbuild/earthfile2llb/cmdopts"
	"github.com/EarthBuild/earthbuild/features"
	"github.com/EarthBuild/earthbuild/internal/earthfile"
	"github.com/EarthBuild/earthbuild/util/llbutil/llbfactory"
	"github.com/EarthBuild/earthbuild/variables"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandleRun_Heredocs(t *testing.T) {
	t.Parallel()

	t.Run("multi-heredoc RUN reconstitutes into single shell exec", func(t *testing.T) {
		t.Parallel()

		c := newTestConverter(t)
		i := &Interpreter{converter: c, log: c.opt.Log}
		cmd := earthfile.Command{
			Name: earthfile.CmdRun,
			Args: []string{"cat", "<<EOF1", ";", "cat", "<<EOF2"},
			Heredocs: []earthfile.Heredoc{
				{Name: "EOF1", Content: "one\n", Expand: true},
				{Name: "EOF2", Content: "two\n", Expand: true},
			},
		}

		require.NoError(t, i.handleRun(t.Context(), cmd))

		ops := marshalStateOps(t, c.mts.Final.MainState)
		require.Len(t, ops.execs, 1)

		execArgs := ops.execs[0].GetMeta().GetArgs()
		require.Len(t, execArgs, 3)
		assert.Equal(t, []string{shellPath, "-c"}, execArgs[:2])
		assert.Contains(t, execArgs[2], "cat <<EOF1 ; cat <<EOF2\none\nEOF1\ntwo\nEOF2\n")
	})

	t.Run("RUN heredoc does not expand variables in Go and exports active ARG via shell", func(t *testing.T) {
		t.Parallel()

		c := newTestConverter(t)
		_, _, err := c.varCollection.DeclareVar("MSG", variables.AsArg(), variables.WithValue("hi"))
		require.NoError(t, err)

		i := &Interpreter{converter: c, log: c.opt.Log}
		cmd := earthfile.Command{
			Name: earthfile.CmdRun,
			Args: []string{"<<EOF"},
			Heredocs: []earthfile.Heredoc{
				{Name: "EOF", Content: "echo \"$(echo runtime)\" \"$MSG\"\n", Expand: true},
			},
		}

		require.NoError(t, i.handleRun(t.Context(), cmd))

		ops := marshalStateOps(t, c.mts.Final.MainState)
		require.Len(t, ops.execs, 1)

		execArgs := ops.execs[0].GetMeta().GetArgs()
		require.Len(t, execArgs, 3)
		assert.Contains(t, execArgs[2], "MSG=hi")
		assert.Contains(t, execArgs[2], "echo \"$(echo runtime)\" \"$MSG\"\n")
	})

	t.Run("permission and push-only checks run cleanly on heredoc RUN", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name            string
			wantErr         string
			args            []string
			allowPrivileged bool
			pushOnlyAllowed bool
		}{
			{
				name:            "privileged denied without allowPrivileged",
				args:            []string{"--privileged", "<<EOF"},
				allowPrivileged: false,
				wantErr:         "Permission denied: unwilling to run privileged command",
			},
			{
				name:            "non-push denied after push",
				args:            []string{"<<EOF"},
				allowPrivileged: true,
				pushOnlyAllowed: true,
				wantErr:         "no non-push commands allowed after a --push",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				c := newTestConverter(t)
				i := &Interpreter{
					converter:       c,
					log:             c.opt.Log,
					allowPrivileged: tt.allowPrivileged,
					pushOnlyAllowed: tt.pushOnlyAllowed,
				}
				cmd := earthfile.Command{
					Name: earthfile.CmdRun,
					Args: tt.args,
					Heredocs: []earthfile.Heredoc{
						{Name: "EOF", Content: "echo hi\n", Expand: true},
					},
				}

				err := i.handleRun(t.Context(), cmd)
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			})
		}
	})

	t.Run("flag parsing swallowing heredoc declaration fails closed", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name             string
			earthfile        string
			wantErr          string
			wantExecContains string
		}{
			{
				name: "secret flag swallowing <<EOF fails closed",
				earthfile: `VERSION 0.8
FROM scratch
RUN --secret <<EOF
echo hi
EOF
`,
				wantErr: "RUN heredoc count (1) does not match remaining declarations (0)",
			},
			{
				name: "mount flag swallowing <<EOF before echo hi fails closed",
				earthfile: `VERSION 0.8
FROM scratch
RUN --mount <<EOF echo hi
echo hi
EOF
`,
				wantErr: "RUN heredoc count (1) does not match remaining declarations (0)",
			},
			{
				name: "secret flag swallowing first of two heredocs fails closed",
				earthfile: `VERSION 0.8
FROM scratch
RUN --secret <<EOF1 cat <<EOF2
one
EOF1
two
EOF2
`,
				wantErr: `RUN heredoc declaration "<<EOF2" does not match parsed heredoc`,
			},
			{
				name: "valid --secret FOO=+secrets/foo <<EOF succeeds",
				earthfile: `VERSION 0.8
FROM scratch
RUN --secret FOO=+secrets/foo <<EOF
echo hi
EOF
`,
				wantExecContains: "echo hi\n",
			},
			{
				name: "valid --mount type=cache,target=/cache <<EOF succeeds",
				earthfile: `VERSION 0.8
FROM scratch
RUN --mount type=cache,target=/cache <<EOF
echo hi
EOF
`,
				wantExecContains: "echo hi\n",
			},
			{
				name: "valid -- --no-cache <<EOF succeeds",
				earthfile: `VERSION 0.8
FROM scratch
RUN -- --no-cache <<EOF
echo hi
EOF
`,
				wantExecContains: "--no-cache <<EOF\necho hi\nEOF\n",
			},
			{
				name: "valid multi-heredoc shell redirection succeeds",
				earthfile: `VERSION 0.8
FROM scratch
RUN cat <<EOF1 > a; cat <<EOF2 > b
one
EOF1
two
EOF2
`,
				wantExecContains: "cat <<EOF1 > a; cat <<EOF2 > b\none\nEOF1\ntwo\nEOF2\n",
			},
			{
				name: "valid FD heredoc succeeds",
				earthfile: `VERSION 0.8
FROM scratch
RUN 3<<IN1 cat <&3
hello
IN1
`,
				wantExecContains: "3<<IN1 cat <&3\nhello\nIN1\n",
			},
			{
				name: "POSIX subshell RUN heredoc succeeds",
				earthfile: `VERSION 0.8
FROM scratch
RUN ( cd /tmp && cat <<EOF > out )
hello
EOF
`,
				wantExecContains: "( cd /tmp && cat <<EOF > out )\nhello\nEOF\n",
			},
			{
				name: "flagged POSIX subshell plus second heredoc succeeds in order",
				earthfile: `VERSION 0.8
FROM scratch
RUN --no-cache ( cat <<EOF1 ) && cat <<EOF2
one
EOF1
two
EOF2
`,
				wantExecContains: "( cat <<EOF1 ) && cat <<EOF2\none\nEOF1\ntwo\nEOF2\n",
			},
			{
				name: "expanded bool flag with double-dash and POSIX subshell heredoc succeeds",
				earthfile: `VERSION 0.8
FROM scratch
ARG FLAG=true
RUN --no-cache=$FLAG -- ( cat <<EOF )
hello
EOF
`,
				wantExecContains: "( cat <<EOF )\nhello\nEOF\n",
			},
			{
				name: "secret flag swallowing paren-grouped heredoc fails closed",
				earthfile: `VERSION 0.8
FROM scratch
RUN --secret (foo <<EOF ) echo hi
secret
EOF
`,
				wantErr: "RUN heredoc count (1) does not match remaining declarations (0)",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				ef, err := earthfile.Parse("Earthfile", tt.earthfile)
				require.NoError(t, err)

				c := newTestConverter(t)
				interp := newInterpreter(
					c,
					domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
					true,
					false,
					c.opt.Log,
					nil,
				)

				err = interp.Run(t.Context(), ef)
				ops := marshalStateOps(t, c.mts.Final.MainState)

				if tt.wantErr != "" {
					require.ErrorContains(t, err, tt.wantErr)
					assert.Empty(t, ops.execs)

					return
				}

				require.NoError(t, err)
				require.Len(t, ops.execs, 1)

				execArgs := ops.execs[0].GetMeta().GetArgs()
				require.GreaterOrEqual(t, len(execArgs), 3)
				assert.Contains(t, execArgs[2], tt.wantExecContains)
			})
		}
	})
}

func TestHandleCopy_HeredocValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		wantErr        string
		wantCustomName string
		args           []string
		heredocs       []earthfile.Heredoc
		wantCopySrcs   []string
		wantCopyDests  []string
		wantMkfiles    []string
		wantCopies     int
		local          bool
	}{
		{
			name:    "locally heredoc rejected",
			local:   true,
			args:    []string{"<<EOF", "/dest/path"},
			wantErr: "COPY with heredoc is not supported in LOCALLY targets",
		},
		{
			name:    "missing destination with heredoc last rejected",
			args:    []string{"regular-file.txt", "<<EOF"},
			wantErr: "cannot be a heredoc; missing destination path",
		},
		{
			name:           "mixed local file then heredoc succeeds",
			args:           []string{"regular-file.txt", "<<EOF", "/dest/"},
			wantCopies:     2,
			wantCustomName: "COPY regular-file.txt <<EOF /dest/",
		},
		{
			name:           "mixed heredoc then local file succeeds",
			args:           []string{"<<EOF", "regular-file.txt", "/dest/"},
			wantCopies:     2,
			wantCustomName: "COPY <<EOF regular-file.txt /dest/",
		},
		{
			name:           "heredoc before local file produces LocalSrcs before Files",
			args:           []string{"<<EOF", "local.txt", "/dest/"},
			wantCopies:     2,
			wantCopySrcs:   []string{"/local.txt", "/EOF"},
			wantCopyDests:  []string{"/dest/", "/dest/"},
			wantMkfiles:    []string{"/EOF"},
			wantCustomName: "COPY <<EOF local.txt /dest/",
		},
		{
			name:           "mixed local dir with --dir and heredoc succeeds",
			args:           []string{"--dir", "mydir", "<<EOF", "/dest/"},
			wantCopies:     2,
			wantCustomName: "COPY --dir mydir <<EOF /dest/",
		},
		{
			name:           "mixed local file with --keep-own and heredoc succeeds",
			args:           []string{"--keep-own", "regular-file.txt", "<<EOF", "/dest/"},
			wantCopies:     2,
			wantCustomName: "COPY regular-file.txt <<EOF /dest/",
		},
		{
			name:    "mixed artifact and heredoc rejected",
			args:    []string{"+target/artifact", "<<EOF", "/dest/"},
			wantErr: "combining artifacts and heredocs in a single COPY command is not allowed",
		},
		{
			name:    "mixed params-form artifact and heredoc rejected",
			args:    []string{"(+target/artifact --ARG=1)", "<<EOF", "/dest/"},
			wantErr: "combining artifacts and heredocs in a single COPY command is not allowed",
		},
		{
			name: "mismatched heredoc slice count fails",
			args: []string{"regular-file.txt", "<<EOF", "/dest/"},
			heredocs: []earthfile.Heredoc{
				{Name: "unused", Content: "x\n", Expand: true},
				{Name: "EOF", Content: "hello\n", Expand: true},
			},
			wantErr: "heredoc declaration",
		},
		{
			name:    "dir flag rejected when no local sources",
			args:    []string{"--dir", "<<EOF", "/dest/"},
			wantErr: "COPY --dir requires at least one local source when used with heredoc",
		},
		{
			name:    "symlink-no-follow rejected",
			args:    []string{"--symlink-no-follow", "<<EOF", "/dest/"},
			wantErr: "COPY --symlink-no-follow is not supported with heredoc",
		},
		{
			name:    "platform rejected",
			args:    []string{"--platform=linux/amd64", "<<EOF", "/dest/"},
			wantErr: "COPY --platform is not supported with heredoc",
		},
		{
			name:    "keep-own rejected when no local sources",
			args:    []string{"--keep-own", "<<EOF", "/dest/"},
			wantErr: "COPY --keep-own requires at least one local source when used with heredoc",
		},
		{
			name:    "allow-privileged rejected",
			args:    []string{"--allow-privileged", "<<EOF", "/dest/"},
			wantErr: "COPY --allow-privileged is not supported with heredoc",
		},
		{
			name:    "build-arg rejected",
			args:    []string{"--build-arg=FOO=bar", "<<EOF", "/dest/"},
			wantErr: "COPY --build-arg is not supported with heredoc",
		},
		{
			name:    "pass-args rejected",
			args:    []string{"--pass-args", "<<EOF", "/dest/"},
			wantErr: "COPY --pass-args is not supported with heredoc",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			heredocs := tt.heredocs
			if heredocs == nil {
				heredocs = []earthfile.Heredoc{
					{Name: "EOF", Content: "hello\n", Expand: true},
				}
			}

			c := newTestConverter(t)
			c.buildContextFactory = llbfactory.Local("context")
			c.opt.LocalStateCache = NewSharedLocalStateCache()

			i := &Interpreter{converter: c, local: tt.local, log: c.opt.Log}
			cmd := earthfile.Command{
				Name:     earthfile.CmdCopy,
				Args:     tt.args,
				Heredocs: heredocs,
			}
			err := i.handleCopy(t.Context(), cmd)

			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)

				return
			}

			require.NoError(t, err)

			ops := marshalStateOps(t, c.mts.Final.MainState)
			assert.Len(t, ops.copies, tt.wantCopies)

			if tt.wantCopySrcs != nil {
				gotSrcs := make([]string, 0, len(ops.copies))
				gotDests := make([]string, 0, len(ops.copies))

				for _, cp := range ops.copies {
					gotSrcs = append(gotSrcs, cp.GetSrc())
					gotDests = append(gotDests, cp.GetDest())
				}

				assert.Equal(t, tt.wantCopySrcs, gotSrcs)
				assert.Equal(t, tt.wantCopyDests, gotDests)
			}

			if tt.wantMkfiles != nil {
				gotMkfiles := make([]string, 0, len(ops.mkfiles))
				for _, mf := range ops.mkfiles {
					gotMkfiles = append(gotMkfiles, mf.GetPath())
				}

				assert.Equal(t, tt.wantMkfiles, gotMkfiles)
			}

			if tt.wantCustomName != "" {
				assert.True(
					t,
					slices.ContainsFunc(ops.customNames, func(cn string) bool {
						return strings.HasSuffix(cn, tt.wantCustomName)
					}),
					"custom names %v did not contain %q",
					ops.customNames,
					tt.wantCustomName,
				)
			}
		})
	}
}

func TestProcessCopyHeredoc_PreservesCRLF(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		decl        string
		wantContent string
		heredoc     earthfile.Heredoc
	}{
		{
			name: "quoted raw CRLF preserved",
			decl: "<<'EOF'",
			heredoc: earthfile.Heredoc{
				Name:    "EOF",
				Content: "a=1\r\nb=2\r\n",
			},
			wantContent: "a=1\r\nb=2\r\n",
		},
		{
			name: "unquoted expanded CRLF preserved",
			decl: "<<EOF",
			heredoc: earthfile.Heredoc{
				Name:    "EOF",
				Content: "k=$FOO\r\n",
				Expand:  true,
			},
			wantContent: "k=bar\r\n",
		},
		{
			name: "tab-chomped CRLF preserved",
			decl: "<<-'EOF'",
			heredoc: earthfile.Heredoc{
				Name:    "EOF",
				Content: "\ta=1\r\n\tb=2\r\n",
				Chomp:   true,
			},
			wantContent: "a=1\r\nb=2\r\n",
		},
		{
			name: "unquoted dockerfile escapes and shell-outs preserved",
			decl: "<<EOF",
			heredoc: earthfile.Heredoc{
				Name:    "EOF",
				Content: "\"$FOO\" $(CC) \\\\ \\$\n",
				Expand:  true,
			},
			wantContent: "\"bar\" $(CC) \\ $\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newTestConverter(t)
			_, _, err := c.varCollection.DeclareVar(
				"FOO",
				variables.AsArg(),
				variables.WithValue("bar"),
			)
			require.NoError(t, err)

			i := &Interpreter{converter: c, log: c.opt.Log}
			cmd := earthfile.Command{
				Name:     earthfile.CmdCopy,
				Args:     []string{tt.decl, "/etc/app.conf"},
				Heredocs: []earthfile.Heredoc{tt.heredoc},
			}

			err = i.processCopyHeredoc(t.Context(), cmd, cmdopts.Copy{}, []string{tt.decl}, "/etc/app.conf")
			require.NoError(t, err)

			ops := marshalStateOps(t, c.mts.Final.MainState)
			require.Len(t, ops.mkfiles, 1)
			assert.Equal(t, []byte(tt.wantContent), ops.mkfiles[0].GetData())
		})
	}
}

func TestInterpreter_HeredocEscapedAndParenDelimiters(t *testing.T) {
	t.Parallel()

	copyCases := []struct {
		name           string
		earthfile      string
		wantMkfilePath string
		wantData       string
		wantCustomName string
	}{
		{
			name: "COPY escaped single quote delimiter",
			earthfile: `VERSION 0.8
FROM scratch
COPY <<eo\'f /dest
hello
eo'f
`,
			wantMkfilePath: "/eo'f",
			wantData:       "hello\n",
			wantCustomName: "COPY <<eo'f /dest",
		},
		{
			name: "COPY mixed single quote and escaped quote delimiter",
			earthfile: `VERSION 0.8
FROM scratch
COPY <<'e'o\'f /dest
hello
eo'f
`,
			wantMkfilePath: "/eo'f",
			wantData:       "hello\n",
			wantCustomName: "COPY <<eo'f /dest",
		},
		{
			name: "COPY escaped double quote inside double-quoted delimiter",
			earthfile: `VERSION 0.8
FROM scratch
COPY <<"a\"b" /dest
hello
a"b
`,
			wantMkfilePath: `/a"b`,
			wantData:       "hello\n",
			wantCustomName: `COPY <<a"b /dest`,
		},
		{
			name: "COPY single-quoted space delimiter",
			earthfile: `VERSION 0.8
FROM scratch
COPY <<'one two' /dest
hello
one two
`,
			wantMkfilePath: "/one two",
			wantData:       "hello\n",
			wantCustomName: "COPY <<one two /dest",
		},
		{
			name: "COPY single-quoted space-padded delimiter",
			earthfile: `VERSION 0.8
FROM scratch
COPY <<' EOF ' /dest
hello
 EOF 
`,
			wantMkfilePath: "/ EOF ",
			wantData:       "hello\n",
			wantCustomName: "COPY << EOF  /dest",
		},
		{
			name: "COPY unescaped paren delimiter",
			earthfile: `VERSION 0.8
FROM scratch
COPY <<(a /dest
hello
(a
`,
			wantMkfilePath: "/(a",
			wantData:       "hello\n",
			wantCustomName: "COPY <<(a /dest",
		},
		{
			name: "COPY POSIX single-quoted delimiter ending in backslash",
			earthfile: `VERSION 0.8
FROM scratch
COPY <<'a\' /dest
hello
a\
`,
			wantMkfilePath: `/a\`,
			wantData:       "hello\n",
			wantCustomName: `COPY <<a\ /dest`,
		},
	}

	for _, tt := range copyCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ef, err := earthfile.Parse("Earthfile", tt.earthfile)
			require.NoError(t, err)

			c := newTestConverter(t)
			interp := newInterpreter(
				c,
				domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
				true,
				false,
				c.opt.Log,
				nil,
			)
			require.NoError(t, interp.Run(t.Context(), ef))

			ops := marshalStateOps(t, c.mts.Final.MainState)
			require.Len(t, ops.mkfiles, 1)
			assert.Equal(t, tt.wantMkfilePath, ops.mkfiles[0].GetPath())
			assert.Equal(t, []byte(tt.wantData), ops.mkfiles[0].GetData())
			require.Len(t, ops.copies, 1)
			assert.Equal(t, "/dest", ops.copies[0].GetDest())
			assert.True(
				t,
				slices.ContainsFunc(ops.customNames, func(cn string) bool {
					return strings.HasSuffix(cn, tt.wantCustomName)
				}),
				"custom names %v did not contain %q",
				ops.customNames,
				tt.wantCustomName,
			)
		})
	}

	t.Run("RUN escaped single quote delimiter with command", func(t *testing.T) {
		t.Parallel()

		const efSrc = `VERSION 0.8
FROM scratch
RUN <<eo\'f sh
echo hi
eo'f
`

		ef, err := earthfile.Parse("Earthfile", efSrc)
		require.NoError(t, err)

		c := newTestConverter(t)
		interp := newInterpreter(
			c,
			domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
			true,
			false,
			c.opt.Log,
			nil,
		)
		require.NoError(t, interp.Run(t.Context(), ef))

		ops := marshalStateOps(t, c.mts.Final.MainState)
		require.Len(t, ops.execs, 1)

		execArgs := ops.execs[0].GetMeta().GetArgs()
		require.Len(t, execArgs, 3)
		assert.Equal(t, []string{shellPath, "-c"}, execArgs[:2])
		assert.Contains(t, execArgs[2], "<<eo\\'\"'\"'f sh\necho hi\neo'\"'\"'f\n")
	})

	t.Run("RUN subshell with POSIX single-quoted delimiter ending in backslash", func(t *testing.T) {
		t.Parallel()

		const efSrc = `VERSION 0.8
FROM scratch
RUN ( cat <<'EOF\' )
hello
EOF\
`

		ef, err := earthfile.Parse("Earthfile", efSrc)
		require.NoError(t, err)

		c := newTestConverter(t)
		interp := newInterpreter(
			c,
			domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
			true,
			false,
			c.opt.Log,
			nil,
		)
		require.NoError(t, interp.Run(t.Context(), ef))

		ops := marshalStateOps(t, c.mts.Final.MainState)
		require.Len(t, ops.execs, 1)

		execArgs := ops.execs[0].GetMeta().GetArgs()
		require.Len(t, execArgs, 3)
		assert.Equal(t, []string{shellPath, "-c"}, execArgs[:2])
		assert.Contains(t, execArgs[2], "( cat <<'\"'\"'EOF\\'\"'\"' )\nhello\nEOF\\\n")
	})

	t.Run("RUN subshell with quoted paren delimiter", func(t *testing.T) {
		t.Parallel()

		const efSrc = `VERSION 0.8
FROM scratch
RUN ( cat <<'a)' ) && echo ok
hello
a)
`

		ef, err := earthfile.Parse("Earthfile", efSrc)
		require.NoError(t, err)

		c := newTestConverter(t)
		interp := newInterpreter(
			c,
			domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
			true,
			false,
			c.opt.Log,
			nil,
		)
		require.NoError(t, interp.Run(t.Context(), ef))

		ops := marshalStateOps(t, c.mts.Final.MainState)
		require.Len(t, ops.execs, 1)

		execArgs := ops.execs[0].GetMeta().GetArgs()
		require.Len(t, execArgs, 3)
		assert.Equal(t, []string{shellPath, "-c"}, execArgs[:2])
		assert.Contains(t, execArgs[2], "( cat <<'\"'\"'a)'\"'\"' ) && echo ok\nhello\na)\n")
	})

	t.Run("RUN double-quoted delimiter with escaped backtick", func(t *testing.T) {
		t.Parallel()

		const efSrc = "VERSION 0.8\nFROM scratch\nRUN cat <<\"a\\`b\"\nhello\na`b\n"

		ef, err := earthfile.Parse("Earthfile", efSrc)
		require.NoError(t, err)
		require.Len(t, ef.BaseRecipe, 2)
		require.NotNil(t, ef.BaseRecipe[1].Command)
		require.Len(t, ef.BaseRecipe[1].Command.Heredocs, 1)
		assert.Equal(t, "a`b", ef.BaseRecipe[1].Command.Heredocs[0].Name)
		assert.False(t, ef.BaseRecipe[1].Command.Heredocs[0].Expand)

		c := newTestConverter(t)
		interp := newInterpreter(
			c,
			domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
			true,
			false,
			c.opt.Log,
			nil,
		)
		require.NoError(t, interp.Run(t.Context(), ef))

		ops := marshalStateOps(t, c.mts.Final.MainState)
		require.Len(t, ops.execs, 1)

		execArgs := ops.execs[0].GetMeta().GetArgs()
		require.Len(t, execArgs, 3)
		assert.Equal(t, []string{shellPath, "-c"}, execArgs[:2])
		assert.Contains(t, execArgs[2], "cat <<\"a\\`b\"\nhello\na`b\n")
	})
}

func TestValidateRunHeredocs_AlignmentErrors(t *testing.T) {
	t.Parallel()

	t.Run("rawArgOffset", func(t *testing.T) {
		t.Parallel()

		off, ok := rawArgOffset(
			[]string{"--mount", "type=cache,target=/cache", "<<EOF"},
			[]string{"--mount", "type=cache,target=/cache"},
		)
		assert.True(t, ok)
		assert.Equal(t, 2, off)

		off, ok = rawArgOffset([]string{"--mount", "a", "b", "<<EOF"}, []string{"--mount", "a b"})
		assert.True(t, ok)
		assert.Equal(t, 3, off)

		_, ok = rawArgOffset([]string{"--no-cache"}, []string{"--other"})
		assert.False(t, ok)

		_, ok = rawArgOffset([]string{"--no-cache"}, []string{"--no-cache", "extra"})
		assert.False(t, ok)

		_, ok = rawArgOffset([]string{"ab"}, []string{"abc"})
		assert.False(t, ok)
	})

	t.Run("validateRunHeredocs returns alignment error on mismatched processed args", func(t *testing.T) {
		t.Parallel()

		c := newTestConverter(t)
		i := &Interpreter{converter: c, log: c.opt.Log}
		cmd := earthfile.Command{
			Name: earthfile.CmdRun,
			Args: []string{"--no-cache", "<<EOF"},
			Heredocs: []earthfile.Heredoc{
				{Name: "EOF", Content: "hi\n", Expand: true},
			},
		}

		err := i.validateRunHeredocs(cmd, []string{"<<EOF"}, []string{"--no-cache", "<<EOF"})
		require.ErrorContains(t, err, "failed to align RUN arguments with parsed heredocs")

		err = i.validateRunHeredocs(cmd, []string{"--other", "<<EOF"}, []string{"<<EOF"})
		require.ErrorContains(t, err, "failed to align RUN arguments with parsed heredocs")
	})

	t.Run("validateRunHeredocs rejects mismatched chomp and expand", func(t *testing.T) {
		t.Parallel()

		c := newTestConverter(t)
		i := &Interpreter{converter: c, log: c.opt.Log}

		err := i.validateRunHeredocs(
			earthfile.Command{
				Name:     earthfile.CmdRun,
				Args:     []string{"<<-EOF"},
				Heredocs: []earthfile.Heredoc{{Name: "EOF", Content: "hi\n", Expand: true}},
			},
			[]string{"<<-EOF"},
			[]string{"<<-EOF"},
		)
		require.ErrorContains(t, err, `RUN heredoc declaration "<<-EOF" does not match parsed heredoc`)

		err = i.validateRunHeredocs(
			earthfile.Command{
				Name:     earthfile.CmdRun,
				Args:     []string{"<<'EOF'"},
				Heredocs: []earthfile.Heredoc{{Name: "EOF", Content: "hi\n", Expand: true}},
			},
			[]string{"<<'EOF'"},
			[]string{"<<'EOF'"},
		)
		require.ErrorContains(t, err, `RUN heredoc declaration "<<'EOF'" does not match parsed heredoc`)

		err = i.validateRunHeredocs(
			earthfile.Command{
				Name: earthfile.CmdRun,
				Args: []string{"--secret", "<<EOF", "cat", "<<'EOF'"},
				Heredocs: []earthfile.Heredoc{
					{Name: "EOF", Content: "a\n", Expand: true},
					{Name: "EOF", Content: "b\n", Expand: false},
				},
			},
			[]string{"--secret", "<<EOF", "cat", "<<'EOF'"},
			[]string{"cat", "<<'EOF'"},
		)
		require.ErrorContains(t, err, `RUN heredoc declaration "<<'EOF'" does not match parsed heredoc`)
	})
}

func TestBuildCopyHeredocFile_ExpansionErrors(t *testing.T) {
	t.Parallel()

	t.Run("unquoted COPY heredoc returns expansion error", func(t *testing.T) {
		t.Parallel()

		const efSrc = `VERSION 0.8
FROM scratch
COPY <<EOF /out
${MISSING:?required}
EOF
`

		ef, err := earthfile.Parse("Earthfile", efSrc)
		require.NoError(t, err)

		c := newTestConverter(t)
		interp := newInterpreter(
			c,
			domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
			true,
			false,
			c.opt.Log,
			nil,
		)
		err = interp.Run(t.Context(), ef)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to expand heredoc")
		assert.Contains(t, err.Error(), "required")
	})

	t.Run("quoted COPY heredoc skips expansion and preserves verbatim data", func(t *testing.T) {
		t.Parallel()

		const efSrc = `VERSION 0.8
FROM scratch
COPY <<'EOF' /out
${MISSING:?required}
EOF
`

		ef, err := earthfile.Parse("Earthfile", efSrc)
		require.NoError(t, err)

		c := newTestConverter(t)
		interp := newInterpreter(
			c,
			domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
			true,
			false,
			c.opt.Log,
			nil,
		)
		require.NoError(t, interp.Run(t.Context(), ef))

		ops := marshalStateOps(t, c.mts.Final.MainState)
		require.Len(t, ops.mkfiles, 1)
		assert.Equal(t, []byte("${MISSING:?required}\n"), ops.mkfiles[0].GetData())
	})
}

func TestTryFinally_RunHeredoc(t *testing.T) {
	t.Parallel()

	const efSrc = `VERSION --try 0.8
FROM scratch
TRY
    RUN <<EOF
echo pocus > data
EOF
FINALLY
    SAVE ARTIFACT data AS LOCAL out/data
END
`

	ef, err := earthfile.Parse("Earthfile", efSrc)
	require.NoError(t, err)

	ftrs, _, err := features.Get(ef.Version)
	require.NoError(t, err)
	_, err = ftrs.ProcessFlags()
	require.NoError(t, err)

	c := newTestConverter(t)
	c.ftrs = ftrs
	c.opt.Features = ftrs
	c.opt.SaveReferenced = true
	c.waitBlockStack = []*waitBlock{newWaitBlock()}

	interp := newInterpreter(
		c,
		domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
		true,
		false,
		c.opt.Log,
		nil,
	)
	require.NoError(t, interp.Run(t.Context(), ef))

	ops := marshalStateOps(t, c.mts.Final.MainState)
	require.Len(t, ops.execs, 1)

	execArgs := ops.execs[0].GetMeta().GetArgs()
	require.Len(t, execArgs, 3)
	assert.Equal(t, []string{shellPath, "-c"}, execArgs[:2])
	assert.Contains(t, execArgs[2], debuggerPath)
	assert.Contains(t, execArgs[2], "echo pocus > data\n")
	assert.True(t, c.opt.LocalArtifactWhiteList.Exists("out/data"))
	require.Len(t, c.mts.Final.SeparateArtifactsState, 1)
	require.Len(t, c.mts.Final.WaitItems, 1)
}

func TestCopyHeredoc_EnvLetSetExpansion(t *testing.T) {
	t.Parallel()

	const efSrc = `VERSION 0.8
FROM scratch
ENV GREETING=hello
ARG KIND=build
LET target = initial
SET target = updated
COPY <<EOF /expanded.txt
env=$GREETING arg=$KIND let="$target" raw=$(echo hi)
EOF
COPY <<'EOF' /literal.txt
env=$GREETING arg=$KIND let="$target"
EOF
`

	ef, err := earthfile.Parse("Earthfile", efSrc)
	require.NoError(t, err)

	ftrs, _, err := features.Get(ef.Version)
	require.NoError(t, err)

	_, err = ftrs.ProcessFlags()
	require.NoError(t, err)

	c := newTestConverter(t)
	c.ftrs = ftrs
	c.opt.Features = ftrs
	c.varCollection = variables.NewCollection(variables.NewCollectionOpt{
		PlatformResolver: c.platr,
		OverridingVars:   variables.NewScope(),
		Features:         ftrs,
		Target:           c.target,
	})

	interp := newInterpreter(
		c,
		domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
		true,
		false,
		c.opt.Log,
		nil,
	)
	require.NoError(t, interp.Run(t.Context(), ef))

	ops := marshalStateOps(t, c.mts.Final.MainState)
	require.Len(t, ops.mkfiles, 2)
	assert.Equal(t, []byte("env=hello arg=build let=\"updated\" raw=$(echo hi)\n"), ops.mkfiles[0].GetData())
	assert.Equal(t, []byte("env=$GREETING arg=$KIND let=\"$target\"\n"), ops.mkfiles[1].GetData())
}

func TestCopyHeredoc_ChmodBounds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		chmod          string
		wantErrContain string
		wantMode       int32
	}{
		{
			name:     "valid 0644",
			chmod:    "0644",
			wantMode: 0o644,
		},
		{
			name:     "valid leading zeros 0000755",
			chmod:    "0000755",
			wantMode: 0o755,
		},
		{
			name:     "valid max mode 07777",
			chmod:    "07777",
			wantMode: 0o7777,
		},
		{
			name:     "valid zero mode",
			chmod:    "0",
			wantMode: 0,
		},
		{
			name:           "invalid mode 10000",
			chmod:          "10000",
			wantErrContain: "must be between 0 and 07777",
		},
		{
			name:           "invalid file type bits 0100000",
			chmod:          "0100000",
			wantErrContain: "must be between 0 and 07777",
		},
		{
			name:           "invalid large octal 20000000000",
			chmod:          "20000000000",
			wantErrContain: "must be between 0 and 07777",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			efSrc := fmt.Sprintf("VERSION 0.8\nFROM scratch\nCOPY --chmod=%s <<EOF /out.txt\nhello\nEOF\n", tt.chmod)

			ef, err := earthfile.Parse("Earthfile", efSrc)
			require.NoError(t, err)

			ftrs, _, err := features.Get(ef.Version)
			require.NoError(t, err)

			_, err = ftrs.ProcessFlags()
			require.NoError(t, err)

			c := newTestConverter(t)
			c.ftrs = ftrs
			c.opt.Features = ftrs
			c.varCollection = variables.NewCollection(variables.NewCollectionOpt{
				PlatformResolver: c.platr,
				OverridingVars:   variables.NewScope(),
				Features:         ftrs,
				Target:           c.target,
			})

			interp := newInterpreter(
				c,
				domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
				true,
				false,
				c.opt.Log,
				nil,
			)

			err = interp.Run(t.Context(), ef)
			if tt.wantErrContain != "" {
				require.ErrorContains(t, err, tt.wantErrContain)
				return
			}

			require.NoError(t, err)

			ops := marshalStateOps(t, c.mts.Final.MainState)
			require.Len(t, ops.copies, 1)
			assert.Equal(t, tt.wantMode, ops.copies[0].GetMode())
		})
	}
}
