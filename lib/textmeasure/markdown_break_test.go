package textmeasure

import "testing"

func TestHardBreakSoftLines(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, in, want string }{
		{"no newline", "foo bar", "foo bar"},
		{"soft break", "foo\nbar", "foo<br/>bar"},
		{"two soft breaks", "one\ntwo\nthree", "one<br/>two<br/>three"},
		{"paragraph", "foo\n\nbar", "foo\n\nbar"},
		{"list", "- a\n- b", "- a\n- b"},
		{"table", "| a | b |\n| --- | --- |\n| c | d |", "| a | b |\n| --- | --- |\n| c | d |"},
		{"fence", "```\ncode\n```", "```\ncode\n```"},
		{"inline code", "`foo\nbar`", "`foo\nbar`"},
		{"styled", "**foo**\n*bar*", "**foo**<br/>*bar*"},
		{"link", "[foo](https://example.com)\nbar", "[foo](https://example.com)<br/>bar"},
		{"already hard", "foo  \nbar", "foo  \nbar"},
		{"html break", "foo<br/>bar", "foo<br/>bar"},
		{"crlf", "foo\r\nbar", "foo<br/>bar"},
		{"after code", "```\ncode\n```\nthen\nmore", "```\ncode\n```\nthen<br/>more"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := HardBreakSoftLines(tc.in); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
