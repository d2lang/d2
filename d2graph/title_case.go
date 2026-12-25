package d2graph

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// titleCase capitalizes the first cased letter of every word and lowercases
// the others, as cases.Title(language.Und) of golang.org/x/text does. That
// package links its language matcher, the rules of other languages and Unicode
// normalization, over 100 KB of D2.js. The tables of package unicode, which D2
// links anyway, are enough for all but the few runes listed below.
func titleCase(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	inWord, afterMid, copied := false, false, 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		text := s[i : i+size]
		i += size
		mid := isWordMid(r)
		inWord = inWord && !(afterMid && mid)
		afterMid = mid
		switch {
		case i <= copied || !isCased(r):
			inWord = inWord && keepsWord(r)
		case !inWord:
			inWord = true
			text = string(unicode.ToTitle(r))
			if r >= utf8.RuneSelf {
				if _, title, ok := strings.Cut(titleExpansions, " "+string(r)); ok {
					text, _, _ = strings.Cut(title, " ")
				}
			}
		case r == 'Σ':
			// Sigma has a form of its own at the end of a word, not counting
			// marks and punctuation that a letter could still follow.
			rest := strings.TrimLeftFunc(s[i:], isCaseIgnorable)
			copied = len(s) - len(rest)
			text = "ς"
			if next, _ := utf8.DecodeRuneInString(rest); isCased(next) {
				text = "σ"
			}
		case r == 'İ':
			text = "i\u0307"
		default:
			text = string(unicode.ToLower(r))
		}
		out.WriteString(text)
	}
	return out.String()
}

// titleExpansions holds the letters with a title case of several runes, each
// followed by it.
const titleExpansions = "" +
	" ßSs ŉʼN ǰJ\u030c ΐΙ\u0308\u0301 ΰΥ\u0308\u0301 ևԵւ ẖH\u0331 ẗT\u0308 ẘW\u030a ẙY\u030a ẚAʾ ὐΥ\u0313" +
	" ὒΥ\u0313\u0300 ὔΥ\u0313\u0301 ὖΥ\u0313\u0342 ᾲᾺ\u0345 ᾴΆ\u0345 ᾶΑ\u0342 ᾷΑ\u0342\u0345 ῂῊ\u0345 ῄΉ\u0345 ῆΗ\u0342 ῇΗ\u0342\u0345 ῒΙ\u0308\u0300" +
	" \u1fd3Ι\u0308\u0301 ῖΙ\u0342 ῗΙ\u0308\u0342 ῢΥ\u0308\u0300 \u1fe3Υ\u0308\u0301 ῤΡ\u0313 ῦΥ\u0342 ῧΥ\u0308\u0342 ῲῺ\u0345 ῴΏ\u0345 ῶΩ\u0342 ῷΩ\u0342\u0345" +
	" ﬀFf ﬁFi ﬂFl ﬃFfi ﬄFfl ﬅSt ﬆSt ﬓՄն ﬔՄե ﬕՄի ﬖՎն ﬗՄխ "

func isCased(r rune) bool {
	if r <= unicode.MaxLatin1 {
		return unicode.IsLetter(r)
	}
	return unicode.IsLower(r) || unicode.IsUpper(r) ||
		unicode.In(r, unicode.Lt, unicode.Other_Lowercase, unicode.Other_Uppercase)
}

// isWordMid reports whether r is punctuation that joins the letters around it
// into one word, unless there are two in a row.
func isWordMid(r rune) bool {
	return strings.ContainsRune("'.:·\u0387՟״‘’․‧︓﹒﹕＇．：", r)
}

func isCaseIgnorable(r rune) bool {
	return isWordMid(r) || unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}

// keepsWord reports whether a word goes on past the uncased rune r. Scripts
// written without spaces between words end it.
func keepsWord(r rune) bool {
	switch {
	case isWordMid(r) || unicode.Is(wordSymbols, r):
		return true
	case r == 0x200B || 0x3031 <= r && r <= 0x3035 || r == 'ー' || r == 'ｰ':
		return false
	case unicode.In(r, unicode.L, unicode.Nl):
		return !unicode.In(r, unicode.Ideographic, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer,
			unicode.Myanmar, unicode.Ahom, unicode.Tai_Le, unicode.New_Tai_Lue, unicode.Tai_Tham, unicode.Tai_Viet)
	}
	return unicode.In(r, unicode.M, unicode.Nd, unicode.Pc, unicode.Cf)
}

// wordSymbols are the symbols and punctuation that Unicode's word breaking
// counts as letters, digits or marks.
var wordSymbols = &unicode.RangeTable{
	R16: []unicode.Range16{
		{0xB8, 0xB8, 1}, {0x2C2, 0x2C5, 1}, {0x2D2, 0x2D7, 1}, {0x2DE, 0x2DF, 1}, {0x2E5, 0x2EB, 1}, {0x2ED, 0x2ED, 1},
		{0x2EF, 0x2FF, 1}, {0x55A, 0x55C, 1}, {0x55E, 0x55E, 1}, {0x58A, 0x58A, 1}, {0x5F3, 0x5F3, 1}, {0x66B, 0x66B, 1},
		{0x19DA, 0x19DA, 1}, {0x202F, 0x202F, 1}, {0xA708, 0xA716, 1}, {0xA720, 0xA721, 1}, {0xA789, 0xA78A, 1}, {0xAB5B, 0xAB5B, 1},
	},
	R32: []unicode.Range32{{0x1F3FB, 0x1F3FF, 1}},
}
