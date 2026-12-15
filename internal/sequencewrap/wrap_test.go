package sequencewrap

import (
	"slices"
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
