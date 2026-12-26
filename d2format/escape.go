package d2format

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/internal/d2string"
)

func escapeSingleQuotedValue(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\'':
			b.WriteByte('\'')
		case '\n':
			// TODO: Unified string syntax.
			b.WriteByte('\\')
			b.WriteByte('n')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func escapeDoubledQuotedValue(s string, inKey bool) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
		case '\n':
			b.WriteByte('\\')
			b.WriteByte('n')
			continue
		}
		if !inKey && r == '$' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func escapeUnquotedValue(s string, inKey, wholeToken bool) string {
	if wholeToken && s == "" {
		return `""`
	}

	if wholeToken && strings.EqualFold(s, "null") {
		return `'null'`
	}

	var b strings.Builder
	for i, r := range s {
		switch r {
		case '\'', '"', '|':
			if i == 0 {
				b.WriteByte('\\')
			}
		case '\n':
			b.WriteByte('\\')
			b.WriteByte('n')
			continue
		default:
			if inKey {
				switch r {
				case '-':
					if i+1 < len(s) && s[i+1] == '-' {
						b.WriteByte('\\')
					}
				case '&':
					if i == 0 {
						b.WriteByte('\\')
					}
				default:
					if strings.ContainsRune(d2ast.UnquotedKeySpecials, r) {
						b.WriteByte('\\')
					}
				}
			} else if strings.ContainsRune(d2ast.UnquotedValueSpecials, r) {
				b.WriteByte('\\')
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

// The parser folds unquoted line continuations. Two pieces of literal text
// can then spell syntax that was absent on either physical line.
func escapeFoldedToken(raw string, inKey, first bool) string {
	if raw == "" {
		return raw
	}
	if first {
		openers := "'\"|[@"
		if inKey {
			openers = "'\"|(&"
		}
		if strings.IndexByte(openers, raw[0]) >= 0 || strings.HasPrefix(raw, "...") || (inKey && strings.HasPrefix(raw, "!&")) {
			raw = `\` + raw
		}
	}
	if !inKey || !strings.ContainsAny(raw, "-<") {
		return raw
	}
	var b strings.Builder
	start := 0
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' {
			i++
			continue
		}
		if raw[i] == '<' || (raw[i] == '-' && i+1 < len(raw) && strings.IndexByte("->*", raw[i+1]) >= 0) {
			b.WriteString(raw[start:i])
			b.WriteByte('\\')
			start = i
		}
	}
	if b.Len() == 0 {
		return raw
	}
	b.WriteString(raw[start:])
	return b.String()
}

// A parsed bare string can be moved into a position with different delimiters.
// Preserve its source spelling, escaping only characters that gain meaning.
func escapeRawInContext(raw string, pos tokenPosition, valueStart, last bool) string {
	// A folded line continuation can also leave a hash alone at value start.
	if strings.HasPrefix(raw, "#") && (pos&arrayItem != 0 || !valueStart || (last && raw == "#")) {
		raw = `\` + raw
	}
	brackets := pos&arrayItem != 0 && strings.Contains(raw, "]")
	dollar := pos&beforeMap != 0 && last && strings.HasSuffix(raw, "$")
	hash := strings.IndexByte(raw, '#') > 0 && (pos&linkValue == 0 || (pos&beforeMap != 0 && last && strings.HasSuffix(raw, "#")))
	if !brackets && !dollar && !hash {
		return raw
	}
	var b strings.Builder
	start, open := 0, 0
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' {
			i++
			continue
		}
		if raw[i] == '[' && pos&importPath != 0 {
			// The parser keeps a balanced suffix such as queue[1] in the path.
			open++
		} else if raw[i] == ']' && open > 0 {
			open--
		} else if (brackets && raw[i] == ']') || (dollar && i == len(raw)-1) || (hash && i > 0 && raw[i] == '#') {
			b.WriteString(raw[start:i])
			b.WriteByte('\\')
			start = i
		}
	}
	if b.Len() == 0 {
		return raw
	}
	b.WriteString(raw[start:])
	return b.String()
}

// A caller can edit a parsed fragment's text without updating its raw spelling.
// Compare before reusing the raw escapes, including the distinction between
// a literal \* and a wildcard. The parser folds line continuations before
// storing the raw fragment and trims trailing whitespace from the final value.
func matchesUnquotedFragment(raw, text string, last bool) bool {
	if !strings.Contains(raw, `\`) {
		return raw == text
	}
	escaped := false
	for _, r := range raw {
		if escaped {
			r = d2string.DecodeEscape(r)
			escaped = false
		} else if r == '\\' {
			escaped = true
			continue
		}
		if text == "" && last && unicode.IsSpace(r) {
			continue
		}
		want, size := utf8.DecodeRuneInString(text)
		if size == 0 || r != want {
			return false
		}
		text = text[size:]
	}
	return !escaped && text == ""
}
