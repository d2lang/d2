package d2scenebuild

import (
	"context"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
)

func TestBuildAnimatedConnectionDashTimingAndDirection(t *testing.T) {
	for _, test := range []struct {
		name       string
		srcArrow   d2target.Arrowhead
		dstArrow   d2target.Arrowhead
		wantIDs    []string
		wantStartX float64
		wantEndX   float64
		baseSign   float64
	}{
		{
			name:       "neither arrow splits in two directions",
			srcArrow:   d2target.NoArrowhead,
			dstArrow:   d2target.NoArrowhead,
			wantIDs:    []string{"a-b:path:reverse", "a-b:path:forward"},
			wantStartX: 22, wantEndX: 78, baseSign: -1,
		},
		{
			name:     "both arrows split in two directions",
			srcArrow: d2target.TriangleArrowhead, dstArrow: d2target.TriangleArrowhead,
			wantIDs:    []string{"a-b:path:reverse", "a-b:src-arrowhead", "a-b:path:forward", "a-b:dst-arrowhead"},
			wantStartX: 24, wantEndX: 76, baseSign: -1,
		},
		{
			name:       "source arrow reverses the single path offset",
			srcArrow:   d2target.TriangleArrowhead,
			dstArrow:   d2target.NoArrowhead,
			wantIDs:    []string{"a-b:path", "a-b:src-arrowhead"},
			wantStartX: 24, wantEndX: 78, baseSign: 1,
		},
		{
			name:       "destination arrow keeps the single path offset forward",
			srcArrow:   d2target.NoArrowhead,
			dstArrow:   d2target.TriangleArrowhead,
			wantIDs:    []string{"a-b:path", "a-b:dst-arrowhead"},
			wantStartX: 22, wantEndX: 76, baseSign: -1,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			diagram := validDiagram()
			connection := &diagram.Connections[0]
			connection.Animated = true
			connection.SrcArrow = test.srcArrow
			connection.DstArrow = test.dstArrow
			document := buildAnimatedConnectionDocument(t, diagram)
			group := findSceneNode(t, document.Root, connection.ID)
			assertChildIDs(t, group, test.wantIDs)

			dashSize, gapSize := svg.GetStrokeDashAttributes(connection.StrokeWidth, 5)
			baseOffset := test.baseSign * 10 * (dashSize + gapSize)
			duration := time.Duration(gapSize * .5 * float64(time.Second))
			split := (connection.SrcArrow == d2target.NoArrowhead) == (connection.DstArrow == d2target.NoArrowhead)
			var pathNodes []*d2scene.Node
			if split {
				pathNodes = []*d2scene.Node{
					findSceneNode(t, group, connection.ID+":path:reverse"),
					findSceneNode(t, group, connection.ID+":path:forward"),
				}
			} else {
				pathNodes = []*d2scene.Node{findSceneNode(t, group, connection.ID+":path")}
			}
			for i, pathNode := range pathNodes {
				path := pathNode.Primitive.(d2scene.Path)
				if path.Stroke == nil || !reflect.DeepEqual(path.Stroke.Dashes, []float64{dashSize, gapSize}) {
					t.Fatalf("path %d dashes = %+v, want [%v %v]", i, path.Stroke, dashSize, gapSize)
				}
				if path.Stroke.DashOffset != baseOffset {
					t.Errorf("path %d base offset = %v, want %v", i, path.Stroke.DashOffset, baseOffset)
				}
				if len(pathNode.Animations) != 1 {
					t.Fatalf("path %d animations = %d, want one", i, len(pathNode.Animations))
				}
				track := pathNode.Animations[0]
				if track.Property != d2scene.AnimateStrokeDashOffset || track.Delay != 0 || track.Duration != duration || !track.Repeat {
					t.Errorf("path %d track = %+v, want repeating dash offset with duration %s", i, track, duration)
				}
			}

			if split {
				reverse := pathNodes[0].Primitive.(d2scene.Path)
				forward := pathNodes[1].Primitive.(d2scene.Path)
				wantReverse := []d2scene.PathCommand{
					d2scene.MoveTo(test.wantStartX, 10), d2scene.LineTo(50, 10),
				}
				wantForward := []d2scene.PathCommand{
					d2scene.MoveTo(50, 10), d2scene.LineTo(test.wantEndX, 10),
				}
				if !reflect.DeepEqual(reverse.Commands, wantReverse) || !reflect.DeepEqual(forward.Commands, wantForward) {
					t.Fatalf("split line geometry = %+v / %+v, want %+v / %+v", reverse.Commands, forward.Commands, wantReverse, wantForward)
				}
				assertAnimatedConnectionSamples(t, pathNodes[0].Animations[0], baseOffset, 0)
				assertAnimatedConnectionSamples(t, pathNodes[1].Animations[0], 0, baseOffset)
			} else {
				path := pathNodes[0].Primitive.(d2scene.Path)
				want := []d2scene.PathCommand{
					d2scene.MoveTo(test.wantStartX, 10), d2scene.LineTo(test.wantEndX, 10),
				}
				if !reflect.DeepEqual(path.Commands, want) {
					t.Fatalf("single animated line geometry = %+v, want %+v", path.Commands, want)
				}
				assertAnimatedConnectionSamples(t, pathNodes[0].Animations[0], 0, baseOffset)
			}
		})
	}
}

