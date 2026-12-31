package stringutil

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestProcessParamsAndQuotes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   []string
		args []string
	}{
		{
			[]string{},
			[]string{},
		}, {
			[]string{""},
			[]string{""},
		}, {
			[]string{"abc", "def", "ghi"},
			[]string{"abc", "def", "ghi"},
		}, {
			[]string{"hello ", "wor(", "ld)"},
			[]string{"hello ", "wor( ld)"},
		}, {
			[]string{"hello ", "(wor(", "ld)"},
			[]string{"hello ", "(wor( ld)"},
		}, {
			[]string{"hello ", `"(wor("`, "ld)"},
			[]string{"hello ", `"(wor("`, "ld)"},
		}, {
			[]string{"let's", "go"},
			[]string{"let's go"},
		}, {
			[]string{"(hello)"},
			[]string{"(hello)"},
		}, {
			[]string{"  (hello)"},
			[]string{"  (hello)"},
		}, {
			[]string{"(hello", "    ooo)"},
			[]string{"(hello     ooo)"},
		}, {
			[]string{"--load=(+a-test-image", "--name=foo", "--var", "bar)"},
			[]string{"--load=(+a-test-image --name=foo --var bar)"},
		}, {
			[]string{`<<eo\'f`, "/dest"},
			[]string{`<<eo\'f`, "/dest"},
		}, {
			[]string{`<<'e'o\'f`, "/dest"},
			[]string{`<<'e'o\'f`, "/dest"},
		}, {
			[]string{`<<"a\"b"`, "/dest"},
			[]string{`<<"a\"b"`, "/dest"},
		}, {
			[]string{`\(a`, "/dest"},
			[]string{`\(a`, "/dest"},
		},
	}

	for _, tt := range tests {
		t.Run(strings.Join(tt.in, " "), func(t *testing.T) {
			t.Parallel()

			actualArgs := ProcessParamsAndQuotes(tt.in)
			assert.Equal(t, tt.args, actualArgs)
		})
	}
}

func TestProcessParamsAndQuotesWithAtomic(t *testing.T) {
	t.Parallel()

	isHeredocPrefix := func(arg string) bool {
		return strings.HasPrefix(arg, "<<")
	}

	tests := []struct {
		name     string
		isAtomic func(string) bool
		in       []string
		want     []string
	}{
		{
			name:     "atomic token with unescaped open paren preserved",
			isAtomic: isHeredocPrefix,
			in:       []string{"<<(a", "/dest"},
			want:     []string{"<<(a", "/dest"},
		},
		{
			name:     "atomic token with mid-token open paren preserved",
			isAtomic: isHeredocPrefix,
			in:       []string{"<<foo(bar", "/dest"},
			want:     []string{"<<foo(bar", "/dest"},
		},
		{
			name:     "non-atomic token still merges across open paren",
			isAtomic: isHeredocPrefix,
			in:       []string{"hello ", "wor(", "ld)"},
			want:     []string{"hello ", "wor( ld)"},
		},
		{
			name:     "open quote suppresses isAtomic check until closed",
			isAtomic: isHeredocPrefix,
			in:       []string{`"unclosed`, `<<(a"`},
			want:     []string{`"unclosed <<(a"`},
		},
		{
			name:     "atomic token inside open paren group stays opaque",
			isAtomic: isHeredocPrefix,
			in:       []string{"(", "cat", "<<'a)'", ")", "&&", "echo", "ok"},
			want:     []string{"( cat <<'a)' )", "&&", "echo", "ok"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := ProcessParamsAndQuotesWithAtomic(tt.in, tt.isAtomic)
			assert.Equal(t, tt.want, got)
		})
	}
}
