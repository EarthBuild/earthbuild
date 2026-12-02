package earthfile2llb

import (
	"testing"

	"github.com/EarthBuild/earthbuild/earthfile2llb/cmdopts"
	"github.com/EarthBuild/earthbuild/internal/earthfile"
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
		name     string
		wantErr  string
		args     []string
		heredocs []earthfile.Heredoc
		local    bool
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
			name:    "mixed regular file then heredoc rejected",
			args:    []string{"regular-file.txt", "<<EOF", "/dest/"},
			wantErr: "mixing heredocs with regular files or artifacts in COPY is not supported",
		},
		{
			name: "mixed source rejected even when heredoc slice count matches srcs",
			args: []string{"regular-file.txt", "<<EOF", "/dest/"},
			heredocs: []earthfile.Heredoc{
				{Name: "unused", Content: "x\n"},
				{Name: "EOF", Content: "hello\n"},
			},
			wantErr: "mixing heredocs with regular files or artifacts in COPY is not supported",
		},
		{
			name:    "mixed sources rejected",
			args:    []string{"<<EOF", "regular-file.txt", "/dest/"},
			wantErr: "mixing heredocs with regular files or artifacts in COPY is not supported",
		},
		{
			name:    "dir flag rejected",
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
			name:    "keep-own rejected",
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

			i := &Interpreter{local: tt.local}
			cmd := earthfile.Command{
				Name:     earthfile.CmdCopy,
				Args:     tt.args,
				Heredocs: heredocs,
			}
			err := i.handleCopy(t.Context(), cmd)

			require.Error(t, err)
			require.Contains(t, err.Error(), tt.wantErr)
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
			require.Equal(t, []byte(tt.wantContent), ops.mkfiles[0].GetData())
		})
	}
}
