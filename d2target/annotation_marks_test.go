package d2target

import (
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func markOf(t *testing.T, d *Diagram, id string) AnnotationMark {
	t.Helper()
	for _, m := range d.AnnotationMarks() {
		if m.ID == id {
			return m
		}
	}
	t.Fatalf("no mark for %q", id)
	return AnnotationMark{}
}

func labelled(s Shape, text string, w, h int) Shape {
	s.Label, s.LabelWidth, s.LabelHeight = text, w, h
	s.LabelPosition = label.InsideMiddleCenter.String()
	return s
}

// inLoop reports whether the point is inside the closed loop the stroke makes.
func inLoop(stroke []geo.Point, x, y float64) bool {
	inside := false
	for i, j := 0, len(stroke)-1; i < len(stroke); j, i = i, i+1 {
		a, b := stroke[i], stroke[j]
		if (a.Y > y) != (b.Y > y) && x < (b.X-a.X)*(y-a.Y)/(b.Y-a.Y)+a.X {
			inside = !inside
		}
	}
	return inside
}

func TestHighlightRunsOverTheLabel(t *testing.T) {
	note := &Annotation{Shape: AnnotationHighlight, Label: "note", LabelWidth: 40, LabelHeight: 20}
	d := &Diagram{Shapes: []Shape{labelled(annotatedShape("a", 100, 100, 120, 66, note), "API", 30, 21)}}
	m := markOf(t, d, "a")
	if len(m.Strokes) != 1 || !m.Flat || m.Opacity != AnnotationHighlightOpacity || m.Paint != DefaultHighlightStroke {
		t.Fatalf("highlight is %d strokes, flat %v, opacity %v, paint %q", len(m.Strokes), m.Flat, m.Opacity, m.Paint)
	}
	// As tall as the line of text, and a little longer than it at each end.
	pass := m.Strokes[0]
	from, to := pass[0], pass[len(pass)-1]
	if m.Width != 21 || from.X != 140 || to.X != 180 || math.Abs(from.Y-133) > 3 || math.Abs(to.Y-133) > 3 {
		t.Fatalf("highlight is %v wide from %v to %v, want it along the label at (145,122.5) 30x21", m.Width, from, to)
	}
	// A highlighter is too pale to write with: the note is in the default
	// pen, and beside the shape, not beside the label inside it.
	if m.NotePaint != DefaultAnnotationStroke {
		t.Fatalf("note is written in %q", m.NotePaint)
	}
	shape := geo.NewBox(geo.NewPoint(100, 100), 120, 66)
	if m.LabelBox == nil || overlapArea(m.LabelBox, shape) > 0 {
		t.Fatalf("note at %v covers the shape it describes", m.LabelBox)
	}

	// The pen colors the highlighter and font-color the note, separately.
	note.Stroke, note.FontColor = "#74C0FC", "navy"
	if m := markOf(t, d, "a"); m.Paint != "#74C0FC" || m.NotePaint != "navy" {
		t.Fatalf("mark %q and note %q, want the pen and the font color", m.Paint, m.NotePaint)
	}

	// One pass per line of text.
	d.Shapes[0] = labelled(d.Shapes[0], "two\nlines", 40, 42)
	if m := markOf(t, d, "a"); len(m.Strokes) != 2 || m.Width != 21 {
		t.Fatalf("two lines got %d passes %v wide", len(m.Strokes), m.Width)
	}

	// With no label it runs across the middle of the shape.
	d.Shapes[0] = annotatedShape("a", 100, 100, 120, 66, &Annotation{Shape: AnnotationHighlight})
	m = markOf(t, d, "a")
	if _, y1, _, y2 := m.Bounds(); len(m.Strokes) != 1 || y1 < 110 || y2 > 156 {
		t.Fatalf("unlabelled highlight spans y %v to %v", y1, y2)
	}

	// On a connection it runs over the connection's label.
	c := straight("(a -> b)[0]", 0, 0, 200, 0, &Annotation{Shape: AnnotationHighlight})
	c.Label, c.LabelWidth, c.LabelHeight, c.LabelPosition = "40 ms", 40, 21, label.InsideMiddleCenter.String()
	d = &Diagram{Connections: []Connection{c}}
	m = markOf(t, d, "(a -> b)[0]")
	pass = m.Strokes[0]
	if x1, x2 := pass[0].X, pass[len(pass)-1].X; !m.Flat || x1 != 75 || x2 != 125 {
		t.Fatalf("connection highlight runs from x %v to %v, flat %v; want it along the label in the middle", x1, x2, m.Flat)
	}
}

func TestHighlightAndUnderlineTrackPackageTopTabLabel(t *testing.T) {
	for _, shapeKind := range []string{AnnotationHighlight, AnnotationUnderline} {
		pkg := annotatedShape("pkg", 100, 100, 200, 200, &Annotation{Shape: shapeKind})
		pkg.Type = ShapePackage
		pkg.Label, pkg.LabelWidth, pkg.LabelHeight = "Core", 40, 20
		pkg.LabelPosition = label.InsideTopCenter.String()

		d := &Diagram{Shapes: []Shape{pkg}}
		m := markOf(t, d, "pkg")
		if len(m.Strokes) == 0 {
			t.Fatalf("%s: expected strokes", shapeKind)
		}
		_, y1, _, y2 := m.Bounds()
		tabBottom := 100.0 + 200.0*0.2 // 140
		if y1 >= tabBottom || y2 > tabBottom+8 {
			t.Fatalf("%s on package top-tab label drew at y=[%v, %v], expected inside top tab (y < %v)", shapeKind, y1, y2, tabBottom)
		}
	}
}

func TestArrowRunsFromItsNoteToItsTarget(t *testing.T) {
	a := &Annotation{Shape: AnnotationArrow, Label: "look", LabelWidth: 40, LabelHeight: 20}
	d := &Diagram{Shapes: []Shape{annotatedShape("a", 100, 100, 100, 60, a)}}
	shape := geo.NewBox(geo.NewPoint(100, 100), 100, 60)
	m := markOf(t, d, "a")
	if len(m.Strokes) != 3 {
		t.Fatalf("arrow is %d strokes, want a shaft and two barbs", len(m.Strokes))
	}
	shaft := m.Strokes[0]
	from, tip := shaft[0], shaft[len(shaft)-1]
	// It leaves the note and stops just short of the shape.
	if d := math.Hypot(from.X-nearestOnBox(m.LabelBox, from).X, from.Y-nearestOnBox(m.LabelBox, from).Y); d > 6 {
		t.Fatalf("arrow starts %v from its note", d)
	}
	near := nearestOnBox(shape, tip)
	if d := math.Hypot(tip.X-near.X, tip.Y-near.Y); d < 2 || d > 10 {
		t.Fatalf("arrow stops %v from its target", d)
	}
	if overlapArea(m.LabelBox, growBox(shape, 20)) > 0 {
		t.Fatalf("note at %v is not standing off from its target", m.LabelBox)
	}
	for _, barb := range m.Strokes[1:] {
		if barb[0] != tip || len(barb) != 2 || math.Hypot(barb[1].X-tip.X, barb[1].Y-tip.Y) < 8 {
			t.Fatalf("barb %v does not run back from the tip %v", barb, tip)
		}
	}

	// The same arrow whether it is being drawn or erased.
	d.Shapes[0].LeavingAnnotation = a
	if leaving := markOf(t, d, "a:leaving"); len(leaving.Strokes) != 3 || leaving.Strokes[0][3] != shaft[3] {
		t.Fatal("the leaving arrow bows the other way")
	}
	d.Shapes[0].LeavingAnnotation = nil

	// near picks the side the arrow comes from.
	a.Position = "bottom-center"
	if m := markOf(t, d, "a"); m.LabelBox.TopLeft.Y < 160 {
		t.Fatalf("note at %v, want it below the shape", m.LabelBox)
	}

	// An arrow with no words still points.
	d.Shapes[0].Annotation = &Annotation{Shape: AnnotationArrow}
	if m := markOf(t, d, "a"); len(m.Strokes) != 3 || m.LabelBox != nil {
		t.Fatalf("wordless arrow is %d strokes with note %v", len(m.Strokes), m.LabelBox)
	}

	// On a connection it points at the middle of the route.
	d = &Diagram{Connections: []Connection{straight("(a -> b)[0]", 0, 0, 200, 0, &Annotation{Shape: AnnotationArrow, Label: "slow", LabelWidth: 30, LabelHeight: 20})}}
	m = markOf(t, d, "(a -> b)[0]")
	tip = m.Strokes[0][len(m.Strokes[0])-1]
	if math.Hypot(tip.X-100, tip.Y) > 12 {
		t.Fatalf("arrow tip %v is not at the middle of the route", tip)
	}
}

func TestLassoLoopsRoundEveryMember(t *testing.T) {
	lasso := &Annotation{Shape: AnnotationLasso, Members: []string{"b", "c"}, Label: "together", LabelWidth: 60, LabelHeight: 20}
	d := &Diagram{Shapes: []Shape{
		annotatedShape("a", 0, 0, 100, 60, lasso),
		annotatedShape("b", 400, 0, 100, 60, nil),
		annotatedShape("c", 200, 300, 100, 60, nil),
		annotatedShape("far", 800, 0, 100, 60, nil),
	}}
	m := markOf(t, d, "a")
	if len(m.Strokes) != 1 {
		t.Fatalf("lasso is %d strokes, want one loop", len(m.Strokes))
	}
	loop := m.Strokes[0]
	for _, center := range [][2]float64{{50, 30}, {450, 30}, {250, 330}} {
		if !inLoop(loop, center[0], center[1]) {
			t.Fatalf("the loop leaves out the member at %v", center)
		}
	}
	if inLoop(loop, 850, 30) {
		t.Fatal("the loop holds a shape that is not a member")
	}
	// It runs past its own start, as a hand does, without meeting it.
	first, last := loop[0], loop[len(loop)-1]
	if gap := math.Hypot(first.X-last.X, first.Y-last.Y); gap < 3 {
		t.Fatalf("the loop closes exactly on itself (gap %v)", gap)
	}

	// A shape that pokes into the loop from the side is gone round.
	d = &Diagram{Shapes: []Shape{
		annotatedShape("a", 0, 0, 100, 60, &Annotation{Shape: AnnotationLasso, Members: []string{"b"}}),
		annotatedShape("b", 400, 0, 100, 60, nil),
		annotatedShape("poking", 200, 40, 100, 100, nil),
	}}
	loop = markOf(t, d, "a").Strokes[0]
	if inLoop(loop, 250, 48) || inLoop(loop, 205, 45) || inLoop(loop, 295, 45) {
		t.Fatal("the loop cuts through a shape that pokes into it")
	}
	for _, center := range [][2]float64{{50, 30}, {450, 30}, {250, 10}} {
		if !inLoop(loop, center[0], center[1]) {
			t.Fatalf("going round a shape left out %v", center)
		}
	}
	// A shape that sits right among the members cannot be left out.
	d.Shapes[2] = annotatedShape("among", 220, 10, 60, 30, nil)
	if loop = markOf(t, d, "a").Strokes[0]; !inLoop(loop, 250, 25) {
		t.Fatal("the loop bent round a shape that sits among its members")
	}

	// A lasso on one shape holds that shape, and a container holds its children.
	d = &Diagram{Shapes: []Shape{
		annotatedShape("box", 0, 0, 300, 200, &Annotation{Shape: AnnotationLasso}),
		annotatedShape("box.child", 40, 60, 100, 60, nil),
	}}
	loop = markOf(t, d, "box").Strokes[0]
	if !inLoop(loop, 90, 90) || !inLoop(loop, 5, 5) || !inLoop(loop, 295, 195) {
		t.Fatal("a lasso on a container does not hold all of it")
	}
}

func TestSegmentCrossesBox(t *testing.T) {
	box := geo.NewBox(geo.NewPoint(10, 10), 20, 20)
	for _, tc := range []struct {
		ax, ay, bx, by float64
		want           bool
	}{
		{0, 20, 40, 20, true},    // straight through
		{0, 0, 40, 40, true},     // corner to corner
		{0, 10, 40, 10, false},   // along the top edge
		{0, 0, 9, 40, false},     // passes to the left
		{15, 15, 25, 25, true},   // wholly inside
		{0, 0, 10, 10, false},    // ends on a corner
		{30, 0, 30, 40, false},   // along the right edge
		{-10, 35, 35, -10, true}, // clips the corner
	} {
		if got := segmentCrossesBox(geo.Point{X: tc.ax, Y: tc.ay}, geo.Point{X: tc.bx, Y: tc.by}, box); got != tc.want {
			t.Errorf("(%v,%v)-(%v,%v): got %v, want %v", tc.ax, tc.ay, tc.bx, tc.by, got, tc.want)
		}
	}
}

func TestNewMarksStayOnTheTenthGrid(t *testing.T) {
	d := &Diagram{
		Shapes: []Shape{
			labelled(annotatedShape("a", 3, 7, 87, 66, &Annotation{Shape: AnnotationHighlight}), "API", 31, 21),
			annotatedShape("b", 211, 13, 87, 66, &Annotation{Shape: AnnotationArrow, Label: "n", LabelWidth: 33, LabelHeight: 21}),
			annotatedShape("c", 97, 201, 87, 66, &Annotation{Shape: AnnotationLasso, Members: []string{"a", "b"}}),
		},
		Connections: []Connection{straight("(a -> b)[0]", 90, 40, 211, 46, &Annotation{Shape: AnnotationArrow})},
	}
	for _, m := range d.AnnotationMarks() {
		if len(m.Strokes) == 0 {
			t.Fatalf("%s drew nothing", m.ID)
		}
		for _, stroke := range m.Strokes {
			for _, p := range stroke {
				if x, y := p.X*10, p.Y*10; math.Abs(x-math.Round(x)) > 1e-9 || math.Abs(y-math.Round(y)) > 1e-9 {
					t.Fatalf("%s: point %v is not on the tenth-of-a-pixel grid", m.ID, p)
				}
			}
		}
	}
}

func TestValidateNewMarks(t *testing.T) {
	ok := &Diagram{
		Shapes: []Shape{
			annotatedShape("a", 0, 0, 100, 60, &Annotation{Shape: AnnotationLasso, Members: []string{"b"}}),
			annotatedShape("b", 200, 0, 100, 60, &Annotation{Shape: AnnotationHighlight}),
		},
		Connections: []Connection{straight("(a -> b)[0]", 100, 30, 200, 30, &Annotation{Shape: AnnotationArrow})},
	}
	if err := ValidateRenderTarget(ok); err != nil {
		t.Fatal(err)
	}
	for name, breakIt := range map[string]func(*Diagram){
		"shape": func(d *Diagram) { d.Connections[0].Annotation = &Annotation{Shape: AnnotationLasso} },
		"members": func(d *Diagram) {
			d.Shapes[1].Annotation = &Annotation{Shape: AnnotationHighlight, Members: []string{"a"}}
		},
	} {
		d := &Diagram{Shapes: append([]Shape(nil), ok.Shapes...), Connections: append([]Connection(nil), ok.Connections...)}
		breakIt(d)
		if err := ValidateRenderTarget(d); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("%s: got %v", name, err)
		}
	}
}