func TestBuildAnimatedCrowsFootStopsBeforeArrowhead(t *testing.T) {
	diagram := validDiagram()
	connection := &diagram.Connections[0]
	connection.Animated = true
	connection.DstArrow = d2target.CfMany
	document := buildAnimatedConnectionDocument(t, diagram)
	group := findSceneNode(t, document.Root, connection.ID)

	dashNode := findSceneNode(t, group, connection.ID+":path")
	dash := dashNode.Primitive.(d2scene.Path)
	stubNode := findSceneNode(t, group, connection.ID+":dst-shaft")
	stub := stubNode.Primitive.(d2scene.Path)
	if len(dash.Stroke.Dashes) != 2 || len(dashNode.Animations) != 1 {
		t.Fatalf("animated shaft dashes = %v animations = %d", dash.Stroke.Dashes, len(dashNode.Animations))
	}
	if len(stub.Stroke.Dashes) != 0 || stub.Stroke.DashOffset != 0 || len(stubNode.Animations) != 0 {
		t.Fatalf("crow's foot shaft is still dashed: %+v animations=%d", stub.Stroke, len(stubNode.Animations))
	}

	cover := connection.DstArrow.CrowsFootCover(connection.StrokeWidth)
	shapes := map[string]d2target.Shape{"a": diagram.Shapes[0], "b": diagram.Shapes[1]}
	_, dstAdj := connection.ArrowheadAdjustments(shapes)
	endX := connection.Route[1].X + dstAdj.X
	dashEnd := dash.Commands[len(dash.Commands)-1].P1.X
	if math.Abs(dashEnd-(endX-cover)) > 0.05 {
		t.Fatalf("animated shaft ends at %v, want %v", dashEnd, endX-cover)
	}
	if math.Abs(stub.Commands[0].P1.X-dashEnd) > 0.05 || math.Abs(stub.Commands[len(stub.Commands)-1].P1.X-endX) > 0.05 {
		t.Fatalf("solid shaft = %v -> %v, want %v -> %v", stub.Commands[0].P1.X, stub.Commands[len(stub.Commands)-1].P1.X, dashEnd, endX)
	}

	// The arrowhead stays on the shape border. A horizontal target marker's
	// origin is one marker-box width behind that border, plus the 1.5 stroke refX.
	head := findSceneNode(t, group, connection.ID+":dst-arrowhead")
	width, _ := connection.DstArrow.Dimensions(connection.StrokeWidth)
	wantOrigin := endX - width + 1.5*connection.StrokeWidth
	if math.Abs(head.Transform.E-wantOrigin) > 0.05 {
		t.Fatalf("arrowhead origin x = %v, want %v (endpoint %v)", head.Transform.E, wantOrigin, endX)
	}
}

