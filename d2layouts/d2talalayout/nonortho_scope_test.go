package d2talalayout

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// layout: hierarchical {orthogonal: false} curves only the connections of the
// scope it is written on. Where the ordinary layout runs, it otherwise lays
// the drawing out as plain layout: hierarchical does.

func scopeDrawing(t *testing.T, src string) (map[string]d2target.Shape, []d2target.Connection) {
	t.Helper()
	d, _ := compileAuditDiagram(t, src)
	shapes := make(map[string]d2target.Shape, len(d.Shapes))
	for _, s := range d.Shapes {
		shapes[s.ID] = s
	}
	return shapes, d.Connections
}

// connectionScope returns the lowest container holding both ends of c, or ""
// for the diagram.
func connectionScope(c d2target.Connection) string {
	a, b := strings.Split(c.Src, "."), strings.Split(c.Dst, ".")
	n := 0
	for n < len(a)-1 && n < len(b)-1 && a[n] == b[n] {
		n++
	}
	return strings.Join(a[:n], ".")
}

// sampleCubics returns steps points along each cubic of route, a curved
// connection's route, and its first point.
func sampleCubics(route []*geo.Point, steps int) []geo.Point {
	if len(route) == 0 || (len(route)-1)%3 != 0 {
		return nil
	}
	out := []geo.Point{*route[0]}
	for i := 0; i+3 < len(route); i += 3 {
		p0, p1, p2, p3 := route[i], route[i+1], route[i+2], route[i+3]
		for k := 1; k <= steps; k++ {
			u := float64(k) / float64(steps)
			v := 1 - u
			out = append(out, geo.Point{
				X: v*v*v*p0.X + 3*v*v*u*p1.X + 3*v*u*u*p2.X + u*u*u*p3.X,
				Y: v*v*v*p0.Y + 3*v*v*u*p1.Y + 3*v*u*u*p2.Y + u*u*u*p3.Y,
			})
		}
	}
	return out
}

func requireSameShapes(t *testing.T, got, want map[string]d2target.Shape) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d shapes, want %d", len(got), len(want))
	}
	for id, w := range want {
		g := got[id]
		if g.Pos != w.Pos || g.Width != w.Width || g.Height != w.Height {
			t.Errorf("%s at %v %dx%d, want %v %dx%d as drawn with plain layout: hierarchical", id, g.Pos, g.Width, g.Height, w.Pos, w.Width, w.Height)
		}
	}
}

// requireCurvedIn fails unless exactly the connections owned by the given
// scopes are curved.
func requireCurvedIn(t *testing.T, conns []d2target.Connection, scopes ...string) {
	t.Helper()
	for _, c := range conns {
		want := false
		for _, s := range scopes {
			want = want || connectionScope(c) == s
		}
		if c.IsCurve != want {
			t.Errorf("%s curved %v, want %v (it belongs to %q)", c.ID, c.IsCurve, want, connectionScope(c))
		}
	}
}

func TestNonOrthogonalDiagramKeepsPlainContainers(t *testing.T) {
	const body = `client -> svc.api
svc: Service {
  api -> worker
  worker -> db
  api -> cache
}
svc.db -> audit
client -> report
`
	shapes, conns := scopeDrawing(t, "layout: hierarchical {orthogonal: false}\n"+body)
	plain, _ := scopeDrawing(t, "layout: hierarchical\n"+body)
	// Service writes no keyword, so it is laid out as under the plain keyword
	// and its wires stay orthogonal.
	requireSameShapes(t, shapes, plain)
	requireCurvedIn(t, conns, "")
}

// A container that writes the keyword without the option is laid out as
// under the plain keyword, and its wires stay orthogonal.
func TestNonOrthogonalDiagramKeepsKeywordedContainers(t *testing.T) {
	const body = `direction: right
a -> box.x
box: {
  layout: hierarchical
  x -> y
  y -> z
  x -> w
}
box.z -> b
box.w -> b
`
	shapes, conns := scopeDrawing(t, "layout: hierarchical {orthogonal: false}\n"+body)
	plain, _ := scopeDrawing(t, "layout: hierarchical\n"+body)
	requireSameShapes(t, shapes, plain)
	requireCurvedIn(t, conns, "")
}