func TestLassoDoesNotCrossItself(t *testing.T) {
	// The shape between the two members is taller than the loop, so it reaches
	// across both of the loop's long edges and cannot be left out.
	d := &Diagram{Shapes: []Shape{
		annotatedShape("a", 0, 0, 100, 60, &Annotation{Shape: AnnotationLasso, Members: []string{"b"}}),
		annotatedShape("b", 400, 0, 100, 60, nil),
		annotatedShape("tall", 200, -100, 100, 300, nil),
	}}
	loop := markOf(t, d, "a").Strokes[0]
	if !inLoop(loop, 250, 30) {
		t.Fatal("the loop bent round a shape that reaches right across it")
	}
	for _, p := range loop {
		if p.Y < -25 || p.Y > 85 {
			t.Fatalf("the loop leaves its hull at %v", p)
		}
	}
}

func TestMarksFindCenteredMarkdown(t *testing.T) {
	// Markdown sits in the middle of a shape that is larger than its text.
	s := annotatedShape("m", 0, 0, 400, 120, &Annotation{Shape: AnnotationHighlight})
	s.Type, s.Language = ShapeText, "markdown"
	s.Label, s.LabelWidth, s.LabelHeight = "some markdown", 100, 24
	d := &Diagram{Shapes: []Shape{s}}
	pass := markOf(t, d, "m").Strokes[0]
	if from, to := pass[0], pass[len(pass)-1]; from.X != 145 || to.X != 255 || math.Abs(from.Y-60) > 3 {
		t.Fatalf("highlight runs from %v to %v, want it over the text in the middle", from, to)
	}
	d.Shapes[0].Annotation = &Annotation{Shape: AnnotationUnderline}
	if _, y1, _, y2 := markOf(t, d, "m").Bounds(); y1 < 70 || y2 > 90 {
		t.Fatalf("underline spans y %v to %v, want it under the text in the middle", y1, y2)
	}
}

