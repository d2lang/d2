package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
)

func TestPortEndpoints(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("service.d2", strings.NewReader(`
checkout -> payments.charge
support -> payments.refund
mobile -> payments.charge
payments: Payments {
  charge: POST /charge {shape: port {side: left}}
  refund.shape: port
  settled.shape: port {side: right; icon: tab}
  charge -> worker -> settled
}
payments.settled -> ledger
payments.settled -> audit
(payments.settled -> ledger)[0].style.stroke: red
`), nil)
	require.NoError(t, err)
	service := findObject(t, g, "payments")
	in := findObject(t, g, "payments.charge")
	out := findObject(t, g, "payments.settled")
	require.Same(t, service, in.Parent)
	require.Equal(t, d2target.ShapePort, in.Shape.Value)
	require.Equal(t, "POST /charge", in.Label.Value)
	require.Equal(t, &d2graph.PortOptions{Side: "left", Marker: "square"}, in.Port)
	require.Equal(t, &d2graph.PortOptions{Side: "right", Marker: "tab"}, out.Port)
	require.Equal(t, &d2graph.PortOptions{Side: "auto", Marker: "square"}, findObject(t, g, "payments.refund").Port)
	require.Nil(t, findObject(t, g, "payments.worker").Port)
	require.Len(t, g.Edges, 7)
	require.Same(t, in, g.Edges[0].Dst)
	require.Same(t, in, g.Edges[2].Dst)
	require.Same(t, in, g.Edges[3].Src)
	require.Same(t, out, g.Edges[4].Dst)
	require.Same(t, out, g.Edges[5].Src)
	require.Same(t, out, g.Edges[6].Src)
	require.Equal(t, "red", g.Edges[5].Style.Stroke.Value)
	require.Nil(t, g.Edges[6].Style.Stroke)

	raw, err := d2graph.SerializeGraph(g)
	require.NoError(t, err)
	var restored d2graph.Graph
	require.NoError(t, d2graph.DeserializeGraph(raw, &restored))
	require.Equal(t, in.Port, findObject(t, &restored, "payments.charge").Port)
	require.Same(t, restored.Edges[0].Dst, restored.Edges[2].Dst)
}

func TestPortOptions(t *testing.T) {
	t.Parallel()
	const source = `
classes.input.shape: port {side: left; icon: tab}
gate: Allowed? {
  shape: diamond
  yes: "" {shape: port {side: right}}
  no: "" {shape: port {side: bottom; icon: square}}
}
svc: {
  charge.class: input
  refund: {class: input; shape.side: top; shape.icon: none}
  cancel: {class: input; shape.side: null; shape.icon: null}
  patched: {class: input; shape: rectangle}
  "detail.v1": {shape: port}
  *: {&shape: port; style.stroke: navy}
}
svc."detail.v1" -> gate
gate.yes -> svc.charge
scenarios.relocate: {
  svc.charge.shape.side: right
  svc.charge.shape.icon: square
}
side -> marker -> port
`
	g, _, err := d2compiler.Compile("options.d2", strings.NewReader(source), nil)
	require.NoError(t, err)
	for _, tc := range []struct{ id, side, marker string }{
		{"gate.yes", "right", "none"},
		{"gate.no", "bottom", "square"},
		{"svc.charge", "left", "tab"},
		{"svc.refund", "top", "none"},
		{"svc.cancel", "auto", "square"},
		{`svc."detail.v1"`, "auto", "square"},
	} {
		require.Equal(t, &d2graph.PortOptions{Side: tc.side, Marker: tc.marker}, findObject(t, g, tc.id).Port, tc.id)
	}
	require.Equal(t, "navy", g.Edges[0].Src.Style.Stroke.Value)
	require.Nil(t, findObject(t, g, "svc.patched").Port)
	require.Nil(t, findObject(t, g, "port").Port)
	require.Equal(t, &d2graph.PortOptions{Side: "right", Marker: "square"}, findObject(t, g.Scenarios[0], "svc.charge").Port)
}

