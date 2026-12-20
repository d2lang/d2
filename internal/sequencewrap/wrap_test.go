package sequencewrap

import (
	"slices"
	"strings"
	"testing"
)

func TestSimpleBreakpointsMatchUnicode(t *testing.T) {
	for _, prefix := range []string{"", " ", "  ", "A", "one two", "3", "A1 2", "word  "} {
		for _, suffix := range []string{"", " ", "  ", "a", " Z", "42", " 3  4 ", "A B c", "or:", "hello-world", "中文", "e\u0301", "😀", "\tend"} {
			line := prefix + suffix
			if got, want := Breakpoints(line), unicodeBreakpoints(line); !slices.Equal(got, want) {
				t.Fatalf("%q: breaks %v, want %v", line, got, want)
			}
		}
	}
}

func TestMeasurementsReuseAcrossLimits(t *testing.T) {
	for _, line := range []string{
		"a", "  alpha    beta  gamma delta", "a b c d e f g",
		"表計算を編集  👋🏾  表示", strings.Repeat("a ", MaxBalancedWords),
		strings.Repeat("wide ", MaxBalancedWords+1),
	} {
		ends := Breakpoints(line)
		var m Measurements
		width := func(start, end int) int {
			s := strings.TrimRight(line[start:end], " \t")
			if s == "a" {
				return 0
			}
			if s == "d" {
				return 70000
			}
			return len(s) * 3
		}
		for _, limit := range []int{0, -5, 160, 35, 9, 17, 65536, 25, 7, 100000, 0, 14, 63, 100} {
			lines, lo, hi := m.Split(line, ends, limit, width)
			if limit < lo || limit >= hi {
				t.Fatalf("limit %d outside [%d,%d)", limit, lo, hi)
			}
			for _, probe := range []int{limit, max(lo, -20), min(hi-1, 100000)} {
				if probe < lo || probe >= hi {
					continue
				}
				want := Split(line, ends, probe, width)
				if !slices.Equal(lines, want) {
					t.Fatalf("%q at %d within [%d,%d): got %q, want %q", line, probe, lo, hi, lines, want)
				}
			}
		}
	}
}