func TestReplacedNoteDoesNotCrowdItsSuccessor(t *testing.T) {
	now := &Annotation{Shape: AnnotationCircle, Label: "second", LabelWidth: 50, LabelHeight: 20}
	d := &Diagram{Shapes: []Shape{annotatedShape("a", 0, 0, 100, 60, now)}}
	alone := *markOf(t, d, "a").LabelBox
	// While the old note is erased, the new one is already where it will be.
	d.Shapes[0].LeavingAnnotation = &Annotation{Shape: AnnotationCircle, Label: "first", LabelWidth: 40, LabelHeight: 20}
	if got := *markOf(t, d, "a").LabelBox; got.TopLeft.X != alone.TopLeft.X || got.TopLeft.Y != alone.TopLeft.Y {
		t.Fatalf("the new note is at %v while the old one leaves, and at %v after", got.TopLeft, alone.TopLeft)
	}
}

func TestAnnotationPenIsOneColor(t *testing.T) {
	for _, paint := range []string{"url(https://example.com/paint.svg#p)", "linear-gradient(#f00, #00f)", "notacolor"} {
		for _, set := range []func(*Annotation){
			func(a *Annotation) { a.Stroke = paint },
			func(a *Annotation) { a.FontColor = paint },
		} {
			a := &Annotation{Shape: AnnotationCircle}
			set(a)
			d := &Diagram{Shapes: []Shape{annotatedShape("a", 0, 0, 100, 60, a)}}
			if err := ValidateRenderTarget(d); err == nil {
				t.Fatalf("%q passed as an annotation's paint", paint)
			}
		}
	}
	d := &Diagram{Shapes: []Shape{annotatedShape("a", 0, 0, 100, 60, &Annotation{Shape: AnnotationCircle, Stroke: "royalblue", FontColor: "#0A0F25"})}}
	if err := ValidateRenderTarget(d); err != nil {
		t.Fatal(err)
	}
}

