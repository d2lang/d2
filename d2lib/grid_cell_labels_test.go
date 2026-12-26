package d2lib

import (
	"math"
	"testing"

	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestGridExteriorNames(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"approval", `layout: grid {columns: 1; gap: 20}
CI: Build pipeline
Ops: Release manager {shape: person}
Prod: Production
CI -> Ops: review
Ops -> Prod: approve`},
		{"all sides", `layout: grid {gap: 24; map: |
  _         Alerts  _
  Incidents OnCall  Pager
  _         Runbook _
|}
OnCall: On-call engineer {shape: person}
Alerts -> OnCall
Incidents <- OnCall
OnCall <-> Pager
OnCall -> Runbook`},
		{"return call on the side", `layout: grid {gap: 24; map: |
  _      Alerts _
  Pager  Ops    Issues
  _      Manual _
|}
Ops: Incident commander {shape: person}
Alerts -> Ops
Pager -> Ops
Ops -> Pager
Ops -> Issues
Ops -> Manual`},
		{"parallel images", `layout: grid {gap: 0; map: |
  A A
  B B
|}
A: Frontend {shape: image; icon: https://example.com/web.svg}
B: Backend {shape: image; icon: https://example.com/api.svg}
A <-> B: request
B <-> A: reply
A <-> B: retry`},
		{"tall panel", `Production: {
  width: 480
  height: 1140
  layout: grid {gap: 40; padding: 48; map: |
    Lead Ops CI
    QA   Ops Dev
  |}
  Lead: Developer
  QA: QA lead
  Ops: "Security\noperations" {shape: person}
  CI: Pipeline
  Dev: Approver
  Lead <- Ops: deploy
  Ops -> Lead: review
  QA -> Ops: review
  Ops -> CI: verify
  Ops -> Dev: deploy
}`},
		{"name beside outer lane", `Region: {
  width: 2520
  layout: grid {padding: 0; gap: 0; columns: 2}
  Client.shape: circle
  Gateway: "Incident commander\nTier 1" {shape: image; icon: https://example.com/ops.svg}
  Storage.shape: queue
  Worker
  Gateway <-> Client
  Client <-> Gateway
  Client -> Gateway
  Gateway -> Storage
  Storage <-> Gateway
  Gateway -> Storage
  Gateway <-> Worker
}`},
		{"fitted image with a caption on each side", `layout: grid {gap: 40; map: |
  Lead QA
  Ops  Ops
  CI   Dev
|}
Lead: Developer
QA: QA lead {shape: person}
Ops: On-call engineer {shape: image; icon: https://example.com/image.svg; width: fit}
CI: Pipeline
Dev: Approver {shape: person}
Lead <-> Ops
QA <- Ops: deploy
Ops <- QA
QA <-> Ops: review
Ops <-> CI: verify
CI <- Ops: review
Ops <- Dev: verify`},
		{"fitted approver", `layout: grid {gap: 20; columns: 2}
Lead: Developer {shape: image; icon: https://example.com/image.svg}
QA: QA lead {shape: person}
Ops: Architect {shape: person; width: fit}
CI: Pipeline
QA -> Lead: deploy
Ops -> CI
Lead -> CI
QA <-> Ops`},
		{"inward captions", `Region: {
  height: 780
  layout: grid {padding: 0; gap: 40; columns: 1}
  Client: Incident commander {shape: person}
  Server: Release manager {shape: person}
  Client -> Server: request
  Client -> Server: save
  Server -> Client: response
}`},
		{"person between two cells", `layout: grid {columns: 3}
API; User: {shape: person}; Billing
API -> Billing: sync`},
		{"person between two cells of a panel", `Shop: {
  layout: grid {columns: 3; gap: 20}
  API; User: Team lead {shape: person}; Billing
  API -> Billing
}`},
		{"facing names", `layout: grid {gap: 0; columns: 4}
a; b; c; d
e; f; g; h
i; j; k; l
f: Release manager {shape: person}
g: Service owner {shape: person}
b -> f -> j
c -> g -> k
e -> f
g -> h`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.source)
			checkGridCaptionWires(t, d)
			var names []geo.Box
			for _, o := range g.Objects {
				if !o.HasOutsideBottomLabel() {
					continue
				}
				if o.LabelPosition == nil || !label.FromString(*o.LabelPosition).IsOutside() {
					t.Fatalf("%s lost its outside name", o.AbsID())
				}
				b := geo.Box{TopLeft: o.GetLabelTopLeft(), Width: float64(o.LabelDimensions.Width), Height: float64(o.LabelDimensions.Height)}
				if o.Parent != g.Root {
					frame := o.Parent.LayoutInnerBox()
					if !frame.Contains(b.TopLeft) || !frame.Contains(geo.NewPoint(b.TopLeft.X+b.Width, b.TopLeft.Y+b.Height)) {
						t.Errorf("%s name escaped the panel", o.AbsID())
					}
				}
				for _, other := range g.Objects {
					if other.Parent == o.Parent && b.Overlaps(*other.Box) {
						t.Errorf("%s name overlaps %s", o.ID, other.ID)
					}
				}
				for _, other := range names {
					if b.Overlaps(other) {
						t.Error("two names overlap")
					}
				}
				names = append(names, b)
				for _, c := range d.Connections {
					for i, q := range c.Route[1:] {
						if b.Intersects(geo.Segment{Start: c.Route[i], End: q}, 1) {
							t.Errorf("%s passes through %s name", c.ID, o.ID)
						}
					}
					if c.Label != "" {
						pt := c.GetLabelTopLeft()
						if pt == nil {
							t.Fatalf("missing caption %q", c.Label)
						}
						x, y, w, h := c.LabelFillBounds(math.Round(pt.X), math.Round(pt.Y))
						if b.Overlaps(geo.Box{TopLeft: geo.NewPoint(x, y), Width: w, Height: h}) {
							t.Errorf("caption %q covers %s name", c.Label, o.ID)
						}
					}
				}
			}
			if len(names) == 0 {
				t.Fatal("missing names")
			}
			if tc.name == "parallel images" {
				checkGridArrowSpacing(t, d, "A", 3)
				checkGridArrowSpacing(t, d, "B", 3)
			}
		})
	}
}

