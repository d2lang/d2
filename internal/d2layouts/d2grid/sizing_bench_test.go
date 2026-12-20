package d2grid

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// BenchmarkGridPlacement times placement of premeasured shapes. Include
// resetting the measurements. A reused grid must not start with stretched cells.
func BenchmarkGridPlacement(b *testing.B) {
	for _, n := range []int{100, 1000, 10000} {
		for _, test := range []struct {
			name                string
			mapped, sized, grow bool
		}{
			{"Auto", false, false, false},
			{"Mapped", true, false, false},
			{"Shares", false, true, false},
			{"MappedShares", true, true, false},
			{"Fill", false, true, true},
		} {
			b.Run(fmt.Sprintf("%s/%d", test.name, n), func(b *testing.B) {
				g := d2graph.NewGraph()
				root := g.Root
				root.Layout = &d2graph.Scalar{Value: d2target.LayoutGrid}
				root.Box = &geo.Box{}
				columns := 20
				if test.mapped {
					root.GridMap = make(map[string]d2graph.GridArea, n)
					columns *= 2
				}
				root.GridColumns = &d2graph.Scalar{Value: strconv.Itoa(columns)}
				root.GridRows = &d2graph.Scalar{Value: strconv.Itoa(n / 20)}
				if test.sized {
					root.GridSizing = &d2graph.GridSizing{Widths: make(d2graph.GridTracks, columns), Heights: d2graph.GridTracks{1}}
					for i := range columns {
						root.GridSizing.Widths[i] = i%3 + 1
					}
				}
				if test.grow {
					g.RootLevel = 1
					root.WidthAttr = &d2graph.Scalar{Value: "8192"}
				}
				for i := range n {
					id := "n" + strconv.Itoa(i)
					cell := &d2graph.Object{Graph: g, Parent: root, ID: id, IDVal: id, Box: &geo.Box{}}
					root.ChildrenArray = append(root.ChildrenArray, cell)
					if test.mapped {
						root.GridMap[id] = d2graph.GridArea{Column: 2 * (i % 20), Columns: 2, Row: i / 20, Rows: 1}
					}
				}
				g.Objects = root.ChildrenArray
				ctx := b.Context()
				b.ReportAllocs()
				for b.Loop() {
					for i, cell := range g.Objects {
						cell.Width, cell.Height = float64(40+i%53), float64(30+i%29)
					}
					if err := Layout(ctx, g); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