func TestAnnotationMarksEnclosePaintedExtrusions(t *testing.T) {
	cases := []struct {
		name      string
		setup     func(*Shape)
		wantBox   geo.Box
		checkLoop []geo.Point // rendered ink points that closed marks must enclose
	}{
		{
			name:    "3d rectangle",
			setup:   func(s *Shape) { s.ThreeDee = true },
			wantBox: geo.Box{TopLeft: geo.NewPoint(100, 185), Width: 175, Height: 85},
			checkLoop: []geo.Point{
				{X: 100, Y: 200},
				{X: 115, Y: 185},
				{X: 275, Y: 185},
				{X: 275, Y: 255},
				{X: 260, Y: 270},
				{X: 100, Y: 270},
			},
		},
		{
			name:    "3d hexagon",
			setup:   func(s *Shape) { s.Type = ShapeHexagon; s.ThreeDee = true },
			wantBox: geo.Box{TopLeft: geo.NewPoint(100, 193), Width: 175, Height: 77},
			checkLoop: []geo.Point{
				{X: 140, Y: 200},
				{X: 155, Y: 193},
				{X: 235, Y: 193},
				{X: 275, Y: 228},
				{X: 235, Y: 263},
				{X: 100, Y: 235},
			},
		},
		{
			name:    "multiple rectangle",
			setup:   func(s *Shape) { s.Multiple = true },
			wantBox: geo.Box{TopLeft: geo.NewPoint(100, 190), Width: 170, Height: 80},
			checkLoop: []geo.Point{
				{X: 100, Y: 200},
				{X: 110, Y: 190},
				{X: 270, Y: 190},
				{X: 270, Y: 260},
				{X: 260, Y: 270},
				{X: 100, Y: 270},
			},
		},
		{
			name:    "multiple oval",
			setup:   func(s *Shape) { s.Type = ShapeOval; s.Width = 120; s.Height = 80; s.Multiple = true },
			wantBox: geo.Box{TopLeft: geo.NewPoint(100, 190), Width: 130, Height: 90},
			checkLoop: []geo.Point{
				{X: 170, Y: 190}, // top of back oval
				{X: 230, Y: 230}, // right of back oval
				{X: 160, Y: 280}, // bottom of front oval
				{X: 100, Y: 240}, // left of front oval
			},
		},
		{
			name:    "c4-person",
			setup:   func(s *Shape) { s.Type = ShapeC4Person; s.Width = 120; s.Height = 120 },
			wantBox: geo.Box{TopLeft: geo.NewPoint(100, 200), Width: 120, Height: 120},
			checkLoop: []geo.Point{
				{X: 160, Y: 200}, // top of head
				{X: 134, Y: 226}, // left of head
				{X: 186, Y: 226}, // right of head
				{X: 100, Y: 320}, // bottom-left of body
				{X: 220, Y: 320}, // bottom-right of body
			},
		},
		{
			name:    "multiple c4-person",
			setup:   func(s *Shape) { s.Type = ShapeC4Person; s.Width = 120; s.Height = 120; s.Multiple = true },
			wantBox: geo.Box{TopLeft: geo.NewPoint(100, 190), Width: 130, Height: 130},
			checkLoop: []geo.Point{
				{X: 170, Y: 190}, // top of back head
				{X: 230, Y: 310}, // bottom-right of back body
				{X: 160, Y: 200}, // top of front head
				{X: 100, Y: 320}, // bottom-left of front body
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantLeft := tc.wantBox.TopLeft.X
			wantTop := tc.wantBox.TopLeft.Y
			wantRight := wantLeft + tc.wantBox.Width
			wantBottom := wantTop + tc.wantBox.Height

			for _, markShape := range []string{AnnotationBox, AnnotationCircle, AnnotationCross, AnnotationLasso} {
				t.Run(markShape, func(t *testing.T) {
					s := annotatedShape("a", 100, 200, 160, 70, &Annotation{Shape: markShape})
					tc.setup(&s)
					if got := s.paintedBox(); got.TopLeft.X != wantLeft || got.TopLeft.Y != wantTop ||
						got.Width != tc.wantBox.Width || got.Height != tc.wantBox.Height {
						t.Fatalf("paintedBox = (%v,%v %vx%v), want (%v,%v %vx%v)",
							got.TopLeft.X, got.TopLeft.Y, got.Width, got.Height,
							wantLeft, wantTop, tc.wantBox.Width, tc.wantBox.Height)
					}

					d := &Diagram{Shapes: []Shape{s}}
					m := markOf(t, d, "a")
					x1, y1, x2, y2 := m.Bounds()
					if x1 >= wantLeft || y1 >= wantTop || x2 <= wantRight || y2 <= wantBottom {
						t.Fatalf("mark bounds (%v,%v)-(%v,%v) do not enclose painted extent (%v,%v)-(%v,%v)",
							x1, y1, x2, y2, wantLeft, wantTop, wantRight, wantBottom)
					}
					if markShape != AnnotationCross {
						loop := m.Strokes[0]
						for _, p := range tc.checkLoop {
							if !inLoop(loop, p.X, p.Y) {
								t.Fatalf("%s loop cuts through rendered point %v", markShape, p)
							}
						}
					}

					tl, br := d.BoundingBox()
					if float64(tl.X) > x1 || float64(tl.Y) > y1 || float64(br.X) < x2 || float64(br.Y) < y2 {
						t.Fatalf("BoundingBox (%v)-(%v) clips mark bounds (%v,%v)-(%v,%v)", tl, br, x1, y1, x2, y2)
					}
				})
			}

			// Top and right braces stand clear of the extruded faces.
			for _, side := range []string{"top-center", "center-right"} {
				t.Run("brace-"+side, func(t *testing.T) {
					s := annotatedShape("a", 100, 200, 160, 70, &Annotation{Shape: AnnotationBrace, Position: side, Label: "note", LabelWidth: 40, LabelHeight: 20})
					tc.setup(&s)
					d := &Diagram{Shapes: []Shape{s}}
					m := markOf(t, d, "a")
					x1, y1, x2, y2 := m.Bounds()
					if side == "top-center" && y2 >= wantTop {
						t.Fatalf("top brace bottom %v reaches into painted top %v", y2, wantTop)
					}
					if side == "center-right" && x1 <= wantRight {
						t.Fatalf("right brace left %v reaches into painted right %v", x1, wantRight)
					}
					if overlapArea(m.LabelBox, &tc.wantBox) > 0 {
						t.Fatalf("brace note %v overlaps painted shape %v", m.LabelBox, tc.wantBox)
					}
					tl, br := d.BoundingBox()
					if float64(tl.X) > x1 || float64(tl.Y) > y1 || float64(br.X) < x2 || float64(br.Y) < y2 {
						t.Fatalf("BoundingBox (%v)-(%v) clips brace (%v,%v)-(%v,%v)", tl, br, x1, y1, x2, y2)
					}
				})
			}

			// Arrows coming from top-right stop outside the extruded faces.
			t.Run("arrow", func(t *testing.T) {
				s := annotatedShape("a", 100, 200, 160, 70, &Annotation{Shape: AnnotationArrow, Label: "look", LabelWidth: 40, LabelHeight: 20})
				tc.setup(&s)
				d := &Diagram{Shapes: []Shape{s}}
				m := markOf(t, d, "a")
				shaft := m.Strokes[0]
				tip := shaft[len(shaft)-1]
				if tip.X >= wantLeft && tip.X <= wantRight && tip.Y >= wantTop && tip.Y <= wantBottom {
					t.Fatalf("arrow tip %v landed inside painted shape (%v,%v)-(%v,%v)", tip, wantLeft, wantTop, wantRight, wantBottom)
				}
				near := nearestOnBox(&tc.wantBox, tip)
				if d := math.Hypot(tip.X-near.X, tip.Y-near.Y); d < 2 || d > 10 {
					t.Fatalf("arrow tip %v is %v from painted shape, want 2..10", tip, d)
				}
				if overlapArea(m.LabelBox, &tc.wantBox) > 0 {
					t.Fatalf("arrow note %v overlaps painted shape", m.LabelBox)
				}
			})
		})
	}
}