func TestBuildSketchAnimatedCrowsFootStopsOutsideRearBar(t *testing.T) {
	for _, arrow := range []d2target.Arrowhead{
		d2target.CfOne, d2target.CfMany, d2target.CfOneRequired, d2target.CfManyRequired,
	} {
		t.Run(string(arrow), func(t *testing.T) {
			diagram := validDiagram()
			connection := &diagram.Connections[0]
			connection.Animated = true
			connection.StrokeWidth = 2
			connection.DstArrow = arrow
			pad := int64(0)
			document, err := Build(context.Background(), diagram, Options{
				Pad:    &pad,
				Sketch: true,
				SketchBudget: SketchBudget{
					MaxOperationSets: 100_000,
					MaxOperations:    1_000_000,
					MaxPathCommands:  1_000_000,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			group := findSceneNode(t, document.Root, connection.ID)
			dash := findSceneNode(t, group, connection.ID+":path").Primitive.(d2scene.Path)
			head := findSceneNode(t, group, connection.ID+":dst-arrowhead")
			rear := arrowheadRearX(head)
			dashEnd := commandEnd(dash.Commands[len(dash.Commands)-1]).X
			outside := rear - connection.StrokeWidth
			if dashEnd > outside+0.05 {
				t.Fatalf("dash ends at x=%v, rear centerline x=%v; want the endpoint at or before %v", dashEnd, rear, outside)
			}
		})
	}
}

func arrowheadRearX(node *d2scene.Node) float64 {
	rear := math.Inf(1)
	var walk func(*d2scene.Node, d2scene.Matrix)
	walk = func(n *d2scene.Node, parent d2scene.Matrix) {
		here := parent.Mul(n.Transform)
		if path, ok := n.Primitive.(d2scene.Path); ok {
			for _, cmd := range path.Commands {
				for _, p := range commandPoints(cmd) {
					if x := here.Point(p).X; x < rear {
						rear = x
					}
				}
			}
		}
		for _, child := range n.Children {
			walk(child, here)
		}
	}
	walk(node, d2scene.Identity())
	return rear
}

func commandPoints(cmd d2scene.PathCommand) []d2scene.Point {
	switch cmd.Kind {
	case d2scene.MoveCommand, d2scene.LineCommand:
		return []d2scene.Point{cmd.P1}
	case d2scene.QuadraticCommand:
		return []d2scene.Point{cmd.P1, cmd.P2}
	case d2scene.CubicCommand:
		return []d2scene.Point{cmd.P1, cmd.P2, cmd.P3}
	default:
		return nil
	}
}

func commandEnd(cmd d2scene.PathCommand) d2scene.Point {
	switch cmd.Kind {
	case d2scene.CubicCommand:
		return cmd.P3
	case d2scene.QuadraticCommand:
		return cmd.P2
	default:
		return cmd.P1
	}
}

func TestBuildAnimatedCrowsFootAtBothEnds(t *testing.T) {
	diagram := validDiagram()
	connection := &diagram.Connections[0]
	connection.Animated = true
	connection.SrcArrow = d2target.CfOneRequired
	connection.DstArrow = d2target.CfMany
	document := buildAnimatedConnectionDocument(t, diagram)
	group := findSceneNode(t, document.Root, connection.ID)
	assertChildIDs(t, group, []string{connection.ID + ":hollow-arrowheads"})
	group = findSceneNode(t, group, connection.ID+":hollow-arrowheads")
	if group.Mask == nil {
		t.Fatal("animated crow's foot is missing its own mask")
	}
	assertChildIDs(t, group, []string{
		connection.ID + ":path:reverse",
		connection.ID + ":src-shaft",
		connection.ID + ":src-arrowhead",
		connection.ID + ":path:forward",
		connection.ID + ":dst-shaft",
		connection.ID + ":dst-arrowhead",
	})
	for _, id := range []string{connection.ID + ":src-shaft", connection.ID + ":dst-shaft"} {
		node := findSceneNode(t, group, id)
		stroke := node.Primitive.(d2scene.Path).Stroke
		if len(stroke.Dashes) != 0 || len(node.Animations) != 0 {
			t.Fatalf("%s is animated: dashes=%v animations=%d", id, stroke.Dashes, len(node.Animations))
		}
	}
}

func TestBuildAnimatedConnectionPreservesExplicitDash(t *testing.T) {
	diagram := validDiagram()
	connection := &diagram.Connections[0]
	connection.Animated = true
	connection.SrcArrow = d2target.TriangleArrowhead
	connection.StrokeDash = 3.25
	document := buildAnimatedConnectionDocument(t, diagram)
	pathNode := findSceneNode(t, document.Root, "a-b:path")
	path := pathNode.Primitive.(d2scene.Path)
	dashSize, gapSize := svg.GetStrokeDashAttributes(2, 3.25)
	if !reflect.DeepEqual(path.Stroke.Dashes, []float64{dashSize, gapSize}) {
		t.Fatalf("explicit animated dashes = %v, want [%v %v]", path.Stroke.Dashes, dashSize, gapSize)
	}
	wantOffset := 10 * (dashSize + gapSize)
	if path.Stroke.DashOffset != wantOffset || pathNode.Animations[0].Keyframes[1].Value.Number != wantOffset {
		t.Fatalf("explicit animated offset = %v / %+v, want %v", path.Stroke.DashOffset, pathNode.Animations[0], wantOffset)
	}
}

func TestBuildAnimatedConnectionCubicSplit(t *testing.T) {
	diagram := validDiagram()
	for i := range diagram.Shapes {
		diagram.Shapes[i].StrokeWidth = 0
	}
	connection := &diagram.Connections[0]
	connection.Animated = true
	connection.IsCurve = true
	connection.Route = []*geo.Point{
		{X: 0, Y: -1}, {X: 0, Y: 100}, {X: 100, Y: 100}, {X: 100, Y: -1},
	}
	document := buildAnimatedConnectionDocument(t, diagram)
	group := findSceneNode(t, document.Root, connection.ID)

	svgFirst, svgSecond, err := svg.SplitPath("M 0.000000 0.000000 C 0.000000 100.000000 100.000000 100.000000 100.000000 0.000000", .5)
	if err != nil {
		t.Fatal(err)
	}
	if svgFirst != "M 0.000000 0.000000 C 0.000000 50.000000 25.000000 75.000000 50.000000 75.000000 " ||
		svgSecond != "M 50.000000 75.000000 C 75.000000 75.000000 100.000000 50.000000 100.000000 0.000000 " {
		t.Fatalf("cubic SplitPath result = %q / %q", svgFirst, svgSecond)
	}
	wantReverse := []d2scene.PathCommand{
		d2scene.MoveTo(0, 0), d2scene.CubicTo(0, 50, 25, 75, 50, 75),
	}
	wantForward := []d2scene.PathCommand{
		d2scene.MoveTo(50, 75), d2scene.CubicTo(75, 75, 100, 50, 100, 0),
	}
	assertAnimatedConnectionGeometry(t, group, wantReverse, wantForward)
}

func TestBuildAnimatedConnectionSmoothSplit(t *testing.T) {
	diagram := validDiagram()
	for i := range diagram.Shapes {
		diagram.Shapes[i].StrokeWidth = 0
	}
	connection := &diagram.Connections[0]
	connection.Animated = true
	connection.Route = []*geo.Point{{X: -1, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 101}}
	document := buildAnimatedConnectionDocument(t, diagram)
	group := findSceneNode(t, document.Root, connection.ID)

	svgFirst, svgSecond, err := svg.SplitPath("M 0.000000 0.000000 L 90.000000 0.000000 S 100.000000 0.000000 100.000000 10.000000 L 100.000000 100.000000", .5)
	if err != nil {
		t.Fatal(err)
	}
	if svgFirst != "M 0.000000 0.000000 L 90.000000 0.000000 S 100.000000 0.000000 100.000000 10.000000 " ||
		svgSecond != "M 100.000000 10.000000 L 100.000000 100.000000 " {
		t.Fatalf("smooth SplitPath result = %q / %q", svgFirst, svgSecond)
	}
	// The smooth-curve transition remains wholly in the reverse path. Treating
	// the typed cubic as a C command would incorrectly bisect it.
	wantReverse := []d2scene.PathCommand{
		d2scene.MoveTo(0, 0),
		d2scene.LineTo(90, 0),
		d2scene.CubicTo(90, 0, 100, 0, 100, 10),
	}
	wantForward := []d2scene.PathCommand{
		d2scene.MoveTo(100, 10), d2scene.LineTo(100, 100),
	}
	assertAnimatedConnectionGeometry(t, group, wantReverse, wantForward)
}

func TestBuildAnimatedConnectionPreservesMaskMarkersAndLabelOrder(t *testing.T) {
	diagram := validDiagram()
	connection := &diagram.Connections[0]
	connection.Animated = true
	connection.SrcArrow = d2target.TriangleArrowhead
	connection.DstArrow = d2target.TriangleArrowhead
	connection.Text = d2target.Text{
		Label: "edge", FontSize: 16, FontFamily: "default", LabelWidth: 32, LabelHeight: 18,
	}
	connection.Fill = "#eeeeee"
	connection.LabelPosition = "INSIDE_MIDDLE_CENTER"
	document := buildAnimatedConnectionDocument(t, diagram)
	group := findSceneNode(t, document.Root, connection.ID)
	if len(group.Children) < 2 || group.Children[0].ID != "a-b:geometry" || group.Children[1].ID != "a-b:label-fill" {
		t.Fatalf("animated connection group order = %+v", group.Children)
	}
	geometry := group.Children[0]
	if geometry.Mask == nil || geometry.Mask.Type != d2scene.MaskLuminance {
		t.Fatalf("animated connection geometry lost label mask: %+v", geometry.Mask)
	}
	assertChildIDs(t, geometry, []string{
		"a-b:path:reverse", "a-b:src-arrowhead", "a-b:path:forward", "a-b:dst-arrowhead",
	})
}

func TestBuildAnimatedConnectionRejectsUnrepresentableWork(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*d2target.Connection)
		want   string
	}{
		{
			name:   "implicit dash is non-finite for stroke width",
			mutate: func(connection *d2target.Connection) { connection.StrokeWidth = 18 },
			want:   "strokeDash",
		},
		{
			name:   "duration rounds below one nanosecond",
			mutate: func(connection *d2target.Connection) { connection.StrokeDash = 1e-20 },
			want:   "animation duration",
		},
		{
			name: "symmetric route has zero painted length",
			mutate: func(connection *d2target.Connection) {
				connection.Route[1] = connection.Route[0].Copy()
			},
			want: "zero painted length",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			diagram := validDiagram()
			connection := &diagram.Connections[0]
			connection.Animated = true
			test.mutate(connection)
			_, err := Build(context.Background(), diagram, Options{})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Build() error = %v, want %q", err, test.want)
			}
		})
	}
}

