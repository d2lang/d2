package d2target

import (
	"math"
	"net/url"
	"strings"
	"testing"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestOutsideConnectionLabelClearsTravelingIcon(t *testing.T) {
	for _, tc := range []struct {
		name  string
		route geo.Route
		pos   label.Position
		curve bool
	}{
		{"horizontal", geo.Route{{X: 0, Y: 0}, {X: 180, Y: 0}}, label.OutsideTopCenter, false},
		{"vertical", geo.Route{{X: 0, Y: 0}, {X: 0, Y: 180}}, label.OutsideBottomCenter, false},
		{"diagonal", geo.Route{{X: 0, Y: 0}, {X: 180, Y: 135}}, label.UnlockedTop, false},
		{"reverse diagonal", geo.Route{{X: 180, Y: 135}, {X: 0, Y: 0}}, label.UnlockedBottom, false},
		{"study elbow", geo.Route{{X: 403, Y: 188}, {X: 403, Y: 233}, {X: 548, Y: 233}}, label.UnlockedTop, false},
		{"cubic", geo.Route{{X: 0, Y: 100}, {X: 30, Y: 60}, {X: 180, Y: 110}, {X: 210, Y: 30}}, label.UnlockedBottom, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := BaseConnection()
			c.Route, c.IsCurve = tc.route, tc.curve
			c.LabelPosition, c.LabelPercentage = tc.pos.String(), .5
			c.LabelWidth, c.LabelHeight = 76, 22
			static := c.GetLabelTopLeft()
			c.IconAnimation = &ConnectionIconAnimation{}
			dot := c.GetLabelTopLeft()
			path := c.IconMotionPath(2, 2)
			for _, shape := range []string{ShapeCircle, ShapeSquare, ConnectionIconTriangle, ShapeDiamond, ""} {
				c.IconShape = shape
				if shape == "" {
					c.Icon = &url.URL{Path: "art.svg"}
				}
				topLeft := c.GetLabelTopLeft()
				if shape == "" && (dot.Equals(topLeft) || static.Equals(topLeft)) {
					t.Fatalf("artwork, dot and ordinary caption should reserve different footprints: %v %v %v", topLeft, dot, static)
				}
				// Match both renderers' rounded text mask, including its side padding.
				left, top := math.Round(topLeft.X)-2, math.Round(topLeft.Y)
				right, bottom := left+float64(c.LabelWidth)+4, top+float64(c.LabelHeight)
				for distance := 0.; distance <= path.Length(); distance += .2 {
					p := path.PointAt(distance)
					dx := max(left-p.X, p.X-right, 0.)
					dy := max(top-p.Y, p.Y-bottom, 0.)
					gap := math.Hypot(dx, dy)
					if shape != ShapeCircle {
						gap = max(dx, dy)
					}
					if gap < float64(c.IconSize())/2+3 {
						t.Fatalf("icon %q overlaps the caption clearance at %v (distance %g, mask %.1f %.1f %.1f %.1f)", shape, p, gap, left, top, right, bottom)
					}
				}
				if shape == "" && tc.name == "study elbow" && (topLeft.Y < 180 || topLeft.X > 440) {
					t.Fatalf("the caption should slide just beyond the elbow, got %v", topLeft)
				}
			}
			c.IconAnimation = &ConnectionIconAnimation{Rate: new(0.)}
			if stopped := c.GetLabelTopLeft(); stopped.Equals(dot) {
				t.Fatal("stopping departures discarded the artwork's clearance")
			}
		})
	}
}