func TestUnderlineAndHighlightOnExtrudedAndC4Shapes(t *testing.T) {
	// Labeled 3D shape: underline and highlight still track the front-face
	// label, while a highlight's note stays clear of the 3D extrusion.
	s3d := labelled(annotatedShape("a", 100, 200, 160, 70, &Annotation{Shape: AnnotationUnderline}), "API", 30, 21)
	s3d.ThreeDee = true
	d := &Diagram{Shapes: []Shape{s3d}}
	_, uy1, _, uy2 := markOf(t, d, "a").Bounds()
	// Front-face label is vertically centered in [200, 270] -> [224.5, 245.5].
	if uy1 < 245.5-2 || uy2 > 270 {
		t.Fatalf("3D labeled underline y=[%v,%v] did not sit under front-face label", uy1, uy2)
	}

	s3d.Annotation = &Annotation{Shape: AnnotationHighlight, Label: "note", LabelWidth: 40, LabelHeight: 20}
	d.Shapes[0] = s3d
	hm := markOf(t, d, "a")
	if from := hm.Strokes[0][0]; math.Abs(from.Y-235) > 3 {
		t.Fatalf("3D highlight started at y=%v, want over front-face label at y=235", from.Y)
	}
	painted3D := geo.NewBox(geo.NewPoint(100, 185), 175, 85)
	if overlapArea(hm.LabelBox, painted3D) > 0 {
		t.Fatalf("3D highlight note %v overlaps 3D extrusion %v", hm.LabelBox, painted3D)
	}

	// Unlabeled 3D shape: underline sits under the bottom edge and spans the
	// painted width.
	unlabeled3D := annotatedShape("u", 100, 200, 160, 70, &Annotation{Shape: AnnotationUnderline})
	unlabeled3D.ThreeDee = true
	ux1, uy1, ux2, _ := markOf(t, &Diagram{Shapes: []Shape{unlabeled3D}}, "u").Bounds()
	if uy1 <= 270 || ux1 > 100 || ux2 < 275 {
		t.Fatalf("unlabeled 3D underline (%v,%v)-(%v) did not sit under full 3D footprint", ux1, uy1, ux2)
	}

	// Labeled c4-person: underline and highlight track the label inside the body.
	c4 := labelled(annotatedShape("p", 100, 200, 120, 120, &Annotation{Shape: AnnotationUnderline}), "User", 40, 21)
	c4.Type = ShapeC4Person
	labelBox, ok := shapeLabelBox(&c4)
	if !ok {
		t.Fatal("c4-person had no resolved label box")
	}
	_, cy1, _, cy2 := markOf(t, &Diagram{Shapes: []Shape{c4}}, "p").Bounds()
	labelBottom := labelBox.TopLeft.Y + labelBox.Height
	if cy1 < labelBottom-2 || cy2 > 320 {
		t.Fatalf("c4-person underline y=[%v,%v] did not sit under body label ending at %v", cy1, cy2, labelBottom)
	}

	c4.Annotation = &Annotation{Shape: AnnotationHighlight, Label: "note", LabelWidth: 40, LabelHeight: 20}
	c4.Multiple = true
	c4h := markOf(t, &Diagram{Shapes: []Shape{c4}}, "p")
	labelMidY := labelBox.TopLeft.Y + labelBox.Height/2
	if from := c4h.Strokes[0][0]; math.Abs(from.Y-labelMidY) > 3 {
		t.Fatalf("c4-person highlight started at y=%v, want over body label at y=%v", from.Y, labelMidY)
	}
	if overlapArea(c4h.LabelBox, geo.NewBox(geo.NewPoint(100, 190), 130, 130)) > 0 {
		t.Fatalf("multiple c4-person highlight note %v overlaps stacked shape", c4h.LabelBox)
	}
}