// The router used with dagre and ELK can leave a line across a cell. It is
// moved around that cell also in a grid with a person no arrow points to.
func TestGridDetoursBesideUnlinkedName(t *testing.T) {
	const row = `layout: grid {columns: 3}
Web; Cache; API
Jobs; Store; Admin.shape: person
Web -> API: request
API -> Web: response
Jobs -> Store`
	for _, src := range []string{
		row,
		"layout: grid {columns: 1}\nTeam: {" + row + "}",
		"layout: grid {rows: 3; columns: 2; flow: column}\nWeb; Cache; API; Jobs; Admin.shape: person\nWeb <-> API\nAPI -> Web\nWeb <-> Cache",
		"layout: grid {rows: 1}\nTeam: {layout: grid {columns: 1}; Web; Admin.shape: person; Cache; API; API -> Web: load address; Web -> API}\nLogs",
	} {
		_, g, err := Compile(log.WithDefault(t.Context()), src, dagreCompileOptions(new(int)))
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range g.Objects {
			if o.ID == "Admin" && *o.LabelPosition != label.OutsideBottomCenter.String() {
				t.Errorf("the name of %s moved to %s", o.AbsID(), *o.LabelPosition)
			}
		}
		for _, e := range g.Edges {
			for _, o := range e.Src.Parent.ChildrenArray {
				for i, q := range e.Route[1:] {
					if o != e.Src && o != e.Dst && o.Box.Intersects(geo.Segment{Start: e.Route[i], End: q}, 0) {
						t.Errorf("%s runs through %s", e.AbsID(), o.ID)
					}
				}
			}
		}
	}
}

func TestGridIconLabelPosition(t *testing.T) {
	const cell = "\nprogram.icon: https://example.com/alarm.svg\n"
	for _, grid := range []struct{ name, source string }{
		{"columns", "layout: grid {columns: 1}"},
		{"map", "layout: grid {map: |\n  program\n|}"},
	} {
		for _, tc := range []struct {
			name, source string
			want         label.Position
		}{
			{"above", "program.icon.near: outside-top-center", label.InsideMiddleCenter},
			{"left", "program.icon.near: outside-left-center", label.InsideMiddleCenter},
			{"inside", "", label.InsideTopCenter},
			{"border", "program.icon.near: border-top-center", label.InsideTopCenter},
			{"explicit", "program.icon.near: outside-top-center\nprogram.label.near: bottom-left", label.InsideBottomLeft},
			{"image", "program.shape: image", label.OutsideBottomCenter},
		} {
			t.Run(grid.name+"/"+tc.name, func(t *testing.T) {
				d, _ := compileSizedGrid(t, grid.source+cell+tc.source)
				if got := d.Shapes[0].LabelPosition; got != tc.want.String() {
					t.Errorf("label position = %s, want %s", got, tc.want)
				}
			})
		}
	}
}

func TestGridNamePlacementOverrides(t *testing.T) {
	_, g := compileSizedGrid(t, `layout: grid {columns: 1}
a: Developer {shape: person; label.near: outside-bottom-center}
b: Tester {shape: person; label.near: outside-left-center}
c: Owner {shape: person}
a -> b -> c`)
	for id, want := range map[string]label.Position{"a": label.OutsideBottomCenter, "b": label.OutsideLeftMiddle, "c": label.OutsideBottomCenter} {
		o := g.Root.Children[id]
		if o.LabelPosition == nil || *o.LabelPosition != want.String() {
			t.Errorf("%s should stay at %s", id, want.String())
		}
	}
}

// All six lanes used to turn onto the same point on the approver
// when the surrounding tracks stretched past its natural width.
func TestGridProjectedPersonPorts(t *testing.T) {
	d, _ := compileSizedGrid(t, `Region: {
  width: 2520
  layout: grid {padding: 0; gap: 40; map: |
    Client  Admin
    Gateway Gateway
    Storage Worker
  |}
  Client.shape: circle
  Gateway: "Incident commander\nTier 1" {shape: person}
  Storage
  Worker
  Gateway <-> Client: request
  Client <-> Gateway: save
  Client <-> Gateway: response
  Storage -> Gateway: request
  Storage -> Gateway: save
  Storage -> Gateway: response
  Gateway -> Admin
  Gateway <-> Worker
}`)
	checkGridArrowSpacing(t, d, "Region.Gateway", 7)
}
