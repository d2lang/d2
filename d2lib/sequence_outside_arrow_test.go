package d2lib

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/util-go/go2"
)

// TALA routes an arrow into a nested sequence around its finished timeline.
func TestSequenceOutsideArrow(t *testing.T) {
	const table = "App -> orders: Insert\norders: {shape: sql-table; id: int}\n"
	files := fstest.MapFS{"attempt.d2": {Data: []byte("shape: edge-group\nApp -> API: Upload\nAPI.log: Save attempt {shape: page}")}}
	for _, tc := range []struct{ name, input string }{
		{"mirrored table", "layout: sequence {mirrored: true}\n" + table},
		{"table after a checkpoint", "layout: sequence\n" + table + "later: {shape: sequence-diagram-checkpoint}"},
		{"repeated table", "layout: sequence\n" + table + "orders.again: {shape: actor}"},
		{"note in an imported frame", "layout: sequence\nFirst: @attempt\nApp -> API: Check\nSecond: @attempt\nSecond.API.log.label: Save retry"},
		{"wait", "layout: sequence\nApp -> API: Order\nApp -- App: Retry in 5s"},
		{"unnumbered wait", "layout: sequence {numbered: false}\nApp -> API: Order\nApp -- App: Retry in 5s"},
	} {
		for from, src := range map[string]string{"shape": "Queue", "port": "Queue.out: {shape: port}\nQueue.out"} {
			t.Run(tc.name+" from a "+from, func(t *testing.T) {
				_, _, err := Compile(t.Context(), "Shop: {\n"+tc.input+"\n}\n"+src+" -> Shop.App", &CompileOptions{
					Layout:         go2.Pointer("tala"),
					LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil },
					RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
					FS:             files,
				})
				if err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// A port elsewhere on the board leaves the drawing of a nested sequence alone.
func TestSequenceBesidePort(t *testing.T) {
	const board = `Shop: {
  layout: sequence
  Bank; App; Store
  Pay: {
    shape: edge-group {branched: true}
    paid: {
      App -> Bank: Charge
      Bank.log: Save {shape: page}
    }
    declined: {Bank -> App: Refuse}
  }
  App -> Bank: Fetch {vertical-gap: 0}
  App -> Store: Fetch
  Bank -> App: Fresh {height: 160; vertical-gap: -100}
  Store -> App: Cached {height: 40; vertical-gap: 0; target-arrowhead: 1}
  App -> Store: Confirm {style.stroke-dash: 3}
  App -> Store: Part A {height: 160; vertical-gap: -100; label.near: outside-top-center}
  App -> Store: Part B {height: 40; label.near: outside-bottom-center}
  App.work -> Store: Ship
  App.work.link: https://example.com
}
Queue -> Bucket
`
	draw := func(input string) (parts []string) {
		diagram, _, err := Compile(t.Context(), input, &CompileOptions{
			Layout:         go2.Pointer("tala"),
			LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil },
			RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		origin := diagram.Shapes[slices.IndexFunc(diagram.Shapes, func(s d2target.Shape) bool { return s.ID == "Shop" })].Pos
		for _, s := range diagram.Shapes {
			if strings.HasPrefix(s.ID, "Shop.") {
				parts = append(parts, fmt.Sprint(s.ID, s.Pos.X-origin.X, s.Pos.Y-origin.Y, s.Width, s.Height, s.SequenceAppendixLeft))
			}
		}
		for _, c := range diagram.Connections {
			if strings.Contains(c.ID, "Shop.") {
				from, to := c.Route[0], c.Route[len(c.Route)-1]
				parts = append(parts, fmt.Sprint(c.ID, from.X-float64(origin.X), from.Y-float64(origin.Y), to.X-float64(origin.X), to.Y-float64(origin.Y), c.SequenceEndpointSide, c.SequenceReplyInset, c.SequenceLabelOffsetY))
			}
		}
		slices.Sort(parts)
		return parts
	}
	want, got := draw(board), draw(board+"Bucket.in: {shape: port}\nQueue -> Bucket.in")
	if !slices.Equal(want, got) {
		t.Fatalf("a port changed the sequence\nwithout: %s\nwith:    %s", strings.Join(want, "\n         "), strings.Join(got, "\n         "))
	}
}
