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
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(`svc.p: "" {shape: port {side: left; marker: square}}
client -> svc.p
`), nil)
	require.NoError(t, err)
	side := "bottom"
	g, err = d2oracle.Set(g, nil, "svc.p.shape.side", nil, &side)
	require.NoError(t, err)
	require.Equal(t, &d2graph.PortOptions{Side: "bottom", Marker: "square"}, g.Edges[0].Dst.Port)
	g, err = d2oracle.Delete(g, nil, "svc.p.shape.marker")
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
		{"class", "classes.plug.shape: port {side: left; marker: tab}\nsvc.p.class: plug\nsvc.q.class: plug\n", nil, nil},
		{"glob", "svc: {p; q; *.shape: port {side: left; marker: tab}}\n", nil, nil},
		{"scenario", "svc.p.shape: port {side: left; marker: tab}\nsvc.q.shape: port {side: left; marker: tab}\nscenarios: {alt: {}}\n", []string{"alt"}, nil},
		{"import", "...@other\n", nil, fstest.MapFS{"other.d2": {Data: []byte("svc.p.shape: port {side: left; marker: tab}\nsvc.q.shape: port {side: left; marker: tab}\n")}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), &d2compiler.CompileOptions{FS: tc.fs})
			require.NoError(t, err)
			g, err = d2oracle.Delete(g, tc.path, "svc.p.shape.side")
			require.NoError(t, err)
			require.Equal(t, &d2graph.PortOptions{Side: "auto", Marker: "tab"}, d2oracle.GetObj(g, tc.path, "svc.p").Port)
			g, err = d2oracle.Delete(g, tc.path, "svc.p.shape.marker")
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
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader("svc.p.shape: port {side: left}\nsvc.p.shape.marker: tab\nclient -> svc.p\n"), nil)
	require.NoError(t, err)
	shape := d2target.ShapeRectangle
	g, err = d2oracle.Set(g, nil, "svc.p.shape", nil, &shape)
	require.NoError(t, err)
	require.Nil(t, g.Edges[0].Dst.Port)
	require.Equal(t, "svc.p.shape: rectangle\n\nclient -> svc.p\n", d2format.Format(g.AST))
}
