package d2scenebuild

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
)

func TestSequenceBadgeScene(t *testing.T) {
	for _, tc := range []struct {
		style, language, label string
	}{
		{d2target.SequenceNumberFilled, "", ""},
		{d2target.SequenceNumberPaired, "", "Received"},
		{d2target.SequenceNumberTinted, "markdown", "**Ready**"},
		{d2target.SequenceNumberPaired, "javascript", "const value = 2"},
		{d2target.SequenceNumberFilled, "latex", "x^2"},
	} {
		t.Run(tc.style+"/"+tc.language, func(t *testing.T) {
			diagram := validDiagram()
			c := &diagram.Connections[0]
			c.SequenceRole, c.SequenceNumber, c.SequenceNumberStyle = "message", 12, tc.style
			c.DstArrow, c.StrokeDash = d2target.TriangleArrowhead, 3
			c.LabelPosition = "OUTSIDE_TOP_CENTER"
			c.Text = d2target.Text{Label: tc.label, Language: tc.language, FontSize: 18, FontFamily: "mono", Underline: true}
			c.SequenceNumberWidth, c.LabelHeight = d2target.SequenceBadgeSize(12, c.FontSize, tc.label != "")
			c.LabelWidth = c.SequenceNumberWidth
			if tc.label != "" {
				c.LabelWidth += 214
				c.LabelHeight = 54
			}
			c.Fill = "#eeeeee"
			doc, err := Build(t.Context(), diagram, Options{Assets: testAssetOptions(t)})
			if err != nil {
				t.Fatal(err)
			}
			bg := findSceneNode(t, doc.Root, "a-b:number-fill").Primitive.(d2scene.Rect)
			n := findSceneNode(t, doc.Root, "a-b:number:0").Primitive.(d2scene.TextRun)
			tint := findOptionalSceneNode(doc.Root, "a-b:number-tint")
			if tc.style == d2target.SequenceNumberTinted {
				if tint == nil || tint.Opacity != .18 || tint.Primitive.(d2scene.Rect).Fill != n.Fill {
					t.Fatal("tint must use the number's ink at 18% opacity")
				}
			} else if tint != nil {
				t.Fatal("unexpected tint on a solid or outlined badge")
			}
			if n.Text != "12" || n.Font.Weight != 700 || n.Font.Family != "SourceCodePro" || n.Underline || n.Anchor != d2scene.AnchorMiddle ||
				n.Origin.X != bg.Box.X+bg.Box.Width/2 || n.Origin.Y <= bg.Box.Y || n.Origin.Y >= bg.Box.Y+bg.Box.Height {
				t.Fatalf("number %+v is not centered in %+v", n, bg)
			}
			if bg.Fill == nil || n.Fill == nil || bg.Fill == n.Fill || bg.RadiusX != bg.Box.Height/2 || bg.RadiusY != bg.RadiusX {
				t.Fatalf("invalid number badge %+v with ink %+v", bg, n.Fill)
			}
			if (bg.Stroke != nil) != (tc.style == d2target.SequenceNumberPaired) {
				t.Fatalf("unexpected reply outline: %+v", bg.Stroke)
			}
			stroke := 0.
			if bg.Stroke != nil {
				stroke = bg.Stroke.Width
			}
			w, h := d2target.SequenceBadgeSize(12, c.FontSize, false)
			if bg.Box.Width+stroke != float64(w) || bg.Box.Height+stroke != float64(h) {
				t.Fatalf("badge exceeds the measured size: %+v", bg)
			}
			x := math.Round(c.GetLabelTopLeft().X)
			switch tc.language {
			case "":
				fill := findSceneNode(t, doc.Root, "a-b:label-fill").Primitive.(d2scene.Rect)
				if fill.Box.X != x-5 || fill.Box.Width != float64(c.LabelWidth+10) {
					t.Fatalf("caption fill does not cover the number and text: %+v", fill)
				}
				if tc.label == "" {
					if findOptionalSceneNode(doc.Root, "a-b:label:0") != nil {
						t.Fatal("an unlabeled message should paint just its badge")
					}
				} else {
					text := findSceneNode(t, doc.Root, "a-b:label:0").Primitive.(d2scene.TextRun)
					if text.Text != tc.label || text.Origin.X != x+float64(c.LabelWidth+c.SequenceNumberWidth)/2 {
						t.Fatalf("plain caption duplicated or overlapped its badge: %+v", text)
					}
				}
			case "latex":
				formula := findSceneNode(t, doc.Root, "a-b:label:0").Primitive.(d2scene.Image)
				if formula.Box.X != x+float64(c.SequenceNumberWidth) {
					t.Fatalf("formula did not clear the badge: %+v", formula.Box)
				}
			default:
				group := findSceneNode(t, doc.Root, "a-b:markdown")
				if bg.Box.X < 0 || bg.Box.Y < 0 || bg.Box.X+bg.Box.Width > float64(c.LabelWidth) || bg.Box.Y+bg.Box.Height > float64(c.LabelHeight) {
					t.Fatalf("rich badge clipped by viewport: %+v", bg.Box)
				}
				for _, child := range group.Children {
					if run, ok := child.Primitive.(d2scene.TextRun); ok && child.ID != "a-b:number:0" && run.Origin.X <= bg.Box.X+bg.Box.Width {
						t.Fatalf("unexpected text next to the badge: %+v", run)
					}
				}
			}
		})
	}
}

func TestTransparentBadgeKeepsWrappedCaptionPosition(t *testing.T) {
	diagram := validDiagram()
	c := &diagram.Connections[0]
	c.SequenceRole, c.SequenceNumber, c.SequenceNumberStyle = "message", 1, d2target.SequenceNumberFilled
	c.LabelPosition, c.WrappedLabel = "OUTSIDE_TOP_CENTER", "Read\nrecord"
	c.Text = d2target.Text{Label: "Read record", FontSize: 18, LabelWidth: 90, LabelHeight: 46}
	c.SequenceNumberWidth, _ = d2target.SequenceBadgeSize(1, c.FontSize, true)
	c.Color = "transparent"
	doc, err := Build(t.Context(), diagram, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if findOptionalSceneNode(doc.Root, "a-b:number-fill") != nil || findOptionalSceneNode(doc.Root, "a-b:number:0") != nil {
		t.Fatal("transparent font left a visible badge")
	}
	for id, want := range map[string]string{"a-b:label:0": "Read", "a-b:label:1": "record"} {
		run := findSceneNode(t, doc.Root, id).Primitive.(d2scene.TextRun)
		if run.Text != want || run.Origin.X != math.Round(c.GetLabelTopLeft().X)+float64(c.LabelWidth+c.SequenceNumberWidth)/2 {
			t.Fatalf("wrapped text moved into the badge column: %+v", run)
		}
	}
}