func TestConnectionLabelRetainsInlineStaticAndAnchoredPositions(t *testing.T) {
	c := BaseConnection()
	c.Route = geo.Route{{X: 0, Y: 0}, {X: 200, Y: 0}}
	c.Label, c.LabelWidth, c.LabelHeight = "caption", 80, 20
	c.LabelPosition = label.UnlockedTop.String()
	c.LabelPercentage = .5
	want := c.GetLabelTopLeft()
	for _, shape := range ConnectionIconShapes {
		c.IconShape = shape
		icon := c.GetIconPosition()
		size := float64(c.IconSize())
		wantIcon := geo.NewPoint(want.X-CONNECTION_ICON_LABEL_GAP-size, want.Y+(float64(c.LabelHeight)-size)/2)
		if !want.Equals(c.GetLabelTopLeft()) || icon == nil || !icon.Equals(wantIcon) {
			t.Fatalf("static %s at %v should sit beside the caption at %v", shape, icon, want)
		}
	}
	c.IconShape = ""
	c.Icon = &url.URL{Path: "art.svg"}
	if got := c.GetLabelTopLeft(); !got.Equals(want) {
		t.Fatalf("static artwork moved the caption, got %v, want %v", got, want)
	}
	c.LabelPosition = label.InsideMiddleCenter.String()
	want = c.GetLabelTopLeft()
	c.IconAnimation = &ConnectionIconAnimation{}
	if got := c.GetLabelTopLeft(); !got.Equals(want) {
		t.Fatalf("moving artwork moved an inline caption, got %v, want %v", got, want)
	}
	c.LabelPosition = label.UnlockedTop.String()
	c.MotionLabel = &MotionLabel{Point: Point{X: 3, Y: 7}}
	if got := c.GetLabelTopLeft(); *got != (geo.Point{X: 3, Y: 7}) {
		t.Fatalf("moved an already positioned sampled caption: %v", got)
	}
}

func TestConnectionIconReservationContainsArtwork(t *testing.T) {
	for _, tc := range []struct {
		shape string
		size  int
	}{
		{ShapeSquare, 10}, {ConnectionIconTriangle, 16}, {ShapeDiamond, 16},
	} {
		c := BaseConnection()
		c.IconShape = tc.shape
		center := geo.Point{X: 35, Y: 47}
		for _, animation := range []*ConnectionIconAnimation{nil, {DurationMS: 200}} {
			c.IconAnimation = animation
			if size := c.IconSize(); size != tc.size {
				t.Fatalf("%s reserved %d units, want %d", tc.shape, size, tc.size)
			}
			if footprint := c.MovingIconFootprint(); animation != nil && footprint.size() != tc.size {
				t.Fatalf("%s reserved %d units for a moving caption, want %d", tc.shape, footprint.size(), tc.size)
			}
			for _, vertex := range c.IconPolygon(center) {
				if max(math.Abs(vertex.X-center.X), math.Abs(vertex.Y-center.Y)) > float64(tc.size)/2 {
					t.Fatalf("%s vertex %v exceeds its %d-unit reservation at %v", tc.shape, vertex, tc.size, center)
				}
			}
		}
	}
}

func TestOutsideCaptionClearsPaintedEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name                string
		route               geo.Route
		pos                 label.Position
		width, height       int
		stroke, shapeStroke float64
		fraction            float64
		curve               bool
	}{
		// The arrow's 30px inset extends beyond the last 19px leg.
		{"short TALA elbow", geo.Route{{X: 129, Y: 278}, {X: 202, Y: 278}, {X: 202, Y: 259}}, label.OutsideBottomCenter, 47, 21, 15, 15, 0, false},
		// Moving the endpoint also changes the interior of a cubic.
		{"cubic", geo.Route{{X: 0, Y: 0}, {X: 50.5, Y: 75.5}, {X: 119, Y: 1}, {X: 182.5, Y: 55.5}}, label.UnlockedTop, 58, 25, 13, 8, .2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := NewDiagram()
			d.Shapes = []Shape{{ID: "src", StrokeWidth: tc.shapeStroke}, {ID: "dst", StrokeWidth: tc.shapeStroke}}
			c := BaseConnection()
			c.Src, c.Dst, c.DstArrow = "src", "dst", DefaultArrowhead
			c.Route, c.IsCurve, c.StrokeWidth = tc.route, tc.curve, tc.stroke
			c.Label, c.LabelWidth, c.LabelHeight = "Data in", tc.width, tc.height
			c.LabelPosition, c.LabelPercentage = tc.pos.String(), tc.fraction
			c.Icon, c.IconAnimation = &url.URL{Path: "icon.svg"}, &ConnectionIconAnimation{}
			d.Connections = []Connection{*c}
			resolved := d.WithIconLabelInsets()
			if d.Connections[0].IconLabelInsets != ([2]float64{}) {
				t.Fatal("resolving geometry mutated the input board")
			}
			topLeft := resolved.Connections[0].GetLabelTopLeft()
			x, y := math.Round(topLeft.X)-2, math.Round(topLeft.Y)
			path := c.IconMotionPath(tc.shapeStroke, tc.shapeStroke)
			for distance := 0.; distance <= path.Length(); distance += 0.25 {
				pt := path.PointAt(distance)
				dx := max(0., x-pt.X, pt.X-(x+float64(tc.width)+4))
				dy := max(0., y-pt.Y, pt.Y-(y+float64(tc.height)))
				if gap := max(dx, dy) - float64(c.IconSize())/2; gap < 3 {
					t.Fatalf("moving image at %v clears the caption by only %.2f", pt, gap)
				}
			}
		})
	}
}

