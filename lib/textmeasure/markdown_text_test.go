package textmeasure

import "testing"

func TestMarkdownText(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{"  **Pay**   [now](https://example.org) &amp; wait", "Pay now & wait"},
		{"# Start\n\nA  \nB\nC", "Start\nA\nB C"},
		{"a\n\n```text\n  b \n    c\n```", "a\n  b \n    c"},
		{"3. API\n4. DB", "3. API\n4. DB"},
		{"A | B\n---|---\n1 | 2", "A | B\n1 | 2"},
	} {
		got, err := MarkdownText(tc.source)
		if err != nil || got != tc.want {
			t.Errorf("MarkdownText(%q) = %q, %v, want %q", tc.source, got, err, tc.want)
		}
	}
}