func buildAnimatedConnectionDocument(t *testing.T, diagram *d2target.Diagram) *d2scene.Document {
	t.Helper()
	pad := int64(0)
	document, err := Build(context.Background(), diagram, Options{Pad: &pad})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	return document
}

func assertAnimatedConnectionSamples(t *testing.T, track d2scene.Track, start, end float64) {
	t.Helper()
	if track.Property != d2scene.AnimateStrokeDashOffset || track.Delay != 0 || track.Duration <= 0 || !track.Repeat {
		t.Fatalf("animated connection track = %+v", track)
	}
	if len(track.Keyframes) != 2 || track.Keyframes[0].Offset != 0 || track.Keyframes[1].Offset != 1 ||
		track.Keyframes[0].Easing.Kind != d2scene.EaseLinear || track.Keyframes[1].Easing.Kind != d2scene.EaseLinear ||
		track.Keyframes[0].Value.Kind != d2scene.NumberAnimationValue || track.Keyframes[1].Value.Kind != d2scene.NumberAnimationValue ||
		math.Abs(track.Keyframes[0].Value.Number-start) > 1e-12 || math.Abs(track.Keyframes[1].Value.Number-end) > 1e-12 {
		t.Fatalf("animated connection keyframes = %+v, want %v to %v", track.Keyframes, start, end)
	}
}

func assertAnimatedConnectionGeometry(t *testing.T, group *d2scene.Node, wantReverse, wantForward []d2scene.PathCommand) {
	t.Helper()
	if len(group.Children) < 2 {
		t.Fatalf("animated connection children = %d, want at least two paths", len(group.Children))
	}
	reverse := group.Children[0].Primitive.(d2scene.Path)
	forward := group.Children[1].Primitive.(d2scene.Path)
	if !reflect.DeepEqual(reverse.Commands, wantReverse) || !reflect.DeepEqual(forward.Commands, wantForward) {
		t.Fatalf("animated split geometry = %+v / %+v, want %+v / %+v", reverse.Commands, forward.Commands, wantReverse, wantForward)
	}
}