func TestNonOrthogonalDiagramRanksKeywordedContainerItsOwnWay(t *testing.T) {
	const body = `direction: right
a -> box.x
box: {
  layout: hierarchical
  direction: down
  x -> y
  y -> z
  x -> w
}
box.z -> b
box.w -> b
`
	shapes, conns := scopeDrawing(t, "layout: hierarchical {orthogonal: false}\n"+body)
	plain, _ := scopeDrawing(t, "layout: hierarchical\n"+body)
	requireSameShapes(t, shapes, plain)
	below := func(lo, hi string) bool {
		return shapes[lo].Pos.Y >= shapes[hi].Pos.Y+shapes[hi].Height
	}
	if !below("box.y", "box.x") || !below("box.z", "box.y") || !below("box.w", "box.x") {
		t.Errorf("box writes direction: down, so it ranks down: x %v, y %v, z %v, w %v", shapes["box.x"].Pos, shapes["box.y"].Pos, shapes["box.z"].Pos, shapes["box.w"].Pos)
	}
	requireCurvedIn(t, conns, "")
	for _, c := range conns {
		if !c.IsCurve {
			continue
		}
		// The diagram runs right, so its curves leave a right face and enter a left one.
		src, dst := shapes[c.Src], shapes[c.Dst]
		p0, p1 := c.Route[0], c.Route[len(c.Route)-1]
		if math.Abs(p0.X-float64(src.Pos.X+src.Width)) > 2 || math.Abs(p1.X-float64(dst.Pos.X)) > 2 {
			t.Errorf("%s runs from %v to %v, want from the right face of %s to the left face of %s", c.ID, p0, p1, c.Src, c.Dst)
		}
	}
}

func TestNonOrthogonalScopeCurvesOnlyItsOwnConnections(t *testing.T) {
	const body = `direction: down
outer: {
  layout: hierarchical {orthogonal: false}
  a -> b
  a -> plain.x
  a -> kw.x
  a -> kwo.x
  plain: {
    x -> y
    x -> z
  }
  kw: {
    layout: hierarchical
    x -> y
  }
  kwo: {
    layout: hierarchical {}
    x -> y
  }
}
outer.b -> after
`
	shapes, conns := scopeDrawing(t, body)
	// plain writes no keyword, and kw and kwo write it without the option:
	// their wires stay orthogonal, as do the diagram's, which writes nothing.
	requireCurvedIn(t, conns, "outer")
	// Nor does the option change how the rest of the drawing is spaced.
	plain, _ := scopeDrawing(t, strings.Replace(body, "layout: hierarchical {orthogonal: false}", "layout: hierarchical", 1))
	requireSameShapes(t, shapes, plain)
}

func TestNonOrthogonalScopeCurvesRunItsOwnWay(t *testing.T) {
	shapes, conns := scopeDrawing(t, `direction: right
start -> flow.a
flow: {
  layout: hierarchical {orthogonal: false}
  direction: down
  a -> b
  b -> c
  a -> c
}
flow.c -> end
`)
	// flow runs down whatever the diagram's direction, and so do its curves.
	n := 0
	for _, c := range conns {
		if connectionScope(c) != "flow" {
			continue
		}
		n++
		src, dst := shapes[c.Src], shapes[c.Dst]
		p0, p1 := c.Route[0], c.Route[len(c.Route)-1]
		if !c.IsCurve || math.Abs(p0.Y-float64(src.Pos.Y+src.Height)) > 2 || math.Abs(p1.Y-float64(dst.Pos.Y)) > 2 {
			t.Errorf("%s (curved %v) runs from %v to %v, want a curve from the bottom of %s to the top of %s", c.ID, c.IsCurve, p0, p1, c.Src, c.Dst)
		}
	}
	if n != 3 {
		t.Fatalf("found %d connections in flow, want 3", n)
	}
}

// Here the layout ranks outer the way the diagram runs, and its curves follow:
// out of the right face of each shape and into the left face of the next.
func TestNonOrthogonalScopeCurvesRunTheWayItsContainerRuns(t *testing.T) {
	shapes, conns := scopeDrawing(t, `direction: right
outer: {
  layout: hierarchical {orthogonal: false}
  a -> b
  a -> c
  b -> d
  c -> d
}
x -> outer.a
outer.d -> y
`)
	n := 0
	for _, c := range conns {
		if connectionScope(c) != "outer" {
			continue
		}
		n++
		src, dst := shapes[c.Src], shapes[c.Dst]
		p0, p1 := c.Route[0], c.Route[len(c.Route)-1]
		if !c.IsCurve || len(c.Route) != 4 || math.Abs(p0.X-float64(src.Pos.X+src.Width)) > 2 || math.Abs(p1.X-float64(dst.Pos.X)) > 2 {
			t.Errorf("%s (curved %v, %d points) runs from %v to %v, want one curve from the right face of %s to the left face of %s", c.ID, c.IsCurve, len(c.Route), p0, p1, c.Src, c.Dst)
		}
	}
	if n != 4 {
		t.Fatalf("found %d connections in outer, want 4", n)
	}
}