func TestAnnotationsRespectExtrudedNeighborsAndPrecedence(t *testing.T) {
	// A note on shape "a" avoids a neighbor's 3D extrusion even when its base
	// rectangle sits clear of the candidate slot.
	a := annotatedShape("a", 200, 200, 100, 60, &Annotation{Shape: AnnotationBox, Label: "note", LabelWidth: 60, LabelHeight: 20})
	// Right of "a" is around x=316..376, y=220..240. Place a 3D neighbor whose
	// base top is y=245 (below the note) so only its 15px 3D top face (y=230..245)
	// collides with the center-right note slot.
	neighbor := annotatedShape("b", 320, 245, 100, 60, nil)
	neighbor.ThreeDee = true
	m := markOf(t, &Diagram{Shapes: []Shape{a, neighbor}}, "a")
	if overlapArea(m.LabelBox, neighbor.paintedBox()) > 0 {
		t.Fatalf("note %v overlapped neighbor's 3D extrusion %v", m.LabelBox, neighbor.paintedBox())
	}

	// A lasso holds a 3D member's extruded corners and stays clear of a
	// non-member multiple shape's back card.
	lassoMember := annotatedShape("b", 500, 0, 100, 60, nil)
	lassoMember.ThreeDee = true
	poking := annotatedShape("poking", 240, 66, 100, 100, nil)
	poking.Multiple = true
	lassoDiag := &Diagram{Shapes: []Shape{
		annotatedShape("a", 0, 0, 100, 60, &Annotation{Shape: AnnotationLasso, Members: []string{"b"}}),
		lassoMember,
		poking,
	}}
	loop := markOf(t, lassoDiag, "a").Strokes[0]
	if !inLoop(loop, 615, -15) {
		t.Fatal("lasso left out 3D member's top-right extruded corner")
	}
	if inLoop(loop, 350, 56) || inLoop(loop, 290, 58) {
		t.Fatal("lasso cut through poking multiple shape's back card")
	}

	// Non-extruded shape types ignore Multiple for annotation boxes; 3D takes
	// precedence over Multiple on rectangles; MotionOffset is preserved.
	text := annotatedShape("t", 10, 20, 80, 24, nil)
	text.Type, text.Multiple = ShapeText, true
	if got := text.paintedBox(); got.TopLeft.X != 10 || got.TopLeft.Y != 20 || got.Width != 80 || got.Height != 24 {
		t.Fatalf("text with Multiple got paintedBox %+v, want unchanged base box", got)
	}

	both := annotatedShape("both", 10, 20, 100, 60, nil)
	both.ThreeDee, both.Multiple = true, true
	both.MotionOffset = geo.NewPoint(0.25, -0.5)
	if got := both.paintedBox(); got.TopLeft.X != 10.25 || got.TopLeft.Y != 4.5 || got.Width != 115 || got.Height != 75 {
		t.Fatalf("3D+Multiple moving rect got paintedBox (%v,%v %vx%v), want (10.25,4.5 115x75)",
			got.TopLeft.X, got.TopLeft.Y, got.Width, got.Height)
	}
}
