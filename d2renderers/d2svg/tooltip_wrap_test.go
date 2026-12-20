package d2svg

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTooltipWrapping(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text          string
		width, height int
		want          []string
	}{
		{"short", 5, 1, []string{"short"}},
		{"one two three", 6, 3, []string{"one", "two", "three"}},
		{"abcdefghi", 4, 3, []string{"abcd", "efgh", "i"}},
		{"abcdefghi", 4, 2, []string{"abcd", "efg…"}},
		{"a\n\nb", 2, 3, []string{"a", "", "b"}},
		{"a\n\nb", 2, 2, []string{"a", "…"}},
		{"cafe\u0301s", 4, 2, []string{"caf", "e\u0301s"}},
		{"a👩‍💻b", 2, 3, []string{"a", "👩‍💻", "b"}},
		{"👩‍💻", 1, 1, []string{"👩‍💻"}},
		{"日本語", 1, 2, []string{"日", "…"}},
	} {
		got := wrapTooltipLines(tc.text, tc.width, tc.height, utf8.RuneCountInString)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q at %dx%d: got %q, want %q", tc.text, tc.width, tc.height, got, tc.want)
		}
	}
}

// A narrow, short viewport only needs to measure the visible prefix.
// Count input to the ruler instead of timing a machine-dependent render.
func TestTooltipStopsMeasuringAfterLastVisibleLine(t *testing.T) {
	t.Parallel()
	const width = 32
	measured := 0
	measure := func(s string) int {
		measured += len(s)
		return utf8.RuneCountInString(s)
	}
	got := wrapTooltipLines(strings.Repeat("x", 32768), width, 2, measure)
	if len(got) != 2 || got[0] != strings.Repeat("x", width) || got[1] != strings.Repeat("x", width-1)+"…" {
		t.Fatalf("unexpected visible lines: %q", got)
	}
	if measured > 1024 {
		t.Fatalf("measured %d bytes to display two %d-character lines", measured, width)
	}
}
