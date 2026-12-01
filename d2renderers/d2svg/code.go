package d2svg

import (
	"strings"
	"unicode/utf8"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters/svg"
)

const (
	codeSpace = "\u00a0"
	codeTab   = "\u00a0\u00a0\u00a0\u00a0"
	xmlFFFD   = "\uFFFD"
)

// escapeCodeText escapes a code token for XML 1.0 character data. It emits real
// nonbreaking spaces to retain indentation (including the existing four-space
// tab expansion), escapes XML markup characters, and replaces characters
// disallowed by XML 1.0 (as well as invalid UTF-8 bytes) with U+FFFD, matching
// encoding/xml.EscapeText.
func escapeCodeText(s string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		var repl string
		width := 1
		if c := s[i]; c < utf8.RuneSelf {
			switch c {
			case '&':
				repl = "&amp;"
			case '<':
				repl = "&lt;"
			case '>':
				repl = "&gt;"
			case ' ':
				repl = codeSpace
			case '\t':
				repl = codeTab
			case '\n', '\r':
				i++
				continue
			default:
				if c >= 0x20 {
					i++
					continue
				}
				repl = xmlFFFD
			}
		} else {
			var r rune
			r, width = utf8.DecodeRuneInString(s[i:])
			// Valid multi-byte UTF-8 excludes surrogates and > U+10FFFF; only
			// U+FFFE and U+FFFF remain outside XML 1.0's Char production.
			if (r == utf8.RuneError && width == 1) || r == 0xFFFE || r == 0xFFFF {
				repl = xmlFFFD
			} else {
				i += width
				continue
			}
		}
		if last == 0 {
			if i == 0 && width == len(s) {
				return repl
			}
			b.Grow(len(s) + 8)
		}
		b.WriteString(s[last:i])
		b.WriteString(repl)
		i += width
		last = i
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// Copied private functions from chroma. Their public functions do too much (write the whole SVG document)
// https://github.com/alecthomas/chroma
// >>> BEGIN

func styleToSVG(style *chroma.Style, overrideColor bool) map[chroma.TokenType]string {
	converted := map[chroma.TokenType]string{}
	// NOTE this is in the original source code, but it just makes unhighlightable code turn into the bg color
	// Which I don't understand, and I get the results I want when I remove it.
	// bg := style.Get(chroma.Background)
	for t := range chroma.StandardTypes {
		entry := style.Get(t)
		// if t != chroma.Background {
		//   entry = entry.Sub(bg)
		// }
		if entry.IsZero() {
			continue
		}
		if overrideColor {
			entry.Colour = 0
		}
		converted[t] = svg.StyleEntryToSVG(entry)
	}
	return converted
}

func styleAttr(styles map[chroma.TokenType]string, tt chroma.TokenType) string {
	if _, ok := styles[tt]; !ok {
		tt = tt.SubCategory()
		if _, ok := styles[tt]; !ok {
			tt = tt.Category()
			if _, ok := styles[tt]; !ok {
				return ""
			}
		}
	}
	// Custom code
	out := styles[tt]
	classes := []string{}

	if strings.Contains(out, `font-weight="bold"`) {
		out = strings.Replace(out, `font-weight="bold"`, ``, 1)
		classes = append(classes, "text-mono-bold")
	}
	if strings.Contains(out, `font-style="italic"`) {
		out = strings.Replace(out, `font-style="italic"`, ``, 1)
		classes = append(classes, "text-mono-italic")
	}

	if len(classes) > 0 {
		out += `class="` + strings.Join(classes, " ") + `"`
	}

	return strings.TrimSpace(out)
}

// <<< END
