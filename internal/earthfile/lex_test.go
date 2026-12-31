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
			name:  "heredoc prefix rejected when control byte appears before quote",
			input: "RUN <<a\x01'b\\'c'\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<a\x01'b\\'c'"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "heredoc prefix transitions to non-heredoc when control byte appears between quotes",
			input: "RUN <<'a'\x01'b\\'c'\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<'a'\x01'b\\'c'"),
				makeItemNL(),
				makeItemEOF(),
			},
		},
		{
			name:  "control byte inside line-continuation comment does not invalidate heredoc prefix",
			input: "RUN <<'a'\\ # \x01comment\n'b\\'\nbody\nab\\\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<'a'\\ # \x01comment\n'b\\'"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "heredoc prefix rejected when DEL byte appears before quote",
			input: "RUN <<a\x7f'b\\'c'\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<a\x7f'b\\'c'"),
				makeItemNL(),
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
			name:  "run heredoc double-quoted delimiter rejects continuation with comment",
			input: "RUN <<\"EO\\ # comment\nF\"\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemError("unclosed double quote"),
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
		{
			name:  "run heredoc double-quoted delimiter keeps backslash-hash before closing quote",
			input: "RUN <<\"a\\#b\"\nbody\na\\#b\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"a\\#b\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter keeps backslash-space-hash before closing quote",
			input: "RUN <<\"a\\ #b\"\nbody\na\\ #b\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"a\\ #b\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "copy heredoc double-quoted delimiter keeps backslash-hash before closing quote and dest",
			input: "COPY <<\"a\\#b\" /dest\nbody\na\\#b\n",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemAtom("<<\"a\\#b\""),
				makeItemSpace(),
				makeItemAtom("/dest"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter with backslash-hash preserves quoted body",
			input: "RUN <<\"a\\#b\"\necho \"hi\"\na\\#b\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"a\\#b\""),
				makeItemNL(),
				makeItemHeredoc("echo \"hi\"\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter with backslash-hash and continuation",
			input: "RUN <<\"a\\#b\\\nc\"\nbody\na\\#bc\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"a\\#b\\\nc\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter followed by unquoted continuation",
			input: "RUN <<\"a\\#b\"\\\nc\nbody\na\\#bc\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"a\\#b\"\\\nc"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "copy heredoc double-quoted delimiter followed by unquoted continuation and dest",
			input: "COPY <<\"a\\#b\"\\\n.conf /dest\nbody\na\\#b.conf\n",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemAtom("<<\"a\\#b\"\\\n.conf"),
				makeItemSpace(),
				makeItemAtom("/dest"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter with backslash-space-hash followed by unquoted continuation",
			input: "RUN <<\"a\\ #b\"\\\nc\nbody\na\\ #bc\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"a\\ #b\"\\\nc"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter preserves hash on continued line",
			input: "RUN <<\"a\\\n#b\"\nbody\na#b\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"a\\\n#b\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter with backslash-hash rejects unclosed quote before quoted body",
			input: "RUN <<\"a\\#b\necho \"hi\"\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemError("unclosed double quote"),
			},
		},
		{
			name:  "run heredoc mixed posix single and double quotes with unquoted continuation",
			input: "RUN <<'a\\'\"b\\#c\"\\\nd\nbody\na\\b\\#cd\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<'a\\'\"b\\#c\"\\\nd"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter followed by unquoted continuation with comment containing <",
			input: "RUN <<\"a\\#b\"\\ # comment with <\n'c\\'\nbody\na\\#bc\\\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"a\\#b\"\\ # comment with <\n'c\\'"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc single-quoted delimiter allows backslash line continuation",
			input: "RUN <<'E\\\nOF'\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<'E\\\nOF'"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "copy heredoc single-quoted delimiter allows backslash line continuation",
			input: "COPY <<'E\\\nOF' /dest\nbody\nEOF\n",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemAtom("<<'E\\\nOF'"),
				makeItemSpace(),
				makeItemAtom("/dest"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc single-quoted delimiter allows continuation with trailing space",
			input: "RUN <<'E\\ \nOF'\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<'E\\ \nOF'"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc single-quoted delimiter allows CRLF continuation",
			input: "RUN <<'E\\\r\nOF'\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<'E\\\r\nOF'"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc single-quoted delimiter rejects backslash followed by bare CR",
			input: "RUN <<'E\\\rOF'\nbody\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemError("unclosed single quote"),
			},
		},
		{
			name:  "run heredoc single-quoted delimiter preserves literal backslash before continuation",
			input: "RUN <<'a\\\\\nb'\nbody\na\\b\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<'a\\\\\nb'"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter rejects escaped backslash before newline",
			input: "RUN <<\"a\\\\\nb\"\nbody\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemError("unclosed double quote"),
			},
		},
		{
			name:  "run heredoc double-quoted delimiter allows escaped backslash followed by continuation",
			input: "RUN <<\"a\\\\\\\nb\"\nbody\na\\b\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"a\\\\\\\nb\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc continuation before hyphen delimiter enables chomp",
			input: "RUN <<\\\n-EOF\n\tbody\n\tEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\\\n-EOF"),
				makeItemNL(),
				makeItemHeredoc("\tbody\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc continuation with indent before hyphen delimiter enables chomp",
			input: "RUN <<\\\n  -EOF\n\tbody\n\tEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\\\n  -EOF"),
				makeItemNL(),
				makeItemHeredoc("\tbody\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc continuation between hyphen and space-separated delimiter enables chomp",
			input: "RUN <<\\\n- EOF\n\tbody\n\tEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\\\n- EOF"),
				makeItemNL(),
				makeItemHeredoc("\tbody\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc chomp before continuation keeps chomp",
			input: "RUN <<-\\\nEOF\n\tbody\n\tEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<-\\\nEOF"),
				makeItemNL(),
				makeItemHeredoc("\tbody\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc escaped backslash before hyphen delimiter",
			input: "RUN <<\\\\-EOF\nbody\n\\-EOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\\\\-EOF"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc continuation between fd and lt-lt is a valid heredoc",
			input: "RUN 3\\\n<<EOF\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("3\\\n<<EOF"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc continuation between fd and space-separated delimiter is a valid heredoc",
			input: "RUN 3\\\n<< EOF\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("3\\\n<< EOF"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc continuation between lt bytes is a valid heredoc",
			input: "RUN <\\\n<EOF\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<\\\n<EOF"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc continuation between lt bytes with space before delimiter",
			input: "RUN <\\\n< EOF\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<\\\n< EOF"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc continuation between lt bytes with double-quoted delimiter",
			input: "RUN <\\\n<\"EOF\"\nbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<\\\n<\"EOF\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc continuation after fd with single-quoted trailing backslash delimiter",
			input: "RUN 3\\\n<<'a\\'\nbody\na\\\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("3\\\n<<'a\\'"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc continuation between lt bytes with dollar-paren delimiter",
			input: "RUN <\\\n<$(EOF\nbody\n$(EOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<\\\n<$(EOF"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc empty delimiter after continuation is not a heredoc",
			input: "RUN <<\\\n\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\\\n\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "copy heredoc trailing escaped space delimiter",
			input: "COPY <<a\\  /dest\nbody\na \n",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemAtom("<<a\\ "),
				makeItemSpace(),
				makeItemAtom("/dest"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc escaped backslash before literal hash delimiter",
			input: "RUN <<a\\\\#b\nbody\na\\#b\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<a\\\\#b"),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run bare CR after unquoted backslash does not swallow CR into continuation",
			input: "RUN <<a\\\rb\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<a\\"),
				{Typ: itemNL, Val: "\r"},
				makeItemError(`unknown command keyword: "b"`),
			},
		},
		{
			name:  "run bare CR after backslash-hash comment is not a heredoc",
			input: "RUN <<\\#comment\rbody\n#comment\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\\#comment"),
				{Typ: itemNL, Val: "\r"},
				makeItemError(`unknown command keyword: "body"`),
			},
		},
		{
			name:  "run bare CR after delimiter backslash-hash comment is not a heredoc",
			input: "RUN <<a\\#comment\rb\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<a\\#comment"),
				{Typ: itemNL, Val: "\r"},
				makeItemError(`unknown command keyword: "b"`),
			},
		},
		{
			name:  "run bare CR after continuation comment does not continue line",
			input: "RUN <<a\\ # comment\rb\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<a\\ # comment"),
				{Typ: itemNL, Val: "\r"},
				makeItemError(`unknown command keyword: "b"`),
			},
		},
		{
			name:  "run bare CR after multi-space continuation comment is not a heredoc",
			input: "RUN <<a\\   #comment\rb\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<a\\   #comment"),
				{Typ: itemNL, Val: "\r"},
				makeItemError(`unknown command keyword: "b"`),
			},
		},
		{
			name:  "run delimiter backslash-hash comment at EOF is not a heredoc",
			input: "RUN <<a\\#comment",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<a\\#comment"),
				makeItemEOF(),
			},
		},
		{
			name:  "run delimiter backslash-space-hash comment at EOF is not a heredoc",
			input: "RUN <<a\\ #comment",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<a\\ #comment"),
				makeItemEOF(),
			},
		},
		{
			name:  "run continued-line comment at EOF does not leak into heredoc operator",
			input: "RUN <<\\\n#comment",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\\\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run continued-line comment before bare CR does not leak into heredoc operator",
			input: "RUN <<\\\n  #comment\rb\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\\\n  "),
				{Typ: itemNL, Val: "\r"},
				makeItemError(`unknown command keyword: "b"`),
			},
		},
		{
			name:  "run heredoc continued-line comment at EOF preserves delimiter name",
			input: "RUN <<EOF\\\n#comment",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF\\\n"),
				makeItemError(`unterminated heredoc "EOF" (opened at line 1)`),
			},
		},
		{
			name:  "run continued-line comment at EOF does not leak into preceding arg",
			input: "RUN echo a\\\n#comment",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("echo"),
				makeItemSpace(),
				makeItemAtom("a\\\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc header bare CR rejected",
			input: "RUN <<EOF\rbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemError(`heredoc "EOF" header must end with LF or CRLF (opened at line 1)`),
			},
		},
		{
			name:  "run heredoc header with comment and bare CR rejected",
			input: "RUN <<EOF # comment\rbody\nEOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemSpace(),
				makeItemEOLComment("# comment"),
				makeItemError(`heredoc "EOF" header must end with LF or CRLF (opened at line 1)`),
			},
		},
		{
			name:  "run heredoc continued-line comment ending in bare CR rejected",
			input: "RUN <<EOF\\\n  #comment\rb\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<EOF\\\n  "),
				makeItemError(`heredoc "EOF" header must end with LF or CRLF (opened at line 1)`),
			},
		},
		{
			name:  "run heredoc escaped space delimiter followed by bare CR rejected",
			input: "RUN << \\ \rb\n \n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<< \\ "),
				makeItemError(`heredoc " " header must end with LF or CRLF (opened at line 1)`),
			},
		},
		{
			name:  "run heredoc escaped space delimiter and trailing space followed by bare CR rejected",
			input: "RUN << \\  \rb\n \n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<< \\ "),
				makeItemSpace(),
				makeItemError(`heredoc " " header must end with LF or CRLF (opened at line 1)`),
			},
		},
		{
			name:  "run heredoc header with CRLF succeeds",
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
			name:  "run heredoc double-quoted delimiter unescapes backtick",
			input: "RUN <<\"a\\`b\"\nbody\na`b\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<\"a\\`b\""),
				makeItemNL(),
				makeItemHeredoc("body\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc operator followed by space and blank continuation is not merged",
			input: "RUN << \\\n\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<"),
				makeItemSpace(),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc operator followed by space and continuation before real heredoc",
			input: "RUN << \\\n# comment\n<<REAL\nhi\nREAL\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<"),
				makeItemSpace(),
				makeItemAtom("<<REAL"),
				makeItemNL(),
				makeItemHeredoc("hi\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc operator followed by space backslash space comment at EOF",
			input: "RUN << \\ # comment",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<"),
				makeItemSpace(),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc operator followed by space backslash space comment before bare CR",
			input: "RUN << \\ # comment\rb\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<"),
				makeItemSpace(),
				{Typ: itemNL, Val: "\r"},
				makeItemError(`unknown command keyword: "b"`),
			},
		},
		{
			name:  "run heredoc operator followed by space and trailing spaces at EOF",
			input: "RUN << \\   ",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<"),
				makeItemSpace(),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc operator followed by space and escaped lt is not merged",
			input: "RUN << \\<EOF",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<"),
				makeItemSpace(),
				makeItemAtom("\\<EOF"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc operator followed by space and SOH control byte is not merged",
			input: "RUN echo << \x01foo",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("echo"),
				makeItemSpace(),
				makeItemAtom("<<"),
				makeItemSpace(),
				makeItemAtom("\x01foo"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc operator followed by space and DEL control byte is not merged",
			input: "RUN echo << \x7ffoo",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("echo"),
				makeItemSpace(),
				makeItemAtom("<<"),
				makeItemSpace(),
				makeItemAtom("\x7ffoo"),
				makeItemEOF(),
			},
		},
		{
			name:  "copy heredoc operator followed by space and escaped space delimiter",
			input: "COPY << \\  /dest\nhi\n \n",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemAtom("<< \\ "),
				makeItemSpace(),
				makeItemAtom("/dest"),
				makeItemNL(),
				makeItemHeredoc("hi\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "copy chained heredocs with space after op and escaped space delimiter",
			input: "COPY << \\  <<EOF /dest\nfirst\n \nsecond\nEOF\n",
			want: []item{
				makeItemCopy(),
				makeItemSpace(),
				makeItemAtom("<< \\ "),
				makeItemSpace(),
				makeItemAtom("<<EOF"),
				makeItemSpace(),
				makeItemAtom("/dest"),
				makeItemNL(),
				makeItemHeredoc("first\n"),
				makeItemHeredoc("second\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc with space after op and escaped space delimiter before lt redirection",
			input: "RUN cat << \\  <input.txt\nhi\n \n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("cat"),
				makeItemSpace(),
				makeItemAtom("<< \\ "),
				makeItemSpace(),
				makeItemAtom("<input.txt"),
				makeItemNL(),
				makeItemHeredoc("hi\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc space before continuation and hyphen delimiter keeps chomp false",
			input: "RUN << \\\n-EOF\n\tbody\n-EOF\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<< \\\n-EOF"),
				makeItemNL(),
				makeItemHeredoc("\tbody\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run heredoc single-quoted trailing backslash followed by unquoted continuation",
			input: "RUN <<'a\\'\\\nb\nhi\na\\b\n",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<'a\\'\\\nb"),
				makeItemNL(),
				makeItemHeredoc("hi\n"),
				makeItemEOF(),
			},
		},
		{
			name:  "run delimiter escaped space followed by trailing space at EOF is unterminated heredoc",
			input: "RUN <<a\\  ",
			want: []item{
				makeItemRun(),
				makeItemSpace(),
				makeItemAtom("<<a\\ "),
				makeItemSpace(),
				makeItemError(`unterminated heredoc "a " (opened at line 1)`),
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
		wantFD    uint32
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
		{src: "<<\"a\\`b\"", wantName: "a`b", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<\"a\\xb\"", wantName: "a\\xb", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<app.conf", wantName: "app.conf", wantChomp: false, wantExp: true, wantOk: true},
		{src: "<<'sub/app.conf'", wantName: "sub/app.conf", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<'[init]'", wantName: "[init]", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<foo#bar", wantName: "foo#bar", wantChomp: false, wantExp: true, wantOk: true},
		{src: "<<' EOF '", wantName: " EOF ", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<'a\tb'", wantName: "a\tb", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<\"a\tb\"", wantName: "a\tb", wantChomp: false, wantExp: false, wantOk: true},
		{src: "<<a\\\tb", wantName: "a\tb", wantChomp: false, wantExp: true, wantOk: true},
		{src: "<<a\\ ", wantName: "a ", wantChomp: false, wantExp: true, wantOk: true},
		{src: "1<<2", wantName: "2", wantFD: 1, wantChomp: false, wantExp: true, wantOk: true},
		{src: "<<\\#foo", wantOk: false},
		{src: "<<a\\#b", wantOk: false},
		{src: "<<a\\ #foo", wantOk: false},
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
		{src: "4294967295<<EOF", wantName: "EOF", wantFD: uint32(4294967295), wantChomp: false, wantExp: true, wantOk: true},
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

func TestCleanHeredocAtom(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		raw              string
		wantCleaned      string
		wantParseCleaned string
		wantDecl         HeredocDecl
		wantOk           bool
	}{
		{
			name:             "space before hyphen delimiter",
			raw:              "<< -EOF",
			wantCleaned:      "<< -EOF",
			wantParseCleaned: "<< -EOF",
			wantDecl:         HeredocDecl{Name: "-EOF", Expand: true},
			wantOk:           true,
		},
		{
			name:             "continuation before hyphen delimiter enables chomp",
			raw:              "<<\\\n-EOF",
			wantCleaned:      "<<-EOF",
			wantParseCleaned: "<<-EOF",
			wantDecl:         HeredocDecl{Name: "EOF", Chomp: true, Expand: true},
			wantOk:           true,
		},
		{
			name:             "continuation with indent before hyphen delimiter enables chomp",
			raw:              "<<\\\n  -EOF",
			wantCleaned:      "<<-EOF",
			wantParseCleaned: "<<-EOF",
			wantDecl:         HeredocDecl{Name: "EOF", Chomp: true, Expand: true},
			wantOk:           true,
		},
		{
			name:             "chomp before continuation keeps chomp",
			raw:              "<<-\\\nEOF",
			wantCleaned:      "<<-EOF",
			wantParseCleaned: "<<-EOF",
			wantDecl:         HeredocDecl{Name: "EOF", Chomp: true, Expand: true},
			wantOk:           true,
		},
		{
			name:             "escaped backslash before hyphen delimiter",
			raw:              `<<\\-EOF`,
			wantCleaned:      `<<\\-EOF`,
			wantParseCleaned: `<<\\-EOF`,
			wantDecl:         HeredocDecl{Name: `\-EOF`, Expand: true},
			wantOk:           true,
		},
		{
			name:             "empty delimiter after continuation rejected",
			raw:              "<<\\\n",
			wantParseCleaned: "<<",
			wantOk:           false,
		},
		{
			name:             "continuation after fd accepted",
			raw:              "3\\\n<<EOF",
			wantCleaned:      "3<<EOF",
			wantParseCleaned: "3<<EOF",
			wantDecl:         HeredocDecl{Name: "EOF", FileDescriptor: 3, Expand: true},
			wantOk:           true,
		},
		{
			name:             "continuation inside fd accepted",
			raw:              "1\\\n2<<EOF",
			wantCleaned:      "12<<EOF",
			wantParseCleaned: "12<<EOF",
			wantDecl:         HeredocDecl{Name: "EOF", FileDescriptor: 12, Expand: true},
			wantOk:           true,
		},
		{
			name:             "continuation between lt bytes accepted",
			raw:              "<\\\n<EOF",
			wantCleaned:      "<<EOF",
			wantParseCleaned: "<<EOF",
			wantDecl:         HeredocDecl{Name: "EOF", Expand: true},
			wantOk:           true,
		},
		{
			name:             "unquoted backslash-hash rejected",
			raw:              `<<a\#b`,
			wantParseCleaned: `<<a\#b`,
			wantOk:           false,
		},
		{
			name:             "unquoted backslash-space-hash rejected",
			raw:              `<<a\ #b`,
			wantParseCleaned: `<<a\ #b`,
			wantOk:           false,
		},
		{
			name:             "trailing escaped space accepted",
			raw:              `<<a\ `,
			wantCleaned:      `<<a\ `,
			wantParseCleaned: `<<a\ `,
			wantDecl:         HeredocDecl{Name: "a ", Expand: true},
			wantOk:           true,
		},
		{
			name:             "single-quoted lt inside continuation is preserved without resurrection",
			raw:              "<<'a\\\n#<bad\\\nb'",
			wantParseCleaned: "<<'a#<badb'",
			wantOk:           false,
		},
		{
			name:             "double-quoted lt inside continuation is preserved without resurrection",
			raw:              "<<\"a\\\n#<bad\\\nb\"",
			wantParseCleaned: "<<\"a#<badb\"",
			wantOk:           false,
		},
		{
			name:             "control byte inside quoted continuation is preserved without resurrection",
			raw:              "<<'a\\\n#\x01\\\nb'",
			wantParseCleaned: "<<'a#\x01b'",
			wantOk:           false,
		},
		{
			name:             "escaped quote before lt uses legacy replaceEscape without resurrection",
			raw:              "<<\\\"<a\"b\\\n#comment\nc\"",
			wantParseCleaned: "<<\\\"<a\"bc\"",
			wantOk:           false,
		},
		{
			name:             "here-string uses legacy replaceEscape without resurrection",
			raw:              "<<<'a\\\n#comment\nb'",
			wantParseCleaned: "<<<'ab'",
			wantOk:           false,
		},
		{
			name:             "quoted lt followed by double-quoted continuation strips comment",
			raw:              "<<'a<b'\"c\\\n#comment\nd\"",
			wantParseCleaned: "<<'a<b'\"cd\"",
			wantOk:           false,
		},
		{
			name:             "quoted lt followed by single-quoted backslash keeps quotes synchronized",
			raw:              "<<'a<b''c\\'d'",
			wantParseCleaned: "<<'a<b''c\\'d'",
			wantOk:           false,
		},
		{
			name:             "quoted lt followed by subshell continuation strips comment",
			raw:              "<<'a<b'$(echo \"x\\\n#comment\ny\")",
			wantParseCleaned: "<<'a<b'$(echo \"xy\")",
			wantOk:           false,
		},
		{
			name:             "unquoted control byte before double-quoted continuation strips comment",
			raw:              "<<\x01\"a\\\n#comment\nb\"",
			wantParseCleaned: "<<\x01\"ab\"",
			wantOk:           false,
		},
		{
			name:             "backslash-escaped control byte before double-quoted continuation strips comment",
			raw:              "<<\\\x01\"a\\\n#comment\nb\"",
			wantParseCleaned: "<<\\\x01\"ab\"",
			wantOk:           false,
		},
		{
			name:             "quoted control byte followed by double-quoted continuation strips comment",
			raw:              "<<'a\x01b'\"c\\\n#comment\nd\"",
			wantParseCleaned: "<<'a\x01b'\"cd\"",
			wantOk:           false,
		},
		{
			name:             "quoted control byte before single-quoted backslash and double-quoted continuation",
			raw:              "<<'a\x01b''c\\'d'\"e\\\n#comment\nf\"",
			wantParseCleaned: "<<'a\x01b''c\\'d'\"ef\"",
			wantOk:           false,
		},
		{
			name:             "quoted control byte followed by subshell continuation strips comment",
			raw:              "<<'a\x01b'$(echo \"x\\\n#comment\ny\")",
			wantParseCleaned: "<<'a\x01b'$(echo \"xy\")",
			wantOk:           false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cleaned, _, atomOk := cleanHeredocAtom(tt.raw)

			parseCmdCleaned := replaceEscape(tt.raw)
			if atomOk {
				parseCmdCleaned = cleaned
			}

			assert.Equal(t, tt.wantParseCleaned, parseCmdCleaned)

			var decl HeredocDecl

			var ok bool

			if atomOk {
				decl, ok = ParseHeredocDecl(cleaned)
			}

			require.Equal(t, tt.wantOk, ok)

			if !ok {
				assert.Zero(t, decl)

				_, resurrected := ParseHeredocDecl(parseCmdCleaned)
				assert.False(t, resurrected, "parseCommand cleaning %q must not resurrect heredoc", parseCmdCleaned)

				return
			}

			assert.Equal(t, tt.wantCleaned, cleaned)
			assert.Equal(t, tt.wantDecl, decl)

			reParsed, reOk := ParseHeredocDecl(parseCmdCleaned)
			require.True(t, reOk, "cleaned %q must re-parse cleanly", parseCmdCleaned)
			assert.Equal(t, decl, reParsed)
		})
	}
}

func TestMatchCopyHeredocs(t *testing.T) {
	t.Parallel()

	h1 := Heredoc{Name: "EOF1", Content: "one\n", Expand: true}
	h2 := Heredoc{Name: "IN", FileDescriptor: 3, Content: "two\n", Expand: true}

	tests := []struct {
		name      string
		dest      string
		wantErrIs string
		srcs      []string
		heredocs  []Heredoc
		want      []CopySource
	}{
		{
			name:     "mixed non-heredoc and FD heredocs preserve order",
			srcs:     []string{"local.txt", "<<EOF1", "3<<IN", "dir/"},
			dest:     "/dest/",
			heredocs: []Heredoc{h1, h2},
			want: []CopySource{
				{Arg: "local.txt"},
				{Arg: "<<EOF1", Heredoc: &h1},
				{Arg: "3<<IN", Heredoc: &h2},
				{Arg: "dir/"},
			},
		},
		{
			name:      "heredoc destination rejected",
			srcs:      []string{"local.txt"},
			dest:      "<<EOF1",
			heredocs:  []Heredoc{h1},
			wantErrIs: `COPY destination "<<EOF1" cannot be a heredoc; missing destination path`,
		},
		{
			name:      "mismatched heredoc name rejected",
			srcs:      []string{"<<EOF1"},
			dest:      "/dest/",
			heredocs:  []Heredoc{{Name: "OTHER", Content: "one\n", Expand: true}},
			wantErrIs: `heredoc declaration "<<EOF1" does not match parsed heredoc`,
		},
		{
			name:      "mismatched heredoc file descriptor rejected",
			srcs:      []string{"3<<IN"},
			dest:      "/dest/",
			heredocs:  []Heredoc{{Name: "IN", FileDescriptor: 4, Content: "two\n", Expand: true}},
			wantErrIs: `heredoc declaration "3<<IN" does not match parsed heredoc`,
		},
		{
			name:      "mismatched heredoc chomp rejected",
			srcs:      []string{"<<-EOF1"},
			dest:      "/dest/",
			heredocs:  []Heredoc{{Name: "EOF1", Content: "one\n", Expand: true}},
			wantErrIs: `heredoc declaration "<<-EOF1" does not match parsed heredoc`,
		},
		{
			name:      "mismatched heredoc expand rejected",
			srcs:      []string{"<<'EOF1'"},
			dest:      "/dest/",
			heredocs:  []Heredoc{{Name: "EOF1", Content: "one\n", Expand: true}},
			wantErrIs: `heredoc declaration "<<'EOF1'" does not match parsed heredoc`,
		},
		{
			name:      "more declarations than heredocs rejected",
			srcs:      []string{"<<EOF1", "<<EOF2"},
			dest:      "/dest/",
			heredocs:  []Heredoc{h1},
			wantErrIs: `heredoc declaration "<<EOF2" does not match parsed heredoc`,
		},
		{
			name:      "fewer declarations than heredocs rejected",
			srcs:      []string{"local.txt"},
			dest:      "/dest/",
			heredocs:  []Heredoc{h1},
			wantErrIs: `COPY heredoc count (1) does not match declarations (0)`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := MatchCopyHeredocs(tt.srcs, tt.dest, tt.heredocs)
			if tt.wantErrIs != "" {
				require.ErrorContains(t, err, tt.wantErrIs)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
