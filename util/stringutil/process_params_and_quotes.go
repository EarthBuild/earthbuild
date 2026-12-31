package stringutil

import "strings"

// ProcessParamsAndQuotes takes in a slice of strings, and rearranges the slices
// depending on quotes and parenthesis.
//
// For example "hello ", "wor(", "ld)" becomes "hello ", "wor( ld)".
func ProcessParamsAndQuotes(args []string) []string {
	return ProcessParamsAndQuotesWithAtomic(args, nil)
}

// ProcessParamsAndQuotesWithAtomic behaves like ProcessParamsAndQuotes, except
// when not inside an open quote (though still honored inside an open '(' group),
// any arg for which isAtomic returns true is kept opaque without scanning its quotes or parens.
func ProcessParamsAndQuotesWithAtomic(args []string, isAtomic func(string) bool) []string {
	var (
		openQuote rune
		sb        strings.Builder
		merged    = make([]string, 0, len(args))
	)

	for i, arg := range args {
		if (openQuote == 0 || openQuote == '(') && isAtomic != nil && isAtomic(arg) {
			if openQuote == 0 {
				merged = append(merged, arg)
				continue
			}

			sb.WriteString(arg)

			if i < len(args)-1 {
				sb.WriteByte(' ')
			}

			continue
		}

		sb.WriteString(arg)

		escaped := false

		for _, ch := range arg {
			if escaped {
				escaped = false
				continue
			}

			if openQuote != '\'' && ch == '\\' {
				escaped = true
				continue
			}

			if openQuote == 0 {
				if ch == '"' || ch == '\'' || ch == '(' {
					openQuote = ch
				}
			} else if openQuote == '"' && ch == '"' || openQuote == '\'' && ch == '\'' || openQuote == '(' && ch == ')' {
				openQuote = 0
			}
		}

		if openQuote == 0 {
			merged = append(merged, sb.String())
			sb.Reset()

			continue
		}

		// Unterminated quote - join up two args into one.
		// Add a space between joined-up args.

		if i < len(args)-1 {
			sb.WriteByte(' ')
		}
	}

	if openQuote != 0 {
		// Unterminated quote case.
		merged = append(merged, sb.String())
	}

	return merged
}