// Nothing connects outer to the rest of the drawing, so the layout ranks it
// down whatever the diagram's direction, and its curves follow: out of the
// bottom face of each shape and into the top face of the next.
func TestNonOrthogonalScopeCurvesRunTheWayItIsRanked(t *testing.T) {
	shapes, conns := scopeDrawing(t, `direction: right
p -> q
outer: {
  layout: hierarchical {orthogonal: false}
  a -> b
  a -> c
  b -> d
  c -> d
}
`)
	n := 0
	for _, c := range conns {
		if connectionScope(c) != "outer" {
			continue
		}
		n++
		src, dst := shapes[c.Src], shapes[c.Dst]
		p0, p1 := c.Route[0], c.Route[len(c.Route)-1]
		if !c.IsCurve || len(c.Route) != 4 || math.Abs(p0.Y-float64(src.Pos.Y+src.Height)) > 2 || math.Abs(p1.Y-float64(dst.Pos.Y)) > 2 {
			t.Errorf("%s (curved %v, %d points) runs from %v to %v, want one curve from the bottom face of %s to the top face of %s", c.ID, c.IsCurve, len(c.Route), p0, p1, c.Src, c.Dst)
		}
	}
	if n != 4 {
		t.Fatalf("found %d connections in outer, want 4", n)
	}
}

// The hub's calls and answers cancel, and its services lie farther apart
// across the ranks than along them, but the layout ranks svc down, and its
// curves follow: each leaves the top or bottom face of one shape and enters
// the facing one of the other.
func TestNonOrthogonalTwoWayHubCurvesRunTheWayItIsRanked(t *testing.T) {
	shapes, conns := scopeDrawing(t, `svc: {
  layout: hierarchical {orthogonal: false}
  api
  b: billing service API
  o: orders service API
  p: payments service API
  s: shipping service API
  api -> b
  b -> api
  api -> o
  o -> api
  api -> p
  p -> api
  api -> s
  s -> api
}
`)
	onFace := func(p *geo.Point, s d2target.Shape) bool {
		return math.Abs(p.Y-float64(s.Pos.Y)) <= 2 || math.Abs(p.Y-float64(s.Pos.Y+s.Height)) <= 2
	}
	n := 0
	for _, c := range conns {
		if connectionScope(c) != "svc" {
			continue
		}
		n++
		p0, p1 := c.Route[0], c.Route[len(c.Route)-1]
		if !c.IsCurve || !onFace(p0, shapes[c.Src]) || !onFace(p1, shapes[c.Dst]) {
			t.Errorf("%s (curved %v) runs from %v to %v, want a curve between the top and bottom faces of %s and %s", c.ID, c.IsCurve, p0, p1, c.Src, c.Dst)
		}
	}
	if n != 8 {
		t.Fatalf("found %d connections in svc, want 8", n)
	}
}

func TestDenseLayoutOnlyWhenItKeepsEveryScope(t *testing.T) {
	// A mesh dense enough that TALA lays it out with the dense layout, which
	// ranks every container the diagram's way and curves every wire.
	mesh := func(dir, head string) string {
		var b strings.Builder
		b.WriteString("direction: " + dir + "\nm: {\n" + head)
		for r := 0; r < 9; r++ {
			for c := 0; c < 10; c++ {
				fmt.Fprintf(&b, "  L%d_%d -> L%d_%d\n  L%d_%d -> L%d_%d\n", r, c, r+1, c, r, c, r+1, (c+1)%10)
			}
		}
		b.WriteString("}\n")
		return b.String()
	}
	for _, tc := range []struct {
		name, src string
		want      bool
	}{
		{"flat", "layout: hierarchical {orthogonal: false}\na -> b\na -> c\n", true},
		{"every container writes the option", "layout: hierarchical {orthogonal: false}\na -> g.x\ng: {\n  layout: hierarchical {orthogonal: false}\n  x -> y\n}\ng.y -> b\n", true},
		{"a plain container", "layout: hierarchical {orthogonal: false}\na -> g.x\ng: {\n  x -> y\n}\ng.y -> b\n", false},
		{"an orthogonal keyworded container", "layout: hierarchical {orthogonal: false}\na -> g.x\ng: {\n  layout: hierarchical\n  x -> y\n}\ng.y -> b\n", false},
		{"a container ranked another way", "layout: hierarchical {orthogonal: false}\ndirection: right\na -> g.x\ng: {\n  layout: hierarchical {orthogonal: false}\n  x -> y\n}\ng.y -> b\n", false},
		{"an icon", "layout: hierarchical {orthogonal: false}\na.icon: https://icons.terrastruct.com/essentials%2F112-server.svg\na -> b\na -> c\n", true},
		{"an icon on a container", "layout: hierarchical {orthogonal: false}\na -> g.x\ng: {\n  layout: hierarchical {orthogonal: false}\n  icon: https://icons.terrastruct.com/essentials%2F112-server.svg\n  x -> y\n}\n", true},
		{"a dense mesh in a plain container", mesh("down", ""), true},
		// Without the option the choice is TALA's own, as it was.
		{"a dense mesh in a keyworded container", mesh("down", "  layout: hierarchical\n"), true},
		{"a dense mesh in a container with the option", mesh("down", "  layout: hierarchical {orthogonal: false}\n"), true},
		{"a dense mesh in a container with the option ranked another way", mesh("right", "  layout: hierarchical {orthogonal: false}\n"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dg := compileAuditD2Graph(t, tc.src)
			input, err := newSeedInput(t.Context(), dg)
			if err != nil {
				t.Fatal(err)
			}
			if _, got := eligibleForDenseDirected(dg, input.graph, false); got != tc.want {
				t.Errorf("dense layout before the ordinary one: %v, want %v", got, tc.want)
			}
			// After the ordinary layout, the dense one may replace a tangled
			// drawing that writes no option on the diagram; the same check
			// holds then.
			if !dg.Root.IsNonOrthogonalHierarchy() {
				if got := baseEligibleForDenseDirected(dg, input.graph, false, false); got != tc.want {
					t.Errorf("dense layout after the ordinary one: %v, want %v", got, tc.want)
				}
			}
			// Once the ordinary layout has failed on its limits, the dense
			// one is the only drawing left.
			res, got, err := tryDenseDirectedLayout(t.Context(), dg, input, true)
			if err != nil || !got {
				t.Fatalf("dense layout refused after the ordinary one failed: %v", err)
			}
			for _, n := range res.graph.Nodes {
				if n.Icon != nil && n.Icon.Position == label.Unset {
					t.Error("the dense layout left an icon without a position, which PNG and PDF export refuse")
				}
			}
		})
	}
}

