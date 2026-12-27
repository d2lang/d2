package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
)

func TestEndpointFilterPaths(t *testing.T) {
	t.Parallel()
	const edges = `vars.place: Api.East
"API.East" -> X: flat
API.East -> Y: nested
API."East.US" -> Z: region
`
	for _, tc := range []struct{ filter, want string }{
		{`&src: api.east`, "nested"},
		{`&src: "api.east"`, "flat"},
		{`&src: 'API.EAST'`, "flat"},
		{`&src: api\.east`, "flat"},
		{`&src: api."east.us"`, "region"},
		{`&src: api.east\.us`, "region"},
		{`&src: ${place}`, "nested"},
		{`&src: "${place}"`, "flat"},
		{`&src: api.east; !&src: "api.east"`, "nested"},
		{`&dst: x`, "flat"},
	} {
		t.Run(tc.filter, func(t *testing.T) {
			src := edges + `(** -> **)[*]: {` + tc.filter + `; style.stroke: red}`
			ast, err := d2parser.Parse("in.d2", strings.NewReader(src), nil)
			require.NoError(t, err)
			for _, input := range []string{src, d2format.Format(ast)} {
				g := compileImplicit(t, input, nil)
				var got []string
				for _, edge := range g.Edges {
					if edge.Style.Stroke != nil {
						got = append(got, edge.Label.Value)
					}
				}
				require.Equal(t, []string{tc.want}, got, input)
			}
		})
	}
}

func TestEndpointFilterDeletion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ edges, filter, remaining string }{
		{`"api.east" -> X: flat; api.east -> Y: nested`, `&src: API.EAST`, "flat"},
		{`X -> "api.east": flat; Y -> api.east: nested`, `&dst: "api.east"`, "nested"},
		{`box: {a -> b: local}; a -> b: outer`, `&src: BOX.A; &dst: Box.B`, "outer"},
	} {
		g := compileImplicit(t, tc.edges+"\n(** -> **)[*]: null {"+tc.filter+"}", nil)
		require.Len(t, g.Edges, 1)
		require.Equal(t, tc.remaining, g.Edges[0].Label.Value)
	}
}

func TestFilterClassReferences(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `classes.Hot.style.fill: red
api: Gateway {class: hot; link: https://example.org/Case}
api -> db
*: {&class: HOT; style.stroke: blue}
*: {&label: gateway; style.fill: green}
*: {&link: https://example.org/case; style.fill: green}
(* -> *)[*]: {&src.class: Hot; style.stroke: blue}`, nil)
	api := g.Root.Children["api"]
	require.Equal(t, "red", api.Style.Fill.Value)
	require.NotNil(t, api.Style.Stroke)
	require.Equal(t, "blue", api.Style.Stroke.Value)
	require.NotNil(t, g.Edges[0].Style.Stroke)
	require.Equal(t, "blue", g.Edges[0].Style.Stroke.Value)
}

func TestEndpointFilterContradictions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		other         string
		contradiction bool
	}{
		{`"api.east"`, false},
		{`API.East`, true},
		{`api.east`, true},
	} {
		src := `"api.east" -> X; api.east -> Y
(** -> **)[*]: {&src: api.east; !&SRC: ` + tc.other + `; style.stroke: red}`
		report, err := d2compiler.Validate("in.d2", strings.NewReader(src), nil)
		require.NoError(t, err)
		var found bool
		for _, d := range report.Diagnostics {
			if d.Code == "contradictory-glob-filters" {
				found = true
			}
		}
		require.Equal(t, tc.contradiction, found, tc.other)
	}
}
