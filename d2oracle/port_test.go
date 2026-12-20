package d2oracle_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2oracle"
	"github.com/d2lang/d2/d2target"
)

func TestEditPortOptions(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(`svc.p: "" {shape: port {side: left; icon: square}}
client -> svc.p
`), nil)
	require.NoError(t, err)
	side := "bottom"
	g, err = d2oracle.Set(g, nil, "svc.p.shape.side", nil, &side)
	require.NoError(t, err)
	require.Equal(t, &d2graph.PortOptions{Side: "bottom", Marker: "square"}, g.Edges[0].Dst.Port)
	icon := "tab"
	g, err = d2oracle.Set(g, nil, "svc.p.shape.icon", nil, &icon)
	require.NoError(t, err)
	require.Equal(t, "tab", g.Edges[0].Dst.Port.Marker)
	require.Nil(t, g.Edges[0].Dst.Icon)
	g, err = d2oracle.Delete(g, nil, "svc.p.shape.icon")
	require.NoError(t, err)
	require.Equal(t, &d2graph.PortOptions{Side: "bottom", Marker: "none"}, g.Edges[0].Dst.Port)
	g, err = d2oracle.Delete(g, nil, "svc.p.shape.side")
	require.NoError(t, err)
	require.Equal(t, &d2graph.PortOptions{Side: "auto", Marker: "none"}, g.Edges[0].Dst.Port)
	require.Equal(t, "svc.p: \"\" {shape: port}\nclient -> svc.p\n", d2format.Format(g.AST))
}

func TestResetInheritedPortOptions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		path         []string
		fs           fstest.MapFS
	}{
		{"class", "classes.plug.shape: port {side: left; icon: tab}\nsvc.p.class: plug\nsvc.q.class: plug\n", nil, nil},
		{"variable", "vars.socket.side: left; vars.socket.icon: tab\nsvc.p.shape: port {...${socket}}\nsvc.q.shape: port {...${socket}}\n", nil, nil},
		{"glob", "svc: {p; q; *.shape: port {side: left; icon: tab}}\n", nil, nil},
		{"scenario", "svc.p.shape: port {side: left; icon: tab}\nsvc.q.shape: port {side: left; icon: tab}\nscenarios: {alt: {}}\n", []string{"alt"}, nil},
		{"import", "...@other\n", nil, fstest.MapFS{"other.d2": {Data: []byte("svc.p.shape: port {side: left; icon: tab}\nsvc.q.shape: port {side: left; icon: tab}\n")}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), &d2compiler.CompileOptions{FS: tc.fs})
			require.NoError(t, err)
			g, err = d2oracle.Delete(g, tc.path, "svc.p.shape.side")
			require.NoError(t, err)
			require.Equal(t, &d2graph.PortOptions{Side: "auto", Marker: "tab"}, d2oracle.GetObj(g, tc.path, "svc.p").Port)
			g, err = d2oracle.Delete(g, tc.path, "svc.p.shape.icon")
			require.NoError(t, err)
			require.Equal(t, &d2graph.PortOptions{Side: "auto", Marker: "square"}, d2oracle.GetObj(g, tc.path, "svc.p").Port)
			shape := d2target.ShapeRectangle
			g, err = d2oracle.Set(g, tc.path, "svc.p.shape", nil, &shape)
			require.NoError(t, err)
			require.Nil(t, d2oracle.GetObj(g, tc.path, "svc.p").Port)
			require.Equal(t, &d2graph.PortOptions{Side: "left", Marker: "tab"}, d2oracle.GetObj(g, tc.path, "svc.q").Port)
			if tc.path != nil {
				require.Equal(t, &d2graph.PortOptions{Side: "left", Marker: "tab"}, d2oracle.GetObj(g, nil, "svc.p").Port)
			}
		})
	}
}