// Ports leave room for the ends of the connections that keep their routes and
// of those that follow them: the option adds no two ends closer than
// minTakenPortGap, 8 px, that the plain keyword does not draw there too.
func TestNonOrthogonalCurvesLeaveRoomForOtherConnectionEnds(t *testing.T) {
	skipSlowUnderRace(t, 3)
	for _, src := range []string{
		`layout: hierarchical {orthogonal: false}
direction: down
client: Client
svc: Service {
  api: API
  db: Database
  api -> db
}
client -> svc.api
client -> svc.db
`,
		`start -> outer.in
outer: {
  layout: hierarchical {orthogonal: false}
  direction: right
  in -> plain.a
  plain: {a -> b; b -> c; a -> c}
  in -> kw.x
  kw: {layout: hierarchical; x -> y; x -> z}
  plain.c -> out
  kw.y -> out
}
`,
		// A connection that follows its route leaves its ends to the curves
		// drawn after it.
		`layout: hierarchical {orthogonal: false}
direction: left
chisel {
  direction: left
  burr {width: 160}
  anvil
  oar
  burr -> anvil
  burr <- oar
}
yoke
ingot
hasp
chisel.burr -> hasp
chisel.burr -- yoke: reads from
chisel.burr -> ingot
`,
		`layout: hierarchical {orthogonal: false}
direction: right
mallet {
  direction: right
  kiln {shape: circle}
  jig
  kiln -> jig
}
file
dowel
plane
wedge
oar
mallet.kiln -> plane
mallet.kiln <- wedge
`,
		// Ends on a slanted outline count too.
		`layout: hierarchical {orthogonal: false}
direction: down
yard {
  layout: hierarchical {orthogonal: false}
  direction: right
  gem: {shape: diamond; width: 90; height: 125}
  lamp
  bell
  rope
  lamp -- gem
  bell -- gem
  rope -- gem
}
tower
mast
spire
dome
tower <- yard.gem
mast -- yard.gem
spire <- yard.gem
dome -- yard.gem
`,
	} {
		_, conns := scopeDrawing(t, src)
		for _, e := range closeEndsOfItsOwn(conns, keywordDrawing(t, src)) {
			t.Error(e)
		}
	}
}

func TestNonOrthogonalCurvesGoAroundNames(t *testing.T) {
	for _, src := range []string{
		`layout: hierarchical {orthogonal: false}
factory: Manufacturing facility {layout: hierarchical {orthogonal: false}}
Dock -> factory.pack
factory.pack -> factory.done
`,
		`layout: hierarchical {orthogonal: false}
client -> svc.api
svc: Service {
  api -> worker
  worker -> db
  api -> cache
}
svc.db -> audit
client -> report
`,
		`layout: hierarchical {orthogonal: false}
direction: down
client: Client
svc: Service {
  api: API
  db: Database
  api -> db
}
client -> svc.api
client -> svc.db
`,
		// The title of a container that a connection leaves through its top.
		`layout: hierarchical {orthogonal: false}
Services: {
  API
  Auth
}
Logs -> Services
Services -> Logs
Services -> Admin
Logs -> Metrics
`,
		// Names outside their shapes, next to an icon.
		`layout: hierarchical {orthogonal: false}
Customer.shape: person
Server.icon: https://icons.terrastruct.com/essentials%2F112-server.svg
Photo: {shape: image; icon: https://icons.terrastruct.com/essentials%2F112-server.svg}
Customer -> Shop -> Server
Server -> Shop: ok
Shop -> Photo -> Disk
`,
		// A name inside a container, which has room for it beside its shape.
		`layout: hierarchical {orthogonal: false}
Support: {
  layout: hierarchical {orthogonal: false}
  Engineer.shape: person
  Intake: Customer support intake form
  Intake -> Engineer -> Fix
}
Web -> Support
`,
	} {
		shapes, conns := scopeDrawing(t, src)
		for _, c := range conns {
			if !c.IsCurve || (len(c.Route)-1)%3 != 0 {
				continue
			}
			for id, s := range shapes {
				if s.LabelPosition == "" {
					continue
				}
				tl := auditShapeLabelTL(s)
				x0, y0 := tl.X+1, tl.Y+1
				x1, y1 := tl.X+float64(s.LabelWidth)-1, tl.Y+float64(s.LabelHeight)-1
				for _, p := range sampleCubics(c.Route, 20) {
					if p.X > x0 && p.X < x1 && p.Y > y0 && p.Y < y1 {
						t.Fatalf("%s passes through the label of %s at (%.0f, %.0f)", c.ID, id, p.X, p.Y)
					}
				}
			}
		}
	}
}

