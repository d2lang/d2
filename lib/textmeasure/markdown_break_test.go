package textmeasure

import (
	"strings"
	"testing"
)

func TestHardBreakSoftLines(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, in, want string }{
		{"no newline", "foo bar", "foo bar"},
		{"soft break", "foo\nbar", "foo  \nbar"},
		{"two soft breaks", "one\ntwo\nthree", "one  \ntwo  \nthree"},
		{"paragraph", "foo\n\nbar", "foo\n\nbar"},
		{"list", "- a\n- b", "- a\n- b"},
		{"table", "| a | b |\n| --- | --- |\n| c | d |", "| a | b |\n| --- | --- |\n| c | d |"},
		{"fence", "```\ncode\n```", "```\ncode\n```"},
		{"inline code", "`foo\nbar`", "`foo\nbar`"},
		{"styled", "**foo**\n*bar*", "**foo**  \n*bar*"},
		{"link", "[foo](https://example.com)\nbar", "[foo](https://example.com)  \nbar"},
		{"already hard", "foo  \nbar", "foo  \nbar"},
		{"html break", "foo<br/>bar", "foo<br/>bar"},
		{"crlf", "foo\r\nbar", "foo  \nbar"},
		{"after code", "```\ncode\n```\nthen\nmore", "```\ncode\n```\nthen  \nmore"},
		{"blockquote", "> foo\n> bar", "> foo  \n> bar"},
		{"reference link", "[load\nbalancer]\n\n[load balancer]: https://example.org", "[load  \nbalancer]\n\n[load balancer]: https://example.org"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := HardBreakSoftLines(tc.in); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHardBreakSoftLinesRendersQuoteAndReferenceLink(t *testing.T) {
	t.Parallel()

	ruler, err := NewRuler()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("blockquote", func(t *testing.T) {
		layout, err := LayoutMarkdown(HardBreakSoftLines("> foo\n> bar"), ruler, nil, nil, 16)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		seenY := map[float64]struct{}{}
		for _, primitive := range layout.Primitives {
			if primitive.Kind != MarkdownTextPrimitive {
				continue
			}
			if strings.Contains(primitive.Text, ">") {
				t.Fatalf("blockquote marker leaked into rendered text %q", primitive.Text)
			}
			lines = append(lines, primitive.Text)
			seenY[primitive.Y] = struct{}{}
		}
		if strings.Join(lines, "\n") != "foo\nbar" || len(seenY) != 2 {
			t.Fatalf("rendered quote = %q on %d lines, want foo and bar on 2 lines", lines, len(seenY))
		}
	})

	t.Run("reference link", func(t *testing.T) {
		const source = "[load\nbalancer]\n\n[load balancer]: https://example.org"
		layout, err := LayoutMarkdown(HardBreakSoftLines(source), ruler, nil, nil, 16)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		var link string
		seenY := map[float64]struct{}{}
		for _, primitive := range layout.Primitives {
			if primitive.Kind != MarkdownTextPrimitive {
				continue
			}
			lines = append(lines, primitive.Text)
			seenY[primitive.Y] = struct{}{}
			if primitive.Link != "" {
				link = primitive.Link
			}
		}
		if link != "https://example.org" {
			t.Fatalf("link target = %q, want https://example.org", link)
		}
		if strings.Join(lines, "\n") != "load\nbalancer" || len(seenY) != 2 {
			t.Fatalf("rendered link text = %q on %d lines, want load and balancer on 2 lines", lines, len(seenY))
		}
	})
}

func TestHardBreakWidth(t *testing.T) {
	t.Parallel()
	ruler, err := NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	layout := func(markdown string) *MarkdownLayout {
		t.Helper()
		l, err := LayoutMarkdownCallout(markdown, ruler, nil, nil, 16)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	for _, line := range []string{"bar", "a much longer line", "second<br/>third"} {
		got := layout(HardBreakSoftLines("foo\n" + line))
		want := layout("foo<br/>" + line)
		if got.Width != want.Width || got.Height != want.Height {
			t.Errorf("line %q measured %dx%d, want %dx%d for the same text with <br/>", line, got.Width, got.Height, want.Width, want.Height)
		}
	}
}

func TestCalloutHoldsPaintedText(t *testing.T) {
	t.Parallel()
	ruler, err := NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, in string
		lines    int
	}{
		{"dash", "p99 — 900 ms  \np50 — 20 ms", 2},
		{"ellipsis", "wait… then retry  \nor give up", 2},
		{"one line", "p99 — 900 ms", 1},
		{"loose list", "- one\n\n- two\n\n- three", 3},
		{"after a table", "| k | v |\n|---|---|\n| 1 | 2 |\n\nafter", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layout, err := LayoutMarkdownCallout(tc.in, ruler, nil, nil, 16)
			if err != nil {
				t.Fatal(err)
			}
			lines := make(map[float64]bool)
			for _, p := range layout.Primitives {
				if p.Kind != MarkdownTextPrimitive || strings.TrimSpace(p.Text) == "" {
					continue
				}
				lines[p.Y] = true
				bottom := p.Y + p.FontSize/4 // below the baseline
				if p.X+p.Width > float64(layout.Width) || bottom > float64(layout.Height) {
					t.Errorf("%q ends at (%g, %g), outside the %dx%d box", p.Text, p.X+p.Width, bottom, layout.Width, layout.Height)
				}
			}
			if len(lines) != tc.lines {
				t.Errorf("painted %d lines, want %d", len(lines), tc.lines)
			}
		})
	}
}

func TestLabelHoldsPaintedText(t *testing.T) {
	t.Parallel()
	ruler, err := NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		in    string
		lines int
	}{
		{"# Alpha — Beta", 1},
		{"## Alpha — Beta", 1},
		{"Alpha — Beta", 1},
		{"**Alpha — Beta**", 1},
		{"Alpha—Beta", 1},
		{"Alpha… Beta", 1},
		{"…", 1},
		{"- one — two\n- three", 2},
		{"a — b  \nc — d", 2},
		{"> quote — here", 1},
		{"# Run `d2 fmt` now", 1},
		{"### Use `a.b.c()`", 1},
		{"### **bold x**", 1},
		{"| k — v | v |\n|---|---|\n| 1 | 2 |", 2},
	} {
		// A limit with room to spare must not change the label either.
		for _, maxWidth := range []int{0, 400} {
			layout, err := LayoutMarkdownWithWidth(tc.in, ruler, nil, nil, 16, maxWidth)
			if err != nil {
				t.Fatal(err)
			}
			if layout.Wrapped {
				t.Errorf("%q wrapped with room to spare", tc.in)
			}
			lines := make(map[float64]bool)
			for _, p := range layout.Primitives {
				if p.Kind != MarkdownTextPrimitive || strings.TrimSpace(p.Text) == "" {
					continue
				}
				lines[p.Y] = true
				if p.X+p.Width > float64(layout.Width) || p.Y+p.FontSize/4 > float64(layout.Height) {
					t.Errorf("%q: %q ends at (%g, %g), outside the %dx%d box", tc.in, p.Text, p.X+p.Width, p.Y, layout.Width, layout.Height)
				}
			}
			if len(lines) != tc.lines {
				t.Errorf("%q painted %d lines, want %d", tc.in, len(lines), tc.lines)
			}
		}
	}

	// A loose list is taller than its box for want of a margin. More width
	// would not help, so its size stays.
	layout, err := LayoutMarkdown("- one\n\n- two\n\n- three", ruler, nil, nil, 16)
	if err != nil {
		t.Fatal(err)
	}
	if layout.Width != 68 || layout.Height != 104 {
		t.Errorf("loose list measured %dx%d, want 68x104", layout.Width, layout.Height)
	}
}
