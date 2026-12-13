package sequencediagram_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	sequencediagram "github.com/d2lang/d2/internal/d2layouts/d2sequence2"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestSequenceBadgeDimensions(t *testing.T) {
	const source = `a -> b: Request
b -> a: Approved {style.stroke-dash: 3}
a -> b: |md **Bold** text|
b -> a: |js const amount = 5|
a -> b: |latex x^2|
b -- a: Wait
a -> b
a -- b
b -> a: "One\ntwo" {style.font-size: 23}
a -> b: Check
b -> a: Done
a -> b: Request`
	plain := messages(compile(t, "shape.numbered: false\n"+source))
	for _, style := range []string{"default", "paired", "filled", "tinted"} {
		t.Run(style, func(t *testing.T) {
			script := source
			if style != "default" {
				script = "shape.numbered: " + style + "\n" + source
			}
			g := compile(t, script)
			finiteBounds(t, g)
			number := 0
			for i, e := range messages(g) {
				want := plain[i].LabelDimensions
				if e.IsSequenceSeparator() {
					if e.SequenceNumber != 0 || e.SequenceNumberWidth != 0 || e.LabelDimensions != want {
						t.Errorf("wait %q must use only its caption dimensions %v, got %v", e.Label.Value, want, e.LabelDimensions)
					}
					continue
				}
				number++
				w, h := d2target.SequenceBadgeSize(number, e.Text().FontSize, e.Label.Value != "")
				want.Width += w
				want.Height = max(want.Height, h)
				if e.SequenceNumber != number || e.SequenceNumberWidth != w || e.LabelDimensions != want {
					t.Errorf("message %d: number %d, badge width %d, dimensions %v, want width %d and %v", number, e.SequenceNumber, e.SequenceNumberWidth, e.LabelDimensions, w, want)
				}
			}
		})
	}
}

func TestSequenceBadgePremeasurementAndWrapping(t *testing.T) {
	const prose = "Review the account details before confirming this order"
	source := "shape: sequence-diagram\n" + strings.Repeat("a -> b\n", 9) + "b -- a: " + prose + "\na -> b: " + prose
	g, _, err := d2compiler.Compile("", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	texts := g.Texts()
	for _, text := range texts {
		if text.Text == "" || strings.ContainsAny(text.Text, "0123456789") {
			t.Fatalf("badge leaked into a text measurement: %q", text.Text)
		}
		text.Dimensions = *d2graph.GetTextDimensions(nil, ruler, text, nil)
	}
	if err := g.SetDimensions(texts, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	opts := sequencediagram.FitOptions{Width: 300, MeasuredTexts: texts}
	if err := sequencediagram.LayoutToWidth(t.Context(), g, opts, nil); err != nil {
		t.Fatal(err)
	}
	finiteBounds(t, g)
	for _, e := range messages(g)[9:] {
		if !strings.Contains(e.WrappedLabel, "\n") || strings.ReplaceAll(e.WrappedLabel, "\n", " ") != prose {
			t.Fatalf("unexpected wrapping for message %d: %q", e.SequenceNumber, e.WrappedLabel)
		}
		text := e.Text()
		text.Text = e.WrappedLabel
		dims := d2graph.GetTextDimensions(nil, ruler, text, nil)
		if e.IsSequenceSeparator() {
			if e.LabelDimensions != *dims || e.SequenceNumberWidth != 0 {
				t.Fatalf("wrapped wait reserved space for a badge: %v, text %v", e.LabelDimensions, dims)
			}
			continue
		}
		w, h := d2target.SequenceBadgeSize(e.SequenceNumber, text.FontSize, true)
		if e.LabelDimensions.Width != dims.Width+w || e.LabelDimensions.Height != max(dims.Height, h) {
			t.Fatalf("message %d lost the badge column during wrapping: %v, text %v, badge %dx%d", e.SequenceNumber, e.LabelDimensions, dims, w, h)
		}
	}
}