// The dense layout keeps no room around a shape for its icon and name. They
// stay off each other and off the shapes, and inside their container, whatever
// size or position is written, unless both positions are.
func TestDenseNamesStayOffIconsAndShapes(t *testing.T) {
	const icon = "icon: https://icons.terrastruct.com/essentials%2F112-server.svg"
	const service = "Web -> Server -> Shop\nWeb -> Shop\nServer: {" + icon + "; "
	for i, body := range []string{
		service + "}\nShipping: Shipping label printer {shape: image; " + icon + "}\nPayment reconciliation service\nMail\n",
		service + "label.near: top-center}",
		service + "label.near: bottom-center}",
		service + "label.near: center-center}",
		service + "icon.near: center-center}",
		service + "icon.near: top-center}",
		service + "icon.near: center-center; label.near: center-center}",
		service + "height: 40}",
		service + "height: 40; label.near: center-center}",
		service + "shape: circle; label.near: center-center}",
		// Wide names and titles in narrow containers.
		"Team: {\n  layout: hierarchical {orthogonal: false}\n  Author: Document author {shape: person}\n  Author -> Draft: writes\n}\nTeam.Author -> Editor\nTeam.Draft -> Editor\n",
		"Web -> Team.Draft -> Mail\nTeam: Document team {\n  layout: hierarchical {orthogonal: false}\n  " + icon + "\n  Draft\n}\n",
	} {
		dg := compileAuditD2Graph(t, "layout: hierarchical {orthogonal: false}\n"+body)
		input, err := newSeedInput(t.Context(), dg)
		if err != nil {
			t.Fatal(err)
		}
		res, ok, err := tryDenseDirectedLayout(t.Context(), dg, input, false)
		if err != nil || !ok {
			t.Fatalf("no dense layout: %v\n%s", err, body)
		}
		makeWayForCurves(res.graph)
		for j, n := range res.graph.Nodes {
			if in := input.graph.Nodes[j]; in.Label.Position != label.Unset && in.Label.Position != n.Label.Position ||
				n.Icon != nil && in.Icon.Position != label.Unset && in.Icon.Position != n.Icon.Position {
				t.Errorf("a written position of shape %d changed:\n%s", n.ID, body)
			}
			if i == 0 && n.HasIconDecoration() && n.Label.Position.IsOutside() {
				t.Error("the name is outside a box with room for it beside the icon")
			}
			name := geo.Box{TopLeft: n.LabelTopLeft(n.Label.Position, n.Label.Width, n.Label.Height), Width: n.Label.Width, Height: n.Label.Height}
			if c := n.Container; c != nil && !layoutgraph.LabelBoxFits(&c.Box, &name) {
				t.Errorf("the name of shape %d crosses the border of its container:\n%s", n.ID, body)
			}
			for _, o := range res.graph.Nodes {
				box := o.Box
				if o == n {
					if !n.HasIconDecoration() || n.Icon.PositionFixed() && n.Label.PositionFixed() {
						continue
					}
					size := n.IconSize(n.Icon.Position)
					box = geo.Box{TopLeft: n.IconTopLeft(n.Icon.Position, size, size), Width: size, Height: size}
				} else if n.IsDescendantOf(o) {
					continue
				}
				if name.Overlaps(box) {
					t.Errorf("the name of shape %d lies on shape %d or its icon:\n%s", n.ID, o.ID, body)
				}
			}
		}
	}
}

