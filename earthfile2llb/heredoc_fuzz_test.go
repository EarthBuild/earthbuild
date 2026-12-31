package earthfile2llb

import (
	"path"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func FuzzEscapeIfExistsLocalSrc(f *testing.F) {
	for _, seed := range []string{
		"",
		".",
		"./.",
		"/",
		"local.txt",
		"-dash.txt",
		"^caret.txt",
		"]bracket",
		`foo\bar`,
		"über.txt",
		"sub/nested.txt",
		"*.txt",
		"missingdir/*.txt",
		"a/b/c",
		"\x00",
		`a\`,
		`a\b`,
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, src string) {
		clean := strings.TrimPrefix(path.Join("/", src), "/")
		escaped := escapeIfExistsLocalSrc(src)

		if clean == "" {
			assert.Empty(t, escaped)

			return
		}

		firstSeg, _, _ := strings.Cut(clean, "/")
		if containsWildcards(firstSeg) {
			assert.Equal(t, clean, escaped)

			return
		}

		if !containsWildcards(clean) && utf8.ValidString(clean) {
			assert.True(t, strings.HasPrefix(escaped, "["), "escaped = %q for clean = %q", escaped, clean)

			d1, _ := splitWildcardsForTest(escaped)
			assert.Empty(t, d1, "d1 = %q for escaped = %q", d1, escaped)

			matched, err := path.Match(escaped, clean)
			require.NoError(t, err, "path.Match(%q, %q)", escaped, clean)
			assert.True(t, matched, "path.Match(%q, %q) = false", escaped, clean)

			wildEscaped := escapeIfExistsLocalSrc(clean + "/*.txt")
			wd1, _ := splitWildcardsForTest(wildEscaped)
			assert.Empty(t, wd1, "d1 = %q for wildEscaped = %q", wd1, wildEscaped)

			wildMatched, err := path.Match(wildEscaped, clean+"/a.txt")
			require.NoError(t, err, "path.Match(%q, %q)", wildEscaped, clean+"/a.txt")
			assert.True(t, wildMatched, "path.Match(%q, %q) = false", wildEscaped, clean+"/a.txt")
		}
	})
}

func FuzzNormalizeHeredocFilePath(f *testing.F) {
	for _, seed := range []string{
		"",
		"/",
		".",
		"..",
		"app.conf",
		"/app.conf",
		"sub/a",
		"a/../b",
		"a//b",
		"a/./b",
		"a\x00b",
		"über/x.conf",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, name string) {
		out, err := normalizeHeredocFilePath(name)
		if err != nil {
			return
		}

		assert.True(t, strings.HasPrefix(out, "/"), "out = %q", out)
		assert.NotEqual(t, "/", out)
		assert.Equal(t, -1, strings.IndexByte(out, 0), "out = %q", out)
		assert.Equal(t, path.Clean(out), out)

		for seg := range strings.SplitSeq(strings.TrimPrefix(out, "/"), "/") {
			assert.NotEmpty(t, seg, "empty segment in %q", out)
			assert.NotEqual(t, ".", seg, "dot segment in %q", out)
			assert.NotEqual(t, "..", seg, "dotdot segment in %q", out)
		}

		out2, err := normalizeHeredocFilePath(out)
		require.NoError(t, err, "normalizeHeredocFilePath(%q)", out)
		assert.Equal(t, out, out2, "want idempotent normalization")
	})
}

func FuzzFitsInlineHeredoc(f *testing.F) {
	for _, seed := range []string{
		"",
		"echo hi",
		"a'b'c",
		"\x00",
		strings.Repeat("a", maxInlineHeredocBytes-1),
		strings.Repeat("a", maxInlineHeredocBytes),
		strings.Repeat("a", maxInlineHeredocBytes+1),
		strings.Repeat("'", maxInlineHeredocBytes/5),
		strings.Repeat("'", maxInlineHeredocBytes/5+1),
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, script string) {
		want := strings.IndexByte(script, 0) < 0 &&
			len(strings.ReplaceAll(script, "'", "'\"'\"'")) <= maxInlineHeredocBytes
		assert.Equal(t, want, fitsInlineHeredoc(script))
	})
}

func FuzzSummarizeHeredoc(f *testing.F) {
	for _, seed := range []string{
		"",
		"   \n\t\n",
		"echo hi",
		"line1\nline2\n",
		strings.Repeat("x", maxHeredocSummaryRunes+10),
		"\x1b[31mred\x1b[0m",
		"über\tcafé\r\n",
		"\x00\xff",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, doc string) {
		out := summarizeHeredoc(doc)

		assert.True(t, utf8.ValidString(out), "out = %q", out)
		assert.LessOrEqual(t, utf8.RuneCountInString(out), maxHeredocSummaryRunes+3)
		assert.False(t, strings.ContainsAny(out, "\t\r\n"), "out = %q", out)

		for _, r := range out {
			assert.False(t, unicode.IsControl(r), "control rune %U in %q", r, out)
		}
	})
}
