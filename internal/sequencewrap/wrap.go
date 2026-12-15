// Package sequencewrap provides line breaks shared by sequence labels and printed footnotes.
package sequencewrap

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// Breakpoints uses Unicode line boundaries for CJK and keeps URLs, paths, hyphenated
// identifiers, non-breaking spaces, and grapheme clusters intact.
func Breakpoints(line string) []int {
	// For a line of ASCII letters, digits and spaces, the only legal
	// breaks are after a run of spaces. Keep all punctuation and
	// non-ASCII text on the Unicode path below.
	var ends []int
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == ' ' {
			if i+1 < len(line) && line[i+1] != ' ' {
				ends = append(ends, i+1)
			}
		} else if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return unicodeBreakpoints(line)
		}
	}
	return append(ends, len(line))
}

func unicodeBreakpoints(line string) []int {
	var ends []int
	const identifierPunctuation = "/\\-_@"
	checkTokens := strings.ContainsAny(line, identifierPunctuation)
	var tokenEnd, opaqueEnd int
	// Scan graphemes and line boundaries independently. The combined
	// iterator also links in the Unicode word and sentence tables.
	graphemeState, lineState, lineEnd := -1, -1, 0
	for end := 0; end < len(line); {
		start := end
		cluster, _, _, state := uniseg.FirstGraphemeClusterInString(line[start:], graphemeState)
		graphemeState = state
		end += len(cluster)
		for lineEnd < end {
			segment, _, _, state := uniseg.FirstLineSegmentInString(line[lineEnd:], lineState)
			lineState = state
			lineEnd += len(segment)
		}
		// Unicode permits breaks between CJK characters even inside a URL.
		// Check each token once, keeping adjacent prose free to wrap.
		if checkTokens && start >= tokenEnd {
			tokenEnd = len(line)
			if sep := strings.IndexAny(line[start:], " \t\u3000、。！？「」"); sep >= 0 {
				tokenEnd = start + sep
			}
			if strings.ContainsAny(line[start:tokenEnd], identifierPunctuation) {
				opaqueEnd = tokenEnd
			}
		}
		if end < opaqueEnd || end == len(line) || end != lineEnd {
			continue
		}
		last, _ := utf8.DecodeLastRuneInString(line[:end])
		next, _ := utf8.DecodeRuneInString(line[end:])
		if last == ' ' || last == '\t' || cjk(last) || cjk(next) {
			ends = append(ends, end)
		}
	}
	return append(ends, len(line))
}

func cjk(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// MaxBalancedWords bounds the cost of balancing and caching line measurements.
const MaxBalancedWords = 32

// Split prefers the fewest lines, then the least variation in line width.
// At a fixed line count the sum of squared widths penalizes short final lines.
// The callback measures a substring at byte offsets, ignoring trailing spaces.
func Split(line string, ends []int, limit int, width func(start, end int) int) []string {
	if len(ends) == 1 {
		return []string{line}
	}
	if len(ends) > MaxBalancedWords {
		return greedy(line, ends, limit, width)
	}
	type cost struct {
		rows, next int
		squares    float64
	}
	var best [MaxBalancedWords + 1]cost
	for j := len(ends) - 1; j >= 0; j-- {
		start := 0
		if j > 0 {
			start = ends[j-1]
		}
		for k := j; k < len(ends); k++ {
			w := width(start, ends[k])
			if w > limit && k > j {
				break
			}
			tail := best[k+1]
			next := cost{tail.rows + 1, k + 1, tail.squares + float64(w)*float64(w)}
			if k == j || next.rows < best[j].rows || next.rows == best[j].rows && next.squares < best[j].squares {
				best[j] = next
			}
		}
	}
	result := make([]string, 0, best[0].rows)
	for j, start := 0, 0; j < len(ends); {
		j = best[j].next
		end := ends[j-1]
		result = append(result, strings.TrimRight(line[start:end], " \t"))
		start = end
	}
	return result
}

func greedy(line string, ends []int, limit int, width func(start, end int) int) []string {
	var result []string
	start := 0
	for len(ends) > 0 {
		// Exponential search limits the amount of text remeasured when
		// paragraphs are long but the available width is very small.
		fits := func(n int) bool { return width(start, ends[n-1]) <= limit }
		n := 1
		for n*2 <= len(ends) && fits(n*2) {
			n *= 2
		}
		n += sort.Search(min(n, len(ends)-n), func(j int) bool { return !fits(n + j + 1) })
		end := ends[n-1]
		s := line[start:end]
		if end < len(line) {
			s = strings.TrimRight(s, " \t")
		}
		result = append(result, s)
		start = end
		ends = ends[n:]
	}
	return result
}