// A curve's label lies inside a container or outside it, not across its
// border.
func TestNonOrthogonalCurveLabelsStayOffContainerBorders(t *testing.T) {
	shapes, conns := scopeDrawing(t, `layout: hierarchical {orthogonal: false}
direction: right
u: User {shape: person}
svc: Service {
  api -> worker: Enqueue
  worker -> db: Write
  db: DB {shape: cylinder}
}
u -> svc.api: Request
`)
	labeled := 0
	for _, c := range conns {
		if !c.IsCurve || c.Label == "" {
			continue
		}
		labeled++
		tl := c.GetLabelTopLeft()
		x0, y0 := tl.X, tl.Y
		x1, y1 := x0+float64(c.LabelWidth), y0+float64(c.LabelHeight)
		for id, s := range shapes {
			inner := false
			for other := range shapes {
				inner = inner || strings.HasPrefix(other, id+".")
			}
			if !inner {
				continue
			}
			cx0, cy0 := float64(s.Pos.X), float64(s.Pos.Y)
			cx1, cy1 := cx0+float64(s.Width), cy0+float64(s.Height)
			overlaps := x0 < cx1-1 && x1 > cx0+1 && y0 < cy1-1 && y1 > cy0+1
			inside := x0 >= cx0-1 && x1 <= cx1+1 && y0 >= cy0-1 && y1 <= cy1+1
			if overlaps && !inside {
				t.Errorf("the label of %s, (%.0f, %.0f)-(%.0f, %.0f), lies across the border of %s", c.ID, x0, y0, x1, y1, id)
			}
		}
	}
	if labeled == 0 {
		t.Fatal("no curved connection has a label")
	}
}

// keywordDrawing draws src with the option written as the plain keyword.
func keywordDrawing(t *testing.T, src string) []d2target.Connection {
	t.Helper()
	_, conns := scopeDrawing(t, strings.ReplaceAll(src, "layout: hierarchical {orthogonal: false}", "layout: hierarchical"))
	return conns
}

// lineOf is c's line, its curves sampled.
func lineOf(c d2target.Connection) []geo.Point {
	if c.IsCurve {
		return sampleCubics(c.Route, 20)
	}
	line := make([]geo.Point, len(c.Route))
	for i, p := range c.Route {
		line[i] = *p
	}
	return line
}

func near(a, b geo.Point, d float64) bool {
	return math.Hypot(a.X-b.X, a.Y-b.Y) < d
}

// closeEndsOfItsOwn lists the pairs of connection ends on a shape closer than
// 8 px in conns that plain, the plain keyword's drawing, does not have there.
func closeEndsOfItsOwn(conns, plain []d2target.Connection) []string {
	type end struct {
		id       string
		at, want geo.Point
	}
	kw := make(map[string][2]geo.Point, len(plain))
	for _, c := range plain {
		kw[c.ID] = [2]geo.Point{*c.Route[0], *c.Route[len(c.Route)-1]}
	}
	ends := make(map[string][]end)
	for _, c := range conns {
		k := kw[c.ID]
		ends[c.Src] = append(ends[c.Src], end{c.ID, *c.Route[0], k[0]})
		ends[c.Dst] = append(ends[c.Dst], end{c.ID, *c.Route[len(c.Route)-1], k[1]})
	}
	var out []string
	for shape, es := range ends {
		for i, a := range es {
			for _, b := range es[i+1:] {
				if a.id != b.id && near(a.at, b.at, 8) && !(near(a.at, a.want, 1) && near(b.at, b.want, 1)) {
					out = append(out, fmt.Sprintf("%s and %s end %.1f px apart on %s", a.id, b.id, math.Hypot(a.at.X-b.at.X, a.at.Y-b.at.Y), shape))
				}
			}
		}
	}
	return out
}

// crossingsOf counts the points where two of conns cross.
func crossingsOf(conns []d2target.Connection) int {
	lines := make([][]geo.Point, len(conns))
	for i, c := range conns {
		lines[i] = lineOf(c)
	}
	side := func(o, a, b geo.Point) float64 { return (a.X-o.X)*(b.Y-o.Y) - (a.Y-o.Y)*(b.X-o.X) }
	n := 0
	for i := range lines {
		for j := i + 1; j < len(lines); j++ {
			for a := 0; a+1 < len(lines[i]); a++ {
				for b := 0; b+1 < len(lines[j]); b++ {
					p, q, r, s := lines[i][a], lines[i][a+1], lines[j][b], lines[j][b+1]
					if side(r, s, p)*side(r, s, q) < -1e-6 && side(p, q, r)*side(p, q, s) < -1e-6 {
						n++
					}
				}
			}
		}
	}
	return n
}