func TestReplacePort(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader("svc.p.shape: port {side: left}\nsvc.p.shape.icon: tab\nclient -> svc.p\n"), nil)
	require.NoError(t, err)
	shape := d2target.ShapeRectangle
	g, err = d2oracle.Set(g, nil, "svc.p.shape", nil, &shape)
	require.NoError(t, err)
	require.Nil(t, g.Edges[0].Dst.Port)
	require.Equal(t, "svc.p.shape: rectangle\n\nclient -> svc.p\n", d2format.Format(g.AST))
}

func TestReplacePortWithSharedOptions(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(`
vars.socket: {side: left; icon: tab}
svc.p.shape: port {...${socket}}
svc.q.shape: port {...${socket}}
`), nil)
	require.NoError(t, err)
	shape := d2target.ShapeRectangle
	g, err = d2oracle.Set(g, nil, "svc.p.shape", nil, &shape)
	require.NoError(t, err)
	require.Nil(t, d2oracle.GetObj(g, nil, "svc.p").Port)
	require.Equal(t, &d2graph.PortOptions{Side: "left", Marker: "tab"}, d2oracle.GetObj(g, nil, "svc.q").Port)
}

func TestDeletePort(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		path         []string
	}{
		{"dotted", "svc.p.shape: port {side: left}; svc.p.shape.icon: tab; client -> svc.p", nil},
		{"nested", "svc: {p.shape: port}; client -> svc.p", nil},
		{"scenario", "scenarios: {alt: {svc.p.shape: port}}", []string{"alt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), nil)
			require.NoError(t, err)
			g, err = d2oracle.Delete(g, tc.path, "svc.p")
			require.NoError(t, err)
			require.Nil(t, d2oracle.GetObj(g, tc.path, "svc.p"))
			require.Equal(t, d2target.ShapeRectangle, d2oracle.GetObj(g, tc.path, "svc").Shape.Value)
			require.Empty(t, d2oracle.GetBoardGraph(g, tc.path).Edges)
			if tc.path == nil {
				require.NotNil(t, d2oracle.GetObj(g, nil, "client"))
			}
		})
	}
}

func TestDeleteSharedPort(t *testing.T) {
	t.Parallel()
	for _, spread := range []bool{true, false} {
		expr := "${socket}"
		if spread {
			expr = "{...${socket}}"
		}
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader("vars.socket.p.shape: port\nsvc: "+expr+"\nother: ${socket}\n"), nil)
		require.NoError(t, err)
		before := d2format.Format(g.AST)
		result, err := d2oracle.Delete(g, nil, "svc.p")
		if spread {
			require.NoError(t, err)
			require.Nil(t, d2oracle.GetObj(result, nil, "svc.p"))
			require.NotNil(t, d2oracle.GetObj(result, nil, "other.p").Port)
		} else {
			require.ErrorAs(t, err, &d2oracle.OutsideScopeError{})
		}
		require.Equal(t, before, d2format.Format(g.AST))
	}
}

func TestDeletePortOwner(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, inner string
		deltas      map[string]string
	}{
		{"leaf", "", map[string]string{}},
		{"container", "p -> worker -> q", map[string]string{"svc.worker": "worker"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader("svc: {p.shape: port; q.shape: port; "+tc.inner+"}\nclient -> svc.p -> svc.q -> sink\n"), nil)
			require.NoError(t, err)
			before := d2format.Format(g.AST)
			deltas, err := d2oracle.DeleteIDDeltas(g, nil, "svc")
			require.NoError(t, err)
			require.Equal(t, tc.deltas, deltas)
			require.Equal(t, before, d2format.Format(g.AST))
			g, err = d2oracle.Delete(g, nil, "svc")
			require.NoError(t, err)
			require.Empty(t, g.Edges)
			require.Len(t, g.Objects, len(tc.deltas)+2)
			require.NotNil(t, d2oracle.GetObj(g, nil, "client"))
			require.NotNil(t, d2oracle.GetObj(g, nil, "sink"))
			if tc.inner != "" {
				require.NotNil(t, d2oracle.GetObj(g, nil, "worker"))
			}
		})
	}
}