func TestSlantedCaptionAnchors(t *testing.T) {
	c := BaseConnection()
	c.SequenceRole, c.Label = "message", "request"
	for _, route := range []geo.Route{
		{{X: 40, Y: 30}, {X: 360, Y: 90}},
		{{X: 360, Y: 30}, {X: 40, Y: 90}},
	} {
		c.Route = route
		for _, tc := range []struct {
			pos      label.Position
			fraction float64
		}{
			{label.OutsideTopLeft, label.LEFT_LABEL_POSITION},
			{label.OutsideBottomCenter, label.CENTER_LABEL_POSITION},
			{label.OutsideTopRight, label.RIGHT_LABEL_POSITION},
			{label.UnlockedBottom, .39},
		} {
			p := c.MovingIconFootprint().LabelTopLeft(c, tc.pos, .39, 64, 18, nil)
			want := route[0].X + tc.fraction*(route[1].X-route[0].X)
			if p == nil || math.Abs(p.X+32-want) > 1e-9 {
				t.Fatalf("%s at %v, want caption center x=%v", tc.pos, p, want)
			}
		}
		if p := c.MovingIconFootprint().LabelTopLeft(c, label.InsideTopLeft, .5, 64, 18, nil); p != nil {
			t.Fatalf("a shape-only position produced a route label at %v", p)
		}
	}
}

func TestLabeledConnectionIconGeometryAndCorpus(t *testing.T) {
	for _, tc := range []struct {
		shape string
		size  int
	}{
		{ShapeCircle, 24},
		{ShapeSquare, 24},
		{ConnectionIconTriangle, 32},
		{ShapeDiamond, 32},
	} {
		c := BaseConnection()
		c.IconShape = tc.shape
		c.IconLabel = "88"
		if got := c.IconSize(); got != tc.size {
			t.Fatalf("labeled %s size = %d, want %d", tc.shape, got, tc.size)
		}
		if c.IconBadgeStrokeWidth() != 1.5 {
			t.Fatalf("labeled %s stroke width = %g, want 1.5", tc.shape, c.IconBadgeStrokeWidth())
		}
		center := geo.Point{X: 40, Y: 50}
		for _, v := range c.IconPolygon(center) {
			if max(math.Abs(v.X-center.X), math.Abs(v.Y-center.Y)) > float64(tc.size)/2 {
				t.Fatalf("labeled %s vertex %v exceeds %d-unit box around %v", tc.shape, v, tc.size, center)
			}
		}
	}
	d := NewDiagram()
	c := *BaseConnection()
	c.IconLabel = "W"
	d.Connections = []Connection{c}
	if corpus := d.GetCorpus(); !strings.Contains(corpus, "W") {
		t.Fatalf("diagram corpus %q missing icon label W", corpus)
	}
}