// A curve that would cross more connections than its connection's route
// follows that route instead, so these drawings cross no more with the option
// than with the plain keyword.
func TestNonOrthogonalCurvesCrossNoMoreThanTheirRoutes(t *testing.T) {
	for _, src := range []string{
		`layout: hierarchical {orthogonal: false}
direction: down
yard {
  layout: hierarchical {orthogonal: false}
  direction: right
  gem: {shape: diamond; width: 90; height: 60}
  lamp
  bell
  lamp -> gem
  bell -- gem
}
tower
tower -- yard.gem
`,
		`layout: hierarchical {orthogonal: false}
direction: left
chisel {
  direction: left
  burr {width: 160}
  anvil
  oar
  burr -> anvil
  burr <- oar
}
yoke
ingot
hasp
chisel.burr -> hasp
chisel.burr -- yoke: reads from
chisel.burr -> ingot
`,
	} {
		_, curved := scopeDrawing(t, src)
		if got, want := crossingsOf(curved), crossingsOf(keywordDrawing(t, src)); got > want {
			t.Errorf("the curves cross %d times, the keyword's routes %d, in\n%s", got, want, src)
		}
	}
}

// A curve that would meet a shape almost along its side follows its
// connection's route instead, where the route crosses no more connections.
func TestNonOrthogonalCurvesMeetShapesSquare(t *testing.T) {
	shapes, conns := scopeDrawing(t, `layout: hierarchical {orthogonal: false}
direction: down
dock {
  crane
  gear: "Gear with a long name"
}
hall {
  drum: "Drum with a long name"
}
keep {
  belt: "Belt"
  lever: "Lever"
}
s0
s1
s0 -> dock.crane
s0 -> dock.gear
s0 -> hall.drum
s0 -> keep.belt
s1 -> keep.lever
s0 -> keep.lever
`)
	for _, c := range conns {
		if !c.IsCurve {
			continue
		}
		r := c.Route
		for _, e := range []struct {
			id   string
			p, q *geo.Point
		}{{c.Src, r[0], r[1]}, {c.Dst, r[len(r)-1], r[len(r)-2]}} {
			s := shapes[e.id]
			if s.Type != d2target.ShapeRectangle {
				continue
			}
			x0, y0 := float64(s.Pos.X), float64(s.Pos.Y)
			tx, ty := math.Abs(e.q.X-e.p.X), math.Abs(e.q.Y-e.p.Y)
			across := tx
			if math.Min(math.Abs(e.p.Y-y0), math.Abs(e.p.Y-y0-float64(s.Height))) <= math.Min(math.Abs(e.p.X-x0), math.Abs(e.p.X-x0-float64(s.Width))) {
				across = ty
			}
			if across < 0.2*math.Hypot(tx, ty) {
				t.Errorf("%s meets %s at (%.0f, %.0f) under 12 degrees to its side", c.ID, e.id, e.p.X, e.p.Y)
			}
		}
	}
}

// A connection that follows its route keeps its label where the plain keyword
// puts it.
func TestNonOrthogonalFollowedRoutesKeepTheirLabels(t *testing.T) {
	for _, src := range []string{
		`layout: hierarchical {orthogonal: false}
direction: left
chisel {
  direction: left
  burr {width: 160}
  anvil
  oar
  burr -> anvil
  burr <- oar
}
yoke
ingot
hasp
chisel.burr -> hasp
chisel.burr -- yoke: reads from
chisel.burr -> ingot
`,
	} {
		_, conns := scopeDrawing(t, src)
		kw := make(map[string]d2target.Connection)
		for _, c := range keywordDrawing(t, src) {
			kw[c.ID] = c
		}
		followed := 0
		for _, c := range conns {
			k := kw[c.ID]
			if !c.IsCurve || c.Label == "" || c.LabelPosition == label.UnlockedMiddle.String() || c.LabelPosition != k.LabelPosition {
				continue
			}
			followed++
			if got, want := c.GetLabelTopLeft(), k.GetLabelTopLeft(); !near(*got, *want, 2) {
				t.Errorf("the label of %s is at %v, the keyword's at %v", c.ID, *got, *want)
			}
		}
		if followed == 0 {
			t.Errorf("no labeled connection follows its route in\n%s", src)
		}
	}
}

