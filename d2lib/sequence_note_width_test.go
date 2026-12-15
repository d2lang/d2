package d2lib

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/go2"
)

func TestSequenceNoteWidth(t *testing.T) {
	const hold = "Hold H7 expires at noon unless the order ships first"
	for _, tc := range []struct{ name, body, original string }{
		{"single", "Bank.expiry: " + hold + " {shape: page}", hold},
		{"shared", "Shop.expiry: " + hold + " {shape: page}\nBank.expiry: {shape: page}", hold},
		{"reverse", "Bank.expiry: " + hold + " {shape: page}\nShop.expiry: {shape: page}", hold},
		{"nested", "box: {shape: edge-group; Shop.expiry: " + hold + " {shape: page}}", hold},
		{"authored breaks", `Bank.expiry: "Payment window\nHold H7 expires at noon unless the order ships first" {shape: page}`, "Payment window\n" + hold},
		{"unicode", "Bank.expiry: 支払い情報を確認してから注文を確定してください {shape: page}", "支払い情報を確認してから注文を確定してください"},
		{"many words", "Shop.expiry: " + strings.Repeat("wait a minute ", 14) + "and try again {shape: page}", strings.Repeat("wait a minute ", 14) + "and try again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "shape: sequence-diagram\nShop -> Bank: Reserve $40\n" + tc.body + "\nBank -> Shop: Held {style.stroke-dash: 3}"
			natural, _, _ := sequenceAtWidth(t, src, CompileOptions{})
			opts := CompileOptions{SequenceWidth: go2.Pointer(int64(320))}
			d, g, warnings := sequenceAtWidth(t, src, opts)
			if len(warnings) > 0 || sequencePixels(d) > 320 || sequencePixels(natural) <= 320 {
				t.Fatalf("natural=%d fitted=%d warnings=%v", sequencePixels(natural), sequencePixels(d), warnings)
			}
			matches := 0
			for _, s := range d.Shapes {
				if s.SequenceRole != "note" {
					continue
				}
				matches++
				if s.Label != tc.original || s.WrappedLabel == "" || s.VisualLabel() != s.WrappedLabel || !strings.Contains(s.WrappedLabel, "\n") {
					t.Fatalf("label %q wrapped %q", s.Label, s.WrappedLabel)
				}
				if strings.Join(strings.Fields(s.WrappedLabel), "") != strings.Join(strings.Fields(s.Label), "") {
					t.Fatalf("lost text: %q", s.WrappedLabel)
				}
				if strings.Contains(s.Label, "\n") && !strings.Contains(s.WrappedLabel, "window\nHold") {
					t.Fatalf("lost hard break: %q", s.WrappedLabel)
				}
				if s.LabelWidth > s.Width || s.LabelHeight > s.Height {
					t.Errorf("label %dx%d escapes page %dx%d", s.LabelWidth, s.LabelHeight, s.Width, s.Height)
				}
				if srcEdge, reply := d.Connections[0], d.Connections[1]; float64(s.Pos.Y) <= srcEdge.Route[0].Y || float64(s.Pos.Y+s.Height) >= reply.Route[0].Y {
					t.Error("note runs into a message row")
				}
				for _, o := range g.Objects {
					if o.AbsID() == s.ID && (o.Label.Value != tc.original || o.WrappedLabel != s.WrappedLabel) {
						t.Fatal("graph label or display text changed in export")
					}
				}
			}
			if matches != 1 {
				t.Fatalf("got %d pages", matches)
			}
			raw, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			var decoded d2target.Diagram
			if err = json.Unmarshal(raw, &decoded); err != nil {
				t.Fatal(err)
			}
			b, err := d2svg.Render(&decoded, nil)
			if err != nil || !bytes.Contains(b, []byte("<tspan")) {
				t.Fatalf("missing SVG line breaks after JSON round trip: %v", err)
			}
			for _, s := range natural.Shapes {
				if s.WrappedLabel != "" {
					t.Fatal("note wrapped at natural width")
				}
			}
		})
	}
}

func TestSequenceNoteWidthHonorsExplicitGeometryAndRichLabels(t *testing.T) {
	for _, body := range []string{
		"A very long note about the order {shape: page; width: 500}",
		"A very long note about the order {shape: page; height: 90}",
		"A very long note about the order {shape: page; label.near: outside-top-center}",
		"one_identifier_that_cannot_safely_break {shape: page}",
		"|md\n  A very **long note** about the order\n| {shape: page}",
		"|go\n  fmt.Println(orderNumber, orderTotal)\n| {shape: page}",
	} {
		src := "shape: sequence-diagram\nShop -> Bank: Hold\nShop.memo: " + body
		d, _, warn := sequenceAtWidth(t, src, CompileOptions{SequenceWidth: go2.Pointer(int64(180))})
		if len(warn) != 1 || warn[0].Code != "sequence-width-overflow" {
			t.Errorf("expected one honest overflow for %q, got %v", body, warn)
		}
		for _, s := range d.Shapes {
			if s.WrappedLabel != "" {
				t.Errorf("altered %q", body)
			}
		}
	}
}

func TestSequenceNoteWidthPremeasured(t *testing.T) {
	const src = `shape: sequence-diagram
App -> API: Request a new billing statement for the customer
API.memo: Please confirm delivery before closing the request {shape: page; style.bold: true}
API -> App: Done`
	g, _, err := d2compiler.Compile("", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	pre := g.Texts()
	for _, txt := range pre {
		txt.Dimensions = *d2graph.GetTextDimensions(nil, ruler, txt, nil)
	}
	opts := CompileOptions{SequenceWidth: go2.Pointer(int64(340))}
	before, _, warnings := sequenceAtWidth(t, src, opts)
	opts.MeasuredTexts = pre
	after, _, more := sequenceAtWidth(t, src, opts)
	if len(warnings)+len(more) > 0 || sequencePixels(before) != sequencePixels(after) {
		t.Fatalf("premeasurement changed layout at 340px: %v %v", warnings, more)
	}
	for i, s := range after.Shapes {
		if s.SequenceRole == "note" && (s.WrappedLabel == "" || s.WrappedLabel != before.Shapes[i].WrappedLabel || s.Width != before.Shapes[i].Width || s.Height != before.Shapes[i].Height) {
			t.Fatal("premeasured note changed")
		}
	}
}