func TestDeleteMixedPortOwnerWithPortGlob(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, glob string
	}{
		{"map", "*: {shape: port}"},
		{"dotted", "*.shape: port"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "svc: {\n  in\n  out\n  " + tc.glob + "\n  worker: {shape: rectangle}\n  in -> worker -> out\n}\nclient -> svc.in\n"
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
			require.NoError(t, err)
			g, err = d2oracle.Delete(g, nil, "svc")
			require.NoError(t, err)
			require.Nil(t, d2oracle.GetObj(g, nil, "svc"))
			require.NotNil(t, d2oracle.GetObj(g, nil, "worker"))
			require.NotNil(t, d2oracle.GetObj(g, nil, "client"))
			require.Nil(t, d2oracle.GetObj(g, nil, "worker").Port)
			require.Nil(t, d2oracle.GetObj(g, nil, "client").Port)
		})
	}

	t.Run("preserve_nested_subcontainer_port_glob", func(t *testing.T) {
		src := "outer: {\n  in.shape: port\n  sub: { p; q }\n  sub.*.shape: port\n}\n"
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
		require.NoError(t, err)
		g, err = d2oracle.Delete(g, nil, "outer")
		require.NoError(t, err)
		require.Nil(t, d2oracle.GetObj(g, nil, "outer"))
		require.NotNil(t, d2oracle.GetObj(g, nil, "sub"))
		require.NotNil(t, d2oracle.GetObj(g, nil, "sub.p").Port)
		require.NotNil(t, d2oracle.GetObj(g, nil, "sub.q").Port)
	})
}

func TestMovePort(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ key, target, endpoint string }{
		{"svc.p", "zone.new", "zone.new"},
		{"svc", "zone.new", "zone.new.p"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader("svc.p.shape: port {side: left; icon: tab}\nclient -> svc.p\nzone\n"), nil)
			require.NoError(t, err)
			deltas, err := d2oracle.MoveIDDeltas(g, tc.key, tc.target, false)
			require.NoError(t, err)
			require.Equal(t, tc.endpoint, deltas["svc.p"])
			g, err = d2oracle.Move(g, nil, tc.key, tc.target, false)
			require.NoError(t, err)
			require.Len(t, g.Edges, 1)
			require.Equal(t, tc.endpoint, g.Edges[0].Dst.AbsID())
			require.Equal(t, &d2graph.PortOptions{Side: "left", Marker: "tab"}, g.Edges[0].Dst.Port)
		})
	}
}

func TestMoveMixedPortOwner(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(`
svc: {p.shape: port {side: left}; p -> worker}
client -> svc.p
zone
`), nil)
	require.NoError(t, err)
	deltas, err := d2oracle.MoveIDDeltas(g, "svc", "zone.new", false)
	require.NoError(t, err)
	require.Equal(t, "zone.new.p", deltas["svc.p"])
	require.Equal(t, "worker", deltas["svc.worker"])
	g, err = d2oracle.Move(g, nil, "svc", "zone.new", false)
	require.NoError(t, err)
	port := d2oracle.GetObj(g, nil, "zone.new.p")
	require.Equal(t, "left", port.Port.Side)
	require.Len(t, g.Edges, 2)
	for _, edge := range g.Edges {
		if edge.Src == port {
			require.Equal(t, "worker", edge.Dst.AbsID())
		} else {
			require.Same(t, port, edge.Dst)
			require.Equal(t, "client", edge.Src.AbsID())
		}
	}
}

func TestInvalidPortMoveLeavesSourceIntact(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(`
svc.p.shape: port
client -> svc.p
disk.shape: circle
vars.template.socket.shape: port
a: ${template}
b: ${template}
`), nil)
	require.NoError(t, err)
	before := d2format.Format(g.AST)
	for _, tc := range []struct{ from, to string }{{"svc.p", "p"}, {"svc.p", "disk.p"}, {"a.socket", "a.q"}} {
		_, err := d2oracle.Move(g, nil, tc.from, tc.to, false)
		require.Error(t, err)
		require.Equal(t, before, d2format.Format(g.AST))
	}
}
