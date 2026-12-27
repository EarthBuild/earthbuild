package earthfile

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func FuzzParseHeredocDecl(f *testing.F) {
	for _, seed := range []string{
		"<<EOF",
		"<<-EOF",
		"<<'EOF'",
		`<<"EOF"`,
		"<<EO'F'",
		`<<\EOF`,
		"3<<IN1",
		"4294967295<<EOF",
		"4294967296<<EOF",
		"<< EOF",
		"<<- EOF",
		"<<",
		"<<<EOF",
		"0<<a",
		"<<\x00",
		"<<a\rb",
		"<<a\nb",
		"<<café",
		`<<a'b"c`,
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, src string) {
		decl, ok := ParseHeredocDecl(src)
		if !ok {
			return
		}

		assert.NotEmpty(t, decl.Name, "ParseHeredocDecl(%q) returned empty Name", src)
		assert.False(t, hasInvalidHeredocDelimByte(decl.Name),
			"ParseHeredocDecl(%q) returned invalid delimiter byte in %q", src, decl.Name)
	})
}

func FuzzChompHeredocContent(f *testing.F) {
	for _, seed := range []string{
		"",
		"\tline1\n\t\tline2\n",
		"  spaces\n\ttab\r\n",
		"no-nl\t",
		"\t\t\n",
		"\x00\t\r\xff",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, in string) {
		out := ChompHeredocContent(in)

		assert.Equal(t, out, ChompHeredocContent(out), "want idempotent chomp")
		assert.LessOrEqual(t, len(out), len(in))
		assert.Equal(t, strings.Count(in, "\n"), strings.Count(out, "\n"))

		for line := range strings.Lines(out) {
			assert.False(t, strings.HasPrefix(line, "\t"), "line still starts with tab: %q", line)
		}

		if !strings.Contains(in, "\t") {
			assert.Equal(t, in, out)
		}
	})
}
