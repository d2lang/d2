package d2compiler_test

import (
	"testing"

	"github.com/d2lang/d2/d2graph"
)

func checkBoardLink(t *testing.T, link *d2graph.Scalar, want string) {
	t.Helper()
	if link == nil || link.Value != want {
		t.Errorf("link = %v, want %q", link, want)
	}
}

func TestImportedContainerLinks(t *testing.T) {
	t.Parallel()
	// The outer and inner files both use links on the board that imports them.
	g := compileImplicit(t, `...@first
layers.C: {a}
layers.D: {
  outer: @second
  layers.C: {b}
}`, map[string]string{
		"first.d2":  `outer: { ...@second; y.link: layers.C }`,
		"second.d2": `inner: { z.link: layers.C; z -> q: {link: layers.C} }`,
	})
	for _, board := range []*d2graph.Graph{g, g.GetBoard("D")} {
		want := "root.layers.C"
		if board != g {
			want = "root.layers.D.layers.C"
		}
		checkBoardLink(t, findObject(t, board, "outer.inner.z").Link, want)
		checkBoardLink(t, board.Edges[0].Link, want)
	}
	checkBoardLink(t, findObject(t, g, "outer.y").Link, "root.layers.C")
}

func TestImportPreservesExistingPaths(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `layers.D: {
  local: {link: layers.C; icon: local.svg}
  ...@one/part
  ...@two/part
  layers.C: {inside}
}
layers.C: {outside}`, map[string]string{
		"one/part.d2": `first: {link: _.layers.C; shape: image {src: ./first.png}}`,
		"two/part.d2": `second.icon: second.svg
scenarios.next: {more}`,
	})
	d := g.GetBoard("D")
	for _, board := range []*d2graph.Graph{d, d.GetBoard("next")} {
		checkBoardLink(t, findObject(t, board, "local").Link, "root.layers.D.layers.C")
		checkBoardLink(t, findObject(t, board, "first").Link, "root.layers.C")
		for id, want := range map[string]string{"local": "local.svg", "first": "one/first.png", "second": "two/second.svg"} {
			if icon := findObject(t, board, id).Icon; icon == nil || icon.Path != want {
				t.Errorf("%s icon = %v, want %q", id, icon, want)
			}
		}
	}
}

func TestImportedBoardLinkVariable(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `vars.target: C
vars.remote: https://example.org/image.svg
layers.D: {
  outer: @assets/part
  layers.C: {inside}
  scenarios.next: {more}
}
layers.C: {outside}`, map[string]string{
		"assets/part.d2": `z.link: layers.${target}
z.icon: ./${target}.svg
z -> q: {link: _.layers.${target}}
local.link: root.layers.${target}
remote.icon: ${remote}
file.link: ./${target}.html`,
	})
	d := g.GetBoard("D")
	for _, board := range []*d2graph.Graph{d, d.GetBoard("next")} {
		z := findObject(t, board, "outer.z")
		checkBoardLink(t, z.Link, "root.layers.D.layers.C")
		if z.Icon == nil || z.Icon.Path != "assets/C.svg" {
			t.Errorf("icon = %v, want assets/C.svg", z.Icon)
		}
		if icon := findObject(t, board, "outer.remote").Icon; icon == nil || icon.String() != "https://example.org/image.svg" {
			t.Errorf("unexpected remote icon %v", icon)
		}
		checkBoardLink(t, board.Edges[0].Link, "root.layers.C")
		checkBoardLink(t, findObject(t, board, "outer.local").Link, "root.layers.D.layers.C")
		checkBoardLink(t, findObject(t, board, "outer.file").Link, "./C.html")
	}
}

func TestSelectedImportLinks(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `layers.D: {
  box: @lib/part.item
  copy.link: @lib/part.item.z.link
  copy.icon: @lib/part.item.z.icon
  layers.C: {inside}
}
layers.E: @lib/part.layers.old
layers.F: {...@lib/part.layers.old}
layers.C: {outside}`, map[string]string{
		"lib/part.d2": `item: {z.link: layers.C; z.icon: z.svg}
layers.old: {z.link: layers.C; up.link: _.layers.C; layers.C: {inside}}`,
	})
	for _, id := range []string{"box.z", "copy"} {
		z := findObject(t, g.GetBoard("D"), id)
		checkBoardLink(t, z.Link, "root.layers.D.layers.C")
		if z.Icon == nil || z.Icon.Path != "lib/z.svg" {
			t.Errorf("icon = %v, want lib/z.svg", z.Icon)
		}
	}
	for _, id := range []string{"E", "F"} {
		board := g.GetBoard(id)
		checkBoardLink(t, findObject(t, board, "z").Link, "root.layers."+id+".layers.C")
		checkBoardLink(t, findObject(t, board, "up").Link, "root.layers.C")
	}
}

func TestImportedLinkAliases(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `layers.D: @assets/part`, map[string]string{
		"assets/part.d2": `vars.jump: {link: layers.C; icon: jump.svg}
a: ${jump}
b: ${jump}
layers.C: {inside}`,
	})
	for _, id := range []string{"a", "b"} {
		obj := findObject(t, g.GetBoard("D"), id)
		checkBoardLink(t, obj.Link, "root.layers.D.layers.C")
		if obj.Icon == nil || obj.Icon.Path != "assets/jump.svg" {
			t.Errorf("%s icon = %v, want assets/jump.svg", id, obj.Icon)
		}
	}
}

func TestBoardGroupImportLinks(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"layers: @boards", "layers: {...@boards}", "layers: @module.layers"} {
		t.Run(source, func(t *testing.T) {
			const boards = `start: {go.link: _.layers.end}; end: {done}`
			g := compileImplicit(t, source, map[string]string{
				"boards.d2": boards,
				"module.d2": "layers: {" + boards + "}",
			})
			checkBoardLink(t, findObject(t, g.GetBoard("start"), "go").Link, "root.layers.end")
		})
	}
}

func TestBoardLinkDeclarationScope(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `layers.D: {root: {go: {link: layers.C}}; layers.C: {inside}}
layers.D.dotted.link: layers.C
layers.C: {outside}`, nil)
	for _, id := range []string{"root.go", "dotted"} {
		checkBoardLink(t, findObject(t, g.GetBoard("D"), id).Link, "root.layers.D.layers.C")
	}
}