func TestPortLeafGlobFilter(t *testing.T) {
	t.Parallel()
	const source = `
classes.pin.shape: port
plain: Plain
port_only: {
  in.shape: port
  out: Out {shape: port {icon: tab}}
}
port_class: {
  in.class: pin
}
port_glob: {
  in
  out
  *: {shape: port}
}
mixed: {
  in.shape: port
  worker
}
nested_child_port: {
  db.query.shape: port
}
port_overridden: {
  in.shape: port
  in.shape: rectangle
}
glob_overridden: {
  in
  *: {shape: port}
  *: {shape: rectangle}
}
*: {
  &leaf: true
  style.fill: "#e0f2fe"
}
*: {
  &leaf: false
  style.fill: "#fef3c7"
}
`
	g, _, err := d2compiler.Compile("leaf.d2", strings.NewReader(source), nil)
	require.NoError(t, err)
	for _, id := range []string{"plain", "port_only", "port_class", "port_glob"} {
		obj := findObject(t, g, id)
		require.False(t, obj.IsContainer(), id)
		require.NotNil(t, obj.Style.Fill, id)
		require.Equal(t, "#e0f2fe", obj.Style.Fill.Value, id)
	}
	for _, id := range []string{"mixed", "nested_child_port", "port_overridden", "glob_overridden"} {
		obj := findObject(t, g, id)
		require.True(t, obj.IsContainer(), id)
		require.NotNil(t, obj.Style.Fill, id)
		require.Equal(t, "#fef3c7", obj.Style.Fill.Value, id)
	}
}

func TestPortIconSpreadImport(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{"lib/ports.d2": {Data: []byte(`
vars.socket: {icon: TAB; side: left}
classes.input.shape: port {icon: tab}
svc.in.class: input
svc.out.shape: port {icon: none}
`)}}
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(`...@lib/ports
svc.extra.shape: port {...${socket}}`), &d2compiler.CompileOptions{FS: files})
	require.NoError(t, err)
	require.Equal(t, "tab", findObject(t, g, "svc.in").Port.Marker)
	require.Equal(t, "none", findObject(t, g, "svc.out").Port.Marker)
	require.Equal(t, "tab", findObject(t, g, "svc.extra").Port.Marker)
}

func TestPortImport(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{"lib/worker.d2": {Data: []byte(`
icon: ./worker.svg
jobs.shape: port {side: left; icon: square}
done.shape: port {side: right}
done.shape.icon: tab
jobs -> run -> done
`)}}
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(`
east: @lib/worker
west: @lib/worker
east.done -> west.jobs
west.jobs.shape.icon: tab
`), &d2compiler.CompileOptions{FS: files})
	require.NoError(t, err)
	require.Len(t, g.Edges, 5)
	require.Equal(t, "lib/worker.svg", findObject(t, g, "east").Icon.Path)
	require.Equal(t, "tab", findObject(t, g, "east.done").Port.Marker)
	require.Equal(t, "square", findObject(t, g, "east.jobs").Port.Marker)
	require.Equal(t, "tab", findObject(t, g, "west.jobs").Port.Marker)
	done := findObject(t, g, "east.done")
	jobs := findObject(t, g, "west.jobs")
	for _, edge := range g.Edges {
		if edge.Src == done && edge.Dst == jobs {
			return
		}
	}
	t.Fatal("missing connection between imported ports")
}

func TestPortOptionFilters(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("filter.d2", strings.NewReader(`
gateway: {
  visible.shape: port
  hidden: "" {shape: port}
  bare: {shape: port; label: ""}
  explicit: "" {shape: port {icon: tab; side: left}}
  *: {&shape.icon: none; style.stroke: red}
  *: {&shape.icon: square; style.stroke: blue}
  *: {&shape.side: auto; style.fill: green}
}
`), nil)
	require.NoError(t, err)
	for _, id := range []string{"hidden", "bare"} {
		obj := findObject(t, g, "gateway."+id)
		require.Equal(t, "none", obj.Port.Marker)
		require.Equal(t, "red", obj.Style.Stroke.Value)
	}
	visible := findObject(t, g, "gateway.visible")
	require.Equal(t, "blue", visible.Style.Stroke.Value)
	require.Equal(t, "green", visible.Style.Fill.Value)
	explicit := findObject(t, g, "gateway.explicit")
	require.Nil(t, explicit.Style.Stroke)
	require.Nil(t, explicit.Style.Fill)
}