// A curve's label keeps off the lines of the other connections, those that
// keep or follow their routes included.
func TestNonOrthogonalCurveLabelsKeepOffOtherLines(t *testing.T) {
	skipSlowUnderRace(t, 3)
	_, conns := scopeDrawing(t, `layout: hierarchical {orthogonal: false}
direction: right
yarrow
flint: {label: "Flint grove acorn lumen amber"}
vale
zephyr {
  layout: hierarchical
  direction: down
  eddy: {shape: queue}
  acorn
  delta: {shape: oval; label: "Delta delta nadir fjord zephyr"}
  pearl
  lumen
  ember {
    direction: right
    nadir: {shape: cylinder}
    brook: {label: "Brook brook juniper sage"}
    amber: {shape: queue}
    fjord: {shape: parallelogram}
    iris
    nadir <-> iris
    amber <- nadir
    amber -> nadir
    amber -- brook: fan out
  }
  ember.brook <-> ember.fjord
  eddy <- ember.fjord
}
zephyr.acorn -- zephyr.ember.iris
zephyr.acorn -> zephyr.lumen
zephyr.ember.brook -> zephyr.lumen: syncs
zephyr.ember.fjord <-> zephyr.ember.brook
vale <- yarrow: syncs
zephyr.ember.amber -> zephyr.eddy
zephyr.lumen -> zephyr.delta: syncs
zephyr.ember.fjord -> zephyr.acorn: reads
zephyr.ember.brook <-> vale: calls the service
`)
	for i, c := range conns {
		if !c.IsCurve || c.Label == "" || c.LabelPosition != label.UnlockedMiddle.String() {
			continue
		}
		tl := c.GetLabelTopLeft()
		x0, y0, x1, y1 := tl.X+1, tl.Y+1, tl.X+float64(c.LabelWidth)-1, tl.Y+float64(c.LabelHeight)-1
		for j, o := range conns {
			if j == i {
				continue
			}
			line := lineOf(o)
			for k := 0; k+1 < len(line); k++ {
				for n := 0; n <= 20; n++ {
					p := geo.Point{X: line[k].X + (line[k+1].X-line[k].X)*float64(n)/20, Y: line[k].Y + (line[k+1].Y-line[k].Y)*float64(n)/20}
					if p.X > x0 && p.X < x1 && p.Y > y0 && p.Y < y1 {
						t.Fatalf("%s passes through the label of %s at (%.0f, %.0f)", o.ID, c.ID, p.X, p.Y)
					}
				}
			}
		}
	}
}

// An arrow ends at the raised edge of a 3D or stacked shape, not on top of it.
func TestNonOrthogonalCurvesEndAtRaisedEdges(t *testing.T) {
	for _, dir := range []string{"down", "left"} {
		shapes, conns := scopeDrawing(t, "layout: hierarchical {orthogonal: false}\ndirection: "+dir+`
Cache.style.3d: true
Queue.style.multiple: true
App -> Cache
App -> Queue
`)
		for _, c := range conns {
			s, tip := shapes[c.Dst], c.Route[len(c.Route)-1]
			want := float64(d2target.MULTIPLE_OFFSET)
			if s.ThreeDee {
				want = d2target.THREE_DEE_OFFSET
			}
			got := float64(s.Pos.Y) - tip.Y
			if dir == "left" {
				got = tip.X - float64(s.Pos.X+s.Width)
			}
			if math.Abs(got-want) > 1 {
				t.Errorf("direction %s: %s ends %.1f px from the front of its shape, want %.0f", dir, c.ID, got, want)
			}
		}
	}
}

// Curves are drawn after the layout has placed a loop, or before the dense
// layout places one: either way it takes a corner that they leave free.
func TestNonOrthogonalLoopsTakeFreeCorner(t *testing.T) {
	const body = `
  App -> Worker
  App -> Cron: starts
  Worker -> Worker: retry
  Cron -> Worker: wakes
`
	const opt = "layout: hierarchical {orthogonal: false}\n"
	for _, src := range []string{
		opt + body,
		"Shop: {" + opt + body + "}\nWeb -> Shop",
		// The loops of two shapes must not look joined.
		opt + "App -> Web -> Store -> Cache; Store -> Worker; App -> Web; Store -> Store; Web -> Web: retry",
		"Shop: {" + opt + "App -> Web -> Store; App -> Web; Web -> Web; Store -> Store}",
		// Nor may one of them go back over an arrow for that.
		"Shop: {" + opt + "app -> web -> cache; app -> store -> worker; web -> web; store -> store; cache -> cache}",
		// The loop that is placed first has to make way.
		"Shop: {" + opt + "direction: right; app -> web; app -> store -> cache; app -> store; cache -> app; web -> web; store -> store}",
	} {
		t.Run("", func(t *testing.T) {
			_, conns := scopeDrawing(t, src)
			for _, loop := range conns {
				if loop.Src != loop.Dst {
					continue
				}
				box := geo.NewBox(loop.GetLabelTopLeft(), float64(loop.LabelWidth), float64(loop.LabelHeight))
				for _, c := range conns {
					if c.ID == loop.ID {
						continue
					}
					gap := 5.
					if c.Src == c.Dst {
						gap = 2
					}
					if loop.Label != "" && c.Label != "" && box.Overlaps(*geo.NewBox(c.GetLabelTopLeft(), float64(c.LabelWidth), float64(c.LabelHeight))) {
						t.Errorf("the labels of %s and %s overlap", c.ID, loop.ID)
					}
					for _, p := range lineOf(c) {
						if loop.Label != "" && box.Contains(&p) {
							t.Fatalf("%s passes through the label of %s", c.ID, loop.ID)
						}
						for i, q := range loop.Route[1:] {
							if cycleDistance2(*loop.Route[i], p, *q) < gap*gap {
								t.Fatalf("%s meets %s at (%.0f, %.0f)", c.ID, loop.ID, p.X, p.Y)
							}
						}
					}
				}
			}
		})
	}
}
