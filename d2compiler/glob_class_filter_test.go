package d2compiler_test

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGlobFilterClassProperties(t *testing.T) {
	t.Parallel()
	const classes = `
classes.store: {shape: cylinder; style.fill: blue; label: storage}
classes.cache: {shape: oval; style.stroke: pink}
`
	const objects = `
db.class: store
direct: {shape: cylinder; style.fill: blue; label: storage}
override: custom {class: store; shape: rectangle; style.fill: red}
mixed.class: [cache; store]
other.class: [store; cache]
`
	const filters = `
*: {&shape: cylinder; &style.fill: blue; &label: storage; tooltip: matched}
*: {&shape: rectangle; style.bold: true}
*: {!&shape: cylinder; style.italic: true}
`
	for name, src := range map[string]string{
		"filters last":     classes + objects + filters,
		"filters first":    filters + objects + classes,
		"late assignments": "db; override; mixed; other\n" + filters + classes + objects,
		"glob defaults":    classes + objects + "*.shape: rectangle\n*.style.fill: yellow\n" + filters,
	} {
		t.Run(name, func(t *testing.T) {
			g := compileImplicit(t, src, nil)
			for _, id := range []string{"db", "direct", "mixed"} {
				o := findObject(t, g, id)
				require.NotNil(t, o.Tooltip, id)
				require.Equal(t, "matched", o.Tooltip.Value)
				require.Nil(t, o.Style.Bold, id)
				require.Nil(t, o.Style.Italic, id)
			}
			o := findObject(t, g, "override")
			require.Nil(t, o.Tooltip)
			require.NotNil(t, o.Style.Bold)
			require.NotNil(t, o.Style.Italic)
			other := findObject(t, g, "other")
			require.Nil(t, other.Tooltip)
			require.Nil(t, other.Style.Bold)
			require.NotNil(t, other.Style.Italic)
		})
	}
}

func TestGlobFilterClassEdges(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `
(* -> *)[*]: {&src.shape: cylinder; &dst.style.fill: red; &style.stroke: blue; tooltip: matched}
(* -> *)[*]: {&src.shape: rectangle; style.bold: true}
a -> b: {class: wire}
a -> b: {class: wire; style.stroke: pink}
a.class: db
b.class: app
classes.db.shape: cylinder
classes.app.style.fill: red
classes.wire.style.stroke: blue
`, nil)
	require.Len(t, g.Edges, 2)
	require.NotNil(t, g.Edges[0].Tooltip)
	require.Nil(t, g.Edges[1].Tooltip)
	for _, e := range g.Edges {
		require.Nil(t, e.Style.Bold)
	}
}

func TestGlobFilterClassScopes(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `
classes.db: @style
layers.x: {
  classes.db.style.stroke: purple
  a.class: ${roles}
  *: {&shape: cylinder; &style.stroke: purple; tooltip: matched}
}
vars.roles: [db]
b.class: db
*: {&shape: cylinder; &style.stroke: blue; tooltip: matched}
`, map[string]string{"style.d2": "shape: cylinder; style.stroke: blue"})
	require.NotNil(t, findObject(t, g, "b").Tooltip)
	require.NotNil(t, findObject(t, g.Layers[0], "a").Tooltip)
}

func TestGlobFilterClassOptionsAndLabels(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `
classes.tree: {layout: hierarchical; label: tree}
classes.direct.layout: hierarchical {orthogonal: false}
a.class: tree
b: custom {class: tree; layout.orthogonal: false}
c.class: direct
d: {class: direct; layout: auto}
*: {&layout.orthogonal: true; style.stroke: pink}
*: {&layout.orthogonal: false; style.fill: red}
*: {&label: tree; tooltip: named}
`, nil)
	require.NotNil(t, findObject(t, g, "a").Style.Stroke)
	require.NotNil(t, findObject(t, g, "a").Tooltip)
	require.Nil(t, findObject(t, g, "b").Tooltip)
	for _, id := range []string{"b", "c"} {
		require.NotNil(t, findObject(t, g, id).Style.Fill)
		require.Nil(t, findObject(t, g, id).Style.Stroke)
	}
	require.Nil(t, findObject(t, g, "d").Style.Fill)
}

func TestGlobFilterClassImportSite(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"service.d2": `classes.extra.shape: oval
api.class: ${role}
*: {&shape: cylinder; tooltip: matched}`,
	}
	g := compileImplicit(t, `
classes.store.shape: cylinder
vars.role: store
prod: @service
qa: @service
qa.api.shape: rectangle
layers.staging: @service
`, files)
	require.NotNil(t, findObject(t, g, "prod.api").Tooltip)
	require.Nil(t, findObject(t, g, "qa.api").Tooltip)
	require.NotNil(t, findObject(t, g.Layers[0], "api").Tooltip)
}

func TestGlobFilterClassEarlierWrites(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `
classes.store.shape: cylinder
prod: {vars.role: app; api.class: ${role}}
*: {&label: prod; vars.role: store}
prod.*: {&shape: cylinder; tooltip: matched}
`, nil)
	require.NotNil(t, findObject(t, g, "prod.api").Tooltip)
}

func TestGlobFilterClassPartialOverrides(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `
classes.tree: {layout: hierarchical; label: tree}
classes.position: {layout.orthogonal: false; label.near: outside-top-center}
a.class: [tree; position]
*: {&layout: hierarchical; &label: tree; &layout.orthogonal: false; tooltip: matched}
classes.pin: {shape: port; label: ""}
gateway: {
  p: {class: pin; shape.side: left}
  *: {&shape.icon: none; style.fill: green}
  *: {&shape.icon: square; style.stroke: pink}
}
`, nil)
	require.NotNil(t, findObject(t, g, "a").Tooltip)
	pin := findObject(t, g, "gateway.p")
	require.NotNil(t, pin.Style.Fill)
	require.Nil(t, pin.Style.Stroke)
}

func TestGlobFilterClassDefault(t *testing.T) {
	t.Parallel()
	for _, binding := range []string{`${role}`, `[${role}]`} {
		g := compileImplicit(t, `
classes.store.shape: cylinder
vars.role: store
*.class: `+binding+`
*: {&shape: cylinder; tooltip: matched}
a
b.shape: rectangle
`, nil)
		require.NotNil(t, findObject(t, g, "a").Tooltip)
		require.Nil(t, findObject(t, g, "b").Tooltip)
	}
}
