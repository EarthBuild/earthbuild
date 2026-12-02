package earthfile2llb

import (
	"slices"
	"strings"
	"testing"

	"github.com/EarthBuild/earthbuild/earthfile2llb/cmdopts"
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
		i := &Interpreter{converter: c}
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
		assert.Contains(t, execArgs[2], "cat <<EOF1 ; cat <<EOF2\none\nEOF1\ntwo\nEOF2")
	})

	t.Run("RUN heredoc does not expand variables in Go and exports active ARG via shell", func(t *testing.T) {
		t.Parallel()

		c := newTestConverter(t)
		_, _, err := c.varCollection.DeclareVar("MSG", variables.AsArg(), variables.WithValue("hi"))
		require.NoError(t, err)

		i := &Interpreter{converter: c}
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
}

func TestHandleCopy_HeredocValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		wantErr        string
		wantCustomName string
		args           []string
		heredocs       []earthfile.Heredoc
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
				{Name: "unused", Content: "x\n"},
				{Name: "EOF", Content: "hello\n"},
			},
			wantErr: "heredoc declaration",
		},
		{
			name:    "dir flag rejected when no local sources",
			args:    []string{"--dir", "<<EOF", "/dest/"},
			wantErr: "COPY --dir is not supported with heredoc",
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
			wantErr: "COPY --keep-own is not supported with heredoc",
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
					{Name: "EOF", Content: "hello\n"},
				}
			}

			c := newTestConverter(t)
			c.buildContextFactory = llbfactory.Local("context")
			c.opt.LocalStateCache = NewSharedLocalStateCache()

			i := &Interpreter{converter: c, local: tt.local}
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
		wantContent string
		heredoc     earthfile.Heredoc
	}{
		{
			name: "quoted raw CRLF preserved",
			heredoc: earthfile.Heredoc{
				Name:    "EOF",
				Content: "a=1\r\nb=2\r\n",
			},
			wantContent: "a=1\r\nb=2\r\n",
		},
		{
			name: "unquoted expanded CRLF preserved",
			heredoc: earthfile.Heredoc{
				Name:    "EOF",
				Content: "k=$FOO\r\n",
				Expand:  true,
			},
			wantContent: "k=bar\r\n",
		},
		{
			name: "tab-chomped CRLF preserved",
			heredoc: earthfile.Heredoc{
				Name:    "EOF",
				Content: "\ta=1\r\n\tb=2\r\n",
				Chomp:   true,
			},
			wantContent: "a=1\r\nb=2\r\n",
		},
		{
			name: "unquoted dockerfile escapes and shell-outs preserved",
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

			i := &Interpreter{converter: c}
			cmd := earthfile.Command{
				Name:     earthfile.CmdCopy,
				Args:     []string{"<<EOF", "/etc/app.conf"},
				Heredocs: []earthfile.Heredoc{tt.heredoc},
			}

			err = i.processCopyHeredoc(t.Context(), cmd, cmdopts.Copy{}, []string{"<<EOF"}, "/etc/app.conf")
			require.NoError(t, err)

			ops := marshalStateOps(t, c.mts.Final.MainState)
			require.Len(t, ops.mkfiles, 1)
			assert.Equal(t, []byte(tt.wantContent), ops.mkfiles[0].GetData())
		})
	}
}
