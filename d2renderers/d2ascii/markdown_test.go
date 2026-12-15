package d2ascii_test

import (
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/d2lang/d2/d2renderers/d2ascii"
)

func TestSequenceMarkdownCaptions(t *testing.T) {
	for _, tc := range []struct {
		markdown, want string
	}{
		{"[Pay now](https://example.org/pay)", "Pay now"},
		{"[Pay now](https://example.org/" + strings.Repeat("x", 8192) + ")", "Pay now"},
		{"**PAY** [details](https://example.org)", "PAY details"},
		{"[支付](https://example.org)", "支付"},
		{"[e\u0301 💻](https://example.org)", "e\u0301 💻"},
		{"[`Pay()`](https://example.org)", "Pay()"},
	} {
		board := compileSequence(t, "shape: sequence-diagram\nShop -> Bank: |md "+tc.markdown+" |\nBank -> Shop: Done")
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode, MaxCells: 1024})
			if err != nil {
				t.Fatal(err)
			}
			text := string(out)
			if strings.Count(text, "1. "+tc.want) != 1 || strings.Count(text, "2. Done") != 1 || strings.Contains(text, "example.org") {
				t.Fatalf("lost or malformed Markdown caption:\n%s", out)
			}
			width := uniseg.StringWidth(strings.SplitN(text, "\n", 2)[0])
			for row := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
				if uniseg.StringWidth(row) != width {
					t.Fatalf("terminal columns shifted on %q:\n%s", row, out)
				}
			}
		}
		for _, c := range board.Connections {
			if c.SequenceNumber == 1 && c.Label != tc.markdown {
				t.Fatal("text export changed the graphical label")
			}
		}
	}
}

func TestSequenceMarkdownLines(t *testing.T) {
	narrow := strings.Repeat("i", 38)
	board := compileSequence(t, `shape: sequence-diagram
Shop -> Bank: |md **First**<br/>[Second](https://example.org) |
Bank -> Shop: |md [`+narrow+`](https://example.org) |
Shop -> Bank: |json {"api": 201} |`)
	out, err := d2ascii.Render(t.Context(), board, nil)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{"1. First", "Second", "▶", "2. i", "◀", `3. {"api": 201}`, "▶"} {
		_, rest, ok := strings.Cut(text, want)
		if !ok {
			t.Fatalf("missing or misplaced %q:\n%s", want, out)
		}
		text = rest
	}
	_, payload, _ := strings.Cut(string(out), "2. ")
	payload, _, _ = strings.Cut(payload, "◀")
	if strings.Count(payload, "i") != len(narrow) {
		t.Fatalf("narrow glyphs were lost in wrapping:\n%s", out)
	}
}

func TestSequenceMarkdownOrdinals(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{`shape: sequence-diagram
Shop; Bank
result: Payment {
  shape: edge-group {branched: true; numbered: true}
  approved: Approved {Bank -> Shop: |md **Paid** |}
  declined: Declined {Bank -> Shop: |md [Retry](https://example.org) |}
}`, []string{"1a. Paid", "1b. Retry"}},
		{`shape: sequence-diagram {numbered: false}
Shop -- Bank: |md [Wait](https://example.org) |
Bank -> Bank: |md **Settle** |`, []string{"Wait", "Settle"}},
	} {
		board := compileSequence(t, tc.source)
		out, err := d2ascii.Render(t.Context(), board, nil)
		if err != nil {
			t.Fatal(err)
		}
		text := string(out)
		for _, want := range tc.want {
			if strings.Count(text, want) != 1 || strings.Contains(text, "1. ") || strings.Contains(text, "example.org") {
				t.Fatalf("expected %q with its original numbering:\n%s", want, out)
			}
		}
	}
}

func TestSequenceShapeCaptions(t *testing.T) {
	const raw = "**Review** [balance](https://example.org/"
	markdown := raw + strings.Repeat("x", 4096) + ")"
	for _, src := range []string{
		"Bank: $\nShop -> Bank: Paid",
		"Shop -> Bank: Send\nBank.info: {label: $; shape: page}\nBank -> Shop: Paid",
		"Shop -> Bank: Send\nBank.info: {label: $; shape: diamond}\nBank -> Shop: Paid",
		"step: $ {shape: edge-group\nShop -> Bank: Paid\n}",
		"Shop -> Bank.work: Send\nBank.work: $\nBank.work -> Shop: Paid",
	} {
		board := compileSequence(t, "shape: sequence-diagram\n"+strings.Replace(src, "$", "|md "+markdown+" |", 1))
		for _, mode := range []d2ascii.Charset{d2ascii.Unicode, d2ascii.ASCII} {
			out, err := d2ascii.Render(t.Context(), board, &d2ascii.RenderOpts{Charset: mode, MaxCells: 4096})
			if err != nil {
				t.Fatal(err)
			}
			text := string(out)
			if strings.Count(text, "Review balance") != 1 || strings.Contains(text, "example.org") || !strings.Contains(text, "Paid") {
				t.Fatalf("missing or unparsed label:\n%s", text)
			}
		}
		found := false
		for _, s := range board.Shapes {
			found = found || s.Label == markdown
		}
		if !found {
			t.Fatal("terminal export replaced the original Markdown")
		}
	}
}

func TestSequenceTransparentCaptions(t *testing.T) {
	board := compileSequence(t, `shape: sequence-diagram
Shop: Private {style.font-color: transparent}
Shop -> Bank: Send
Bank.note: Secret {shape: page; style.font-color: transparent}
Bank.event: Hidden {shape: diamond; style.font-color: transparent}
Bank -> Shop: Paid`)
	out, err := d2ascii.Render(t.Context(), board, nil)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if strings.Contains(text, "Private") || strings.Contains(text, "Secret") || strings.Contains(text, "Hidden") || !strings.Contains(text, "2. Paid") {
		t.Fatalf("unexpected text:\n%s", text)
	}
}