func TestPortOptionFilterValues(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("filter.d2", strings.NewReader(`
vars: {kind: Port; hidden: ""; face: TAB}
svc: {
  input: ${hidden} {shape: ${kind}}
  output.shape: PORT {side: RIGHT; icon: ${face}}
  *: {&shape.side: AUTO; style.fill: green}
  *: {&shape.icon: none; style.stroke: navy}
  *: {&shape.side: right; style.fill: blue}
  *: {&shape.icon: tab; style.stroke: red}
  output -> input
  (* -> *)[*]: {&src.shape.side: right; &dst.shape.icon: NONE; label: loop}
}
`), nil)
	require.NoError(t, err)
	require.Len(t, g.Edges, 1)
	edge := g.Edges[0]
	require.Equal(t, "loop", edge.Label.Value)
	require.Equal(t, &d2graph.PortOptions{Side: "right", Marker: "tab"}, edge.Src.Port)
	require.Equal(t, "blue", edge.Src.Style.Fill.Value)
	require.Equal(t, "red", edge.Src.Style.Stroke.Value)
	require.Equal(t, &d2graph.PortOptions{Side: "auto", Marker: "none"}, edge.Dst.Port)
	require.Equal(t, "green", edge.Dst.Style.Fill.Value)
	require.Equal(t, "navy", edge.Dst.Style.Stroke.Value)
}

func TestPortIgnoresSharedDimensions(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("shared.d2", strings.NewReader(`
svc: {
  *: {width: 150; height: 90; icon: ./pin.svg; label.near: outside-top-center; layout: grid {rows: 1}}
  p.shape: port {icon: tab}
  worker
}
`), nil)
	require.NoError(t, err)
	port := findObject(t, g, "svc.p")
	require.Nil(t, port.WidthAttr)
	require.Nil(t, port.HeightAttr)
	require.False(t, port.IsGridDiagram())
	require.Nil(t, port.Icon)
	require.Equal(t, "tab", port.Port.Marker)
	require.Nil(t, port.Attributes.LabelPosition)
	worker := findObject(t, g, "svc.worker")
	require.Equal(t, "150", worker.WidthAttr.Value)
	require.Equal(t, "90", worker.HeightAttr.Value)
	require.NotNil(t, worker.Icon)
	require.Equal(t, "./pin.svg", worker.Icon.String())
	require.True(t, worker.IsGridDiagram())
	require.NotNil(t, worker.Attributes.LabelPosition)
}

func TestInvalidPorts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ source, msg string }{
		{"shape: port", "must be declared inside a shape"},
		{"input.shape: port", "must be declared inside a shape"},
		{"svc.p: {shape: port; nested}", "ports cannot have children"},
		{"svc.p.shape: port; client -> svc.p.nested", "ports cannot have children"},
		{"svc: {shape: sql-table; p.shape: port}", "cannot have ports"},
		{"svc: {shape: circle; p.shape: port}", "cannot have ports"},
		{"svc.p: {shape: port; layout: grid {rows: 1}}", "layout cannot be set on shape \"port\""},
		{"svc.p: {shape: port; left: 35}", "Use shape.side"},
		{"svc.p: {shape: port; width: 24}", "a port cannot use width"},
		{"svc.p: {shape: port; height: 24}", "a port cannot use height"},
		{"svc.p: {shape: port; icon: ./pin.svg}", "a port cannot use icon"},
		{"svc.p: {shape: port; icon.near: top-left}", "a port cannot use icon"},
		{"svc.p: {shape: port; label.near: outside-top-center}", "a port cannot use label.near"},
		{"svc.p: {shape: port; near: top-center}", "Use shape.side"},
		{"svc.p.shape: port; note.near: svc.p", "near cannot target a port"},
		{"svc: {layout: sequence; api.p.shape: port}", "ports are not supported inside sequence diagrams"},
		{"svc.p.shape: port {side: middle}", "port shape.side must be"},
		{"svc.p.shape: port {icon: dot}", "port shape.icon must be square, tab or none"},
		{"svc.p.shape: port {icon: ./pin.svg}", "port shape.icon must be"},
		{"svc.p.shape: port {icon: tab {near: top-left}}", "port shape.icon must be"},
		{"svc.p.shape: port {marker: tab}", `unknown port shape option "marker" (available: side, icon)`},
		{"svc.p: {shape: port; icon: tab}", "Use shape.icon"},
		{"svc.p.shape: port {side: [left; right]}", "port shape.side must be"},
		{"svc.p.shape: port {face: up}", "unknown port shape option"},
		{"svc.p.shape: port {a -> b}", "port shape options cannot contain connections"},
		{"a -> b: {shape: port}", "cannot be ports"},
		{"a -> b: {target-arrowhead.shape: port}", "cannot be ports"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			_, _, err := d2compiler.Compile("invalid.d2", strings.NewReader(tc.source), nil)
			require.ErrorContains(t, err, tc.msg)
		})
	}
}
