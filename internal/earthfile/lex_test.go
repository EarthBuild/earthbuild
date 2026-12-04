package earthfile

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLex(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  []item
	}{
		// Key-Value Command Args
		{
			name:  "env key-value",
			input: "ENV KEY=VALUE\n",
			want: []item{
				makeItemEnv(),
				makeItemSpace(),
				makeItemAtom("KEY"),
				makeItemAtom("="),
				makeItemAtom("VALUE"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "env key-value with leading whitespace",
			input: "  ENV KEY=VALUE\n",
			want: []item{
				makeItemSpace(2),
				makeItemEnv(),
				makeItemSpace(),
				makeItemAtom("KEY"),
				makeItemAtom("="),
				makeItemAtom("VALUE"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "env with space separator",
			input: "ENV KEY VALUE\n",
			want: []item{
				makeItemEnv(),
				makeItemSpace(),
				makeItemAtom("KEY"),
				makeItemSpace(),
				makeItemAtom("VALUE"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "env with flags",
			input: "ENV --local KEY=VALUE\n",
			want: []item{
				makeItemEnv(),
				makeItemSpace(),
				makeItemAtom("--local"),
				makeItemSpace(),
				makeItemAtom("KEY"),
				makeItemAtom("="),
				makeItemAtom("VALUE"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "arg with flag containing embedded hash",
			input: "ARG --description=issue#765 KEY=VALUE\n",
			want: []item{
				makeItemArg(),
				makeItemSpace(),
				makeItemAtom("--description=issue#765"),
				makeItemSpace(),
				makeItemAtom("KEY"),
				makeItemAtom("="),
				makeItemAtom("VALUE"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "arg with invalid first char",
			input: "ARG 123KEY=VALUE\n",
			want: []item{
				makeItemArg(),
				makeItemSpace(),
				makeItemError("invalid ARG key definition 123KEY"),
			},
		},
		{
			name:  "set with invalid char in key",
			input: "SET KEY-NAME=VALUE\n",
			want: []item{
				makeItemSet(),
				makeItemSpace(),
				makeItemError("invalid SET key definition KEY-NAME"),
			},
		},
		{
			name:  "let with invalid char in key",
			input: "LET KEY-NAME=VALUE\n",
			want: []item{
				makeItemLet(),
				makeItemSpace(),
				makeItemError("invalid LET key definition KEY-NAME"),
			},
		},

		// Line Continuations
		{
			name:  "basic line continuation",
			input: "RUN echo hello \\\nworld\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("echo"),
				makeItemSpace(),
				makeItemAtom("hello"),
				makeItemSpace(),
				makeItemAtom("world"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "line continuation with spaces and comments",
			input: "RUN echo hello \\  # comment\n   world\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("echo"),
				makeItemSpace(),
				makeItemAtom("hello"),
				makeItemSpace(),
				makeItemAtom("world"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "line continuation inside double quotes",
			input: "RUN echo \"hello \\\nworld\"\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("echo"),
				makeItemSpace(),
				makeItemAtom("\"hello \\\nworld\""),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		// Heredocs
		{
			name:  "run with basic heredoc",
			input: "RUN <<EOF\nset -e\napk update\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemHeredoc("set -e\napk update\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run with tab chomping heredoc preserves raw tabs in lexer",
			input: "RUN <<-EOF\n\tset -e\n\techo test\n\tEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<-EOF"),
				makeItemNL(),
				makeItemHeredoc("\tset -e\n\techo test\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run with custom interpreter and heredoc",
			input: "RUN python3 <<EOF\nimport json\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("python3"),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemHeredoc("import json\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "copy with heredoc",
			input: "COPY <<EOF /dest/config.json\n{\"ok\": true}\nEOF\n",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemSpace(),
				makeItemAtom("/dest/config.json"),
				makeItemNL(),
				makeItemHeredoc("{\"ok\": true}\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "copy with multiple heredocs",
			input: "COPY <<EOF1 <<EOF2 /dest\nfile 1\nEOF1\nfile 2\nEOF2\n",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemAtom("<<EOF1"),
				makeItemSpace(),
				makeItemAtom("<<EOF2"),
				makeItemSpace(),
				makeItemAtom("/dest"),
				makeItemNL(),
				makeItemHeredoc("file 1\n"),
				makeItemHeredoc("file 2\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "unterminated heredoc error",
			input: "RUN <<EOF\nhello\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemError("unterminated heredoc \"EOF\" (opened at line 1)"),
			},
		},
		{
			name:  "unterminated heredoc at EOF without newline",
			input: "RUN <<EOF",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemError("unterminated heredoc \"EOF\" (opened at line 1)"),
			},
		},
		{
			name:  "whitespace-padded quoted delimiter terminated cleanly",
			input: "RUN <<' EOF '\nbody line\n EOF \n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<' EOF '"),
				makeItemNL(),
				makeItemHeredoc("body line\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "tab-indented <<- terminator at EOF without trailing newline",
			input: "COPY <<-app.conf /etc/\n\tk=v\n\tapp.conf",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemAtom("<<-app.conf"),
				makeItemSpace(),
				makeItemAtom("/etc/"),
				makeItemNL(),
				makeItemHeredoc("\tk=v\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "heredoc header with trailing comment and line continuation",
			input: "RUN python3 \\\n  <<EOF # header comment\nprint(1)\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("python3"),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemSpace(),
				makeItemEOLComment("# header comment"),
				makeItemNL(),
				makeItemHeredoc("print(1)\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc with spaces between << and delimiter and redirect",
			input: "RUN <<  EOF  > foo\nhello\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<  EOF"),
				makeItemSpace(2),
				makeItemAtom(">"),
				makeItemSpace(),
				makeItemAtom("foo"),
				makeItemNL(),
				makeItemHeredoc("hello\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "copy heredoc with space after <<-",
			input: "COPY <<- EOF /dest\n\thello\nEOF\n",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemAtom("<<- EOF"),
				makeItemSpace(),
				makeItemAtom("/dest"),
				makeItemNL(),
				makeItemHeredoc("\thello\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc with space before negative delimiter",
			input: "RUN << -EOF\nhello\n-EOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<< -EOF"),
				makeItemNL(),
				makeItemHeredoc("hello\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc with fd prefix and quoted space delimiter",
			input: "RUN 3<<- 'one two'\n\tbody\none two\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("3<<- 'one two'"),
				makeItemNL(),
				makeItemHeredoc("\tbody\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc with attached line continuation",
			input: "RUN <<EOF\\\n-ext\nbody\nEOF-ext\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF\\\n-ext"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "non-breaking space before delimiter does not terminate heredoc",
			input: "RUN <<EOF\n\u00a0EOF\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemHeredoc("\u00a0EOF\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "leading spaces do not terminate non-chomped heredoc",
			input: "RUN <<EOF\n  EOF\n    EOF\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemHeredoc("  EOF\n    EOF\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "leading spaces do not terminate tab-chomped heredoc",
			input: "RUN <<-EOF\n  EOF\n\t  EOF\n\tEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<-EOF"),
				makeItemNL(),
				makeItemHeredoc("  EOF\n\t  EOF\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "trailing spaces or tabs do not terminate non-chomped heredoc",
			input: "RUN <<EOF\nEOF \nEOF\t\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemHeredoc("EOF \nEOF\t\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "trailing spaces or tabs do not terminate tab-chomped heredoc",
			input: "RUN <<-EOF\n\tEOF \n\tEOF\t\n\tEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<-EOF"),
				makeItemNL(),
				makeItemHeredoc("\tEOF \n\tEOF\t\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "leading tabs do not terminate non-chomped heredoc",
			input: "RUN <<EOF\n\tEOF\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemHeredoc("\tEOF\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "leading spaces without column-0 terminator yield unterminated error",
			input: "RUN <<EOF\n  EOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemError("unterminated heredoc \"EOF\" (opened at line 1)"),
			},
		},
		{
			name:  "leading tabs on non-chomped heredoc without column-0 terminator yield unterminated error",
			input: "RUN <<EOF\n\tEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemError("unterminated heredoc \"EOF\" (opened at line 1)"),
			},
		},
		{
			name:  "tab-chomped space-padded delimiter terminated cleanly",
			input: "RUN <<-' EOF '\nbody\n\t EOF \n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<-' EOF '"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "non-RUN/COPY command does not trigger heredoc body",
			input: "WORKDIR <<EOF\n",
			want: []item{
				{Typ: itemWorkdir, Val: string(CmdWorkdir)},
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc with POSIX single-quoted delimiter ending in backslash",
			input: "RUN <<'EOF\\'\nbody\nEOF\\\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<'EOF\\'"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "copy heredoc with POSIX single-quoted delimiter ending in backslash",
			input: "COPY <<'a\\' /dest\nbody\na\\\n",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemAtom("<<'a\\'"),
				makeItemSpace(),
				makeItemAtom("/dest"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc with partially single-quoted delimiter ending in backslash",
			input: "RUN <<eo'f\\'\nbody\neof\\\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<eo'f\\'"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc with POSIX single quote followed by double quote",
			input: "RUN <<'a\\'\"b\"\nbody\na\\b\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<'a\\'\"b\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc rejects unclosed trailing single quote after backslash",
			input: "RUN <<'a\\'b'\nbody\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemError("unclosed single quote"),
			},
		},
		{
			name:  "non-heredoc single quote keeps legacy backslash escape",
			input: "RUN echo 'a\\'b'\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("echo"),
				makeItemSpace(),
				makeItemAtom("'a\\'b'"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "overflowing fd before heredoc operator is not treated as heredoc",
			input: "RUN 4294967296<< EOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("4294967296<<"),
				makeItemSpace(),
				makeItemAtom("EOF"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "overflowing fd before single-quoted delimiter keeps legacy single quote lexing",
			input: "RUN 4294967296<<'a\\'b'\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("4294967296<<'a\\'b'"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc with double-quoted $( delimiter treats $( literally",
			input: "RUN <<\"$(EOF\"\nbody\n$(EOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"$(EOF\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "copy heredoc with double-quoted $( delimiter treats $( literally",
			input: "COPY <<\"$(EOF\" /dest\nbody\n$(EOF\n",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemAtom("<<\"$(EOF\""),
				makeItemSpace(),
				makeItemAtom("/dest"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc with double-quoted $(') delimiter treats $( literally",
			input: "RUN <<\"$(')\"\nbody\n$(')\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"$(')\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc with unquoted $( delimiter treats $( literally",
			input: "RUN <<$(EOF\nbody\n$(EOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<$(EOF"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "normal double-quoted shell-out still lexes shell substitution",
			input: "RUN echo \"$(echo hi)\"\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("echo"),
				makeItemSpace(),
				makeItemAtom("\"$(echo hi)\""),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "normal double-quoted shell-out with nested double quotes",
			input: "RUN echo \"$(echo \"hi\")\"\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("echo"),
				makeItemSpace(),
				makeItemAtom("\"$(echo \"hi\")\""),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "long digit-prefixed non-heredoc atom with many quotes",
			input: "RUN 0" + strings.Repeat("\"\"", 5000) + "\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("0" + strings.Repeat("\"\"", 5000)),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "long digit-prefixed non-heredoc atom with many dollar vars",
			input: "RUN 1" + strings.Repeat("$a", 5000) + "\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("1" + strings.Repeat("$a", 5000)),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "long heredoc-prefixed atom with many empty quotes",
			input: "RUN <<" + strings.Repeat("\"\"", 5000) + "EOF\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<" + strings.Repeat("\"\"", 5000) + "EOF"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "long heredoc-prefixed atom with many dollar-parens",
			input: "RUN <<" + strings.Repeat("$(", 2000) + "EOF\nbody\n" + strings.Repeat("$(", 2000) + "EOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<" + strings.Repeat("$(", 2000) + "EOF"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "heredoc prefix transitions to non-heredoc when third < appears between quotes",
			input: "RUN <<'a'<'b\\'c'\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<'a'<'b\\'c'"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "< inside line-continuation comment does not invalidate heredoc prefix",
			input: "RUN <<'a'\\ # <comment\n'b\\'\nbody\nab\\\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<'a'\\ # <comment\n'b\\'"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "EOF with extra trailing CR inside CRLF heredoc body does not terminate prematurely",
			input: "RUN <<EOF\r\nbody\r\nEOF\r\r\nEOF\r\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				{Typ: itemNL, Val: "\r\n"},
				makeItemHeredoc("body\r\nEOF\r\r\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "EOF with trailing CR at EOF without LF yields unterminated error",
			input: "RUN <<EOF\nbody\nEOF\r",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemError("unterminated heredoc \"EOF\" (opened at line 1)"),
			},
		},
		{
			name:  "CRLF heredoc terminator terminates cleanly",
			input: "RUN <<EOF\r\nbody\r\nEOF\r\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				{Typ: itemNL, Val: "\r\n"},
				makeItemHeredoc("body\r\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "LF heredoc terminator terminates cleanly",
			input: "RUN <<EOF\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "bare heredoc terminator at EOF without newline terminates cleanly",
			input: "RUN <<EOF\nbody\nEOF",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc rejects unclosed single quote at LF before matching quote on later line",
			input: "RUN <<'EOF\n    # don't do this\n    RUN echo ok\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemError("unclosed single quote"),
			},
		},
		{
			name:  "run heredoc rejects unclosed double quote at LF before matching quote on later line",
			input: "RUN <<\"EOF\n    # say \"hi\n    RUN echo ok\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemError("unclosed double quote"),
			},
		},
		{
			name:  "copy heredoc rejects unclosed single quote at LF",
			input: "COPY <<'EOF\n' /dest\n",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemError("unclosed single quote"),
			},
		},
		{
			name:  "run heredoc rejects unclosed single quote at CR in CRLF",
			input: "RUN <<'EOF\r\n# don't\r\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemError("unclosed single quote"),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter allows explicit backslash line continuation",
			input: "RUN <<\"EO\\\nF\"\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"EO\\\nF\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter allows continuation with trailing space",
			input: "RUN <<\"EO\\ \nF\"\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"EO\\ \nF\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter allows continuation with comment",
			input: "RUN <<\"EO\\ # comment\nF\"\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"EO\\ # comment\nF\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter allows CRLF continuation",
			input: "RUN <<\"EO\\\r\nF\"\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"EO\\\r\nF\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter rejects backslash followed by bare CR",
			input: "RUN <<\"a\\\rb\"\nbody\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemError("unclosed double quote"),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter rejects dangling backslash at EOF",
			input: "RUN <<\"a\\",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemError("unclosed double quote"),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			lexer := lex("test", tt.input)

			var got []item

			for {
				itm := lexer.nextItem()

				got = append(got, itm)

				if itm.Typ == itemEOF || itm.Typ == itemError {
					break
				}
			}

			require.Len(t, got, len(tt.want), "got %v", got)

			for i, wantItem := range tt.want {
				gotItem := got[i]
				assert.Equal(t, wantItem.Typ, gotItem.Typ, "item type mismatch at index %d", i)
				assert.Equal(t, wantItem.Val, gotItem.Val, "item value mismatch at index %d", i)
			}
		})
	}
}

func makeItemEnv() item {
	return item{Typ: itemEnv, Val: string(CmdEnv)}
}

func makeItemArg() item {
	return item{Typ: itemArg, Val: string(CmdArg)}
}

func makeItemSet() item {
	return item{Typ: itemSet, Val: string(CmdSet)}
}

func makeItemLet() item {
	return item{Typ: itemLet, Val: string(CmdLet)}
}

func makeItemSpace(n ...int) item {
	count := 1
	if len(n) > 0 {
		count = n[0]
	}

	return item{Typ: itemWS, Val: strings.Repeat(" ", count)}
}

func makeItemAtom(val string) item {
	return item{Typ: itemAtom, Val: val}
}

func makeItemNL() item {
	return item{Typ: itemNL, Val: "\n"}
}

func makeItemError(val string) item {
	return item{Typ: itemError, Val: val}
}

func makeItemRun() item {
	return item{Typ: itemRun, Val: string(CmdRun)}
}

func makeItemCopy() item {
	return item{Typ: itemCopy, Val: string(CmdCopy)}
}

func makeItemHeredoc(val string) item {
	return item{Typ: itemHeredoc, Val: val}
}

func makeItemEOLComment(val string) item {
	return item{Typ: itemEOLComment, Val: val}
}

func makeItemEOF() item {
	return item{Typ: itemEOF, Val: ""}
}

func TestChompHeredocContent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "no tabs",
			input: "echo hello\necho world\n",
			want:  "echo hello\necho world\n",
		},
		{
			name:  "single leading tab",
			input: "\techo hello\n\techo world\n",
			want:  "echo hello\necho world\n",
		},
		{
			name:  "multiple leading tabs",
			input: "\t\tline 1\n\t\t\tline 2\n",
			want:  "line 1\nline 2\n",
		},
		{
			name:  "leading spaces not stripped",
			input: "  \tindented\n",
			want:  "  \tindented\n",
		},
		{
			name:  "empty lines and tabs only",
			input: "\t\t\n\t\ntext\n",
			want:  "\n\ntext\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := ChompHeredocContent(tt.input)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseHeredocDecl(t *testing.T) {
	t.Parallel()

	tests := []struct {
		src       string
		wantName  string
		wantFD    uint
		wantChomp bool
		wantExp   bool
		wantOk    bool
	}{
		{src: "<<EOF", wantName: "EOF", wantChomp: false, wantExp: true, wantOk: true},
		{src: "<<-EOF", wantName: "EOF", wantChomp: true, wantExp: true, wantOk: true},
		{src: "<<'EOF'", wantName: "EOF", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<\"EOF\"", wantName: "EOF", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<-'EOF'", wantName: "EOF", wantChomp: true, wantExp: false, wantOk: true},
		{src: "<<-\"EOF\"", wantName: "EOF", wantChomp: true, wantExp: false, wantOk: true},
		{src: "<< EOF", wantName: "EOF", wantChomp: false, wantExp: true, wantOk: true},
		{src: "<<- EOF", wantName: "EOF", wantChomp: true, wantExp: true, wantOk: true},
		{src: "<< -EOF", wantName: "-EOF", wantChomp: false, wantExp: true, wantOk: true},
		{src: "<<- -EOF", wantName: "-EOF", wantChomp: true, wantExp: true, wantOk: true},
		{src: "<<eo'f'", wantName: "eof", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<EO\"F\"", wantName: "EOF", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<eo\\'f", wantName: "eo'f", wantChomp: false, wantExp: true, wantOk: true},
		{src: "<<'e'o\\'f", wantName: "eo'f", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<'one two'", wantName: "one two", wantChomp: false, wantExp: false, wantOk: true},
		{src: "0<<EOF", wantName: "EOF", wantFD: 0, wantChomp: false, wantExp: true, wantOk: true},
		{src: "3<<IN1", wantName: "IN1", wantFD: 3, wantChomp: false, wantExp: true, wantOk: true},
		{src: "3<<-'IN1'", wantName: "IN1", wantFD: 3, wantChomp: true, wantExp: false, wantOk: true},
		{src: "<<$EOF", wantName: "$EOF", wantChomp: false, wantExp: true, wantOk: true},
		{src: "<<\"a\\$b\"", wantName: "a$b", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<\"a\\\"b\"", wantName: "a\"b", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<\"a\\\\b\"", wantName: "a\\b", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<\"a\\xb\"", wantName: "a\\xb", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<app.conf", wantName: "app.conf", wantChomp: false, wantExp: true, wantOk: true},
		{src: "<<'sub/app.conf'", wantName: "sub/app.conf", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<'[init]'", wantName: "[init]", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<foo#bar", wantName: "foo#bar", wantChomp: false, wantExp: true, wantOk: true},
		{src: "<<' EOF '", wantName: " EOF ", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<'a\tb'", wantName: "a\tb", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<\"a\tb\"", wantName: "a\tb", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<a\\\tb", wantName: "a\tb", wantChomp: false, wantExp: true, wantOk: true},
		{src: "1<<2", wantName: "2", wantFD: 1, wantChomp: false, wantExp: true, wantOk: true},
		{src: "<<a\tb", wantOk: false},
		{src: "<<", wantOk: false},
		{src: "<<-", wantOk: false},
		{src: "<<   ", wantOk: false},
		{src: "<<-   ", wantOk: false},
		{src: "<<''", wantOk: false},
		{src: "<<'EOF", wantOk: false},
		{src: "<<\"EOF", wantOk: false},
		{src: "<<EOF'", wantOk: false},
		{src: "<<EOF\"", wantOk: false},
		{src: "<<'EOF\"", wantOk: false},
		{src: "<<EOF sh", wantOk: false},
		{src: "<<a\\", wantOk: false},
		{src: "<<\"a\\", wantOk: false},
		{src: "4294967295<<EOF", wantName: "EOF", wantFD: uint(4294967295), wantChomp: false, wantExp: true, wantOk: true},
		{src: "4294967296<<EOF", wantOk: false},
		{src: "999999999999999999999999999<<EOF", wantOk: false},
		{src: "a<<EOF", wantOk: false},
		{src: "regular_word", wantOk: false},
		{src: "<<<EOF", wantOk: false},
		{src: "<<a<b", wantOk: false},
		{src: "<<<file", wantOk: false},
		{src: "<<<\"x\"", wantOk: false},
		{src: "'<<foo'", wantOk: false},
		{src: "<<\"a\nb\"", wantOk: false},
		{src: "<<\"a\rb\"", wantOk: false},
		{src: "<<\"a\x00b\"", wantOk: false},
		{src: "<<\"a\x7fb\"", wantOk: false},
	}

	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			t.Parallel()

			decl, ok := ParseHeredocDecl(tt.src)
			require.Equal(t, tt.wantOk, ok)

			if !ok {
				assert.Zero(t, decl)
				return
			}

			assert.Equal(t, HeredocDecl{
				Name:           tt.wantName,
				FileDescriptor: tt.wantFD,
				Chomp:          tt.wantChomp,
				Expand:         tt.wantExp,
			}, decl)
		})
	}
}
