package d2talalayout_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/lib/textmeasure"
)

// One of the independently laid out data centers in the five-board
// reproduction of #3617. Each host has three shared destinations.
func hierarchicalSite(hosts int) string {
	var src strings.Builder
	src.WriteString("layout: hierarchical\nSite.Edge.VPN -> Site.Edge.LB\n")
	for i := 1; i <= hosts; i++ {
		host := "Site.Host" + strconv.Itoa(i)
		fmt.Fprintf(&src, "Site.Edge.LB -> %s.Web -> %s.API\n", host, host)
		for _, dst := range []string{"Data.DB", "Data.Cache", "Ops.Logs"} {
			fmt.Fprintf(&src, "%s.API -> Site.%s\n", host, dst)
		}
	}
	src.WriteString("Site.Data.DB -> Site.Data.Backup: nightly\nSite.Ops.Monitor -> Site.Data.DB\n")
	return src.String()
}

// BenchmarkLayoutLatency measures the public TALA layout call, including
// routing, seed selection and refinement. Each iteration uses a fresh graph.
// Parsing and measuring the input and rendering the output are excluded.
func BenchmarkLayoutLatency(b *testing.B) {
	chain := func(n int) string {
		nodes := make([]string, n)
		for i := range nodes {
			nodes[i] = "n" + strconv.Itoa(i)
		}
		return strings.Join(nodes, " -> ")
	}
	var nested strings.Builder
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&nested, "zone%d.service%d -> zone%d.service%d\n", i/4, i, (i+1)/4, i+1)
		fmt.Fprintf(&nested, "zone%d.service%d -> data.db%d\n", i/4, i, i%3)
	}

	for _, diagram := range []struct{ name, source string }{
		{"chain-10", chain(10)},
		{"chain-100", chain(100)},
		{"nested-services", nested.String()},
		{"hierarchical-site-3", hierarchicalSite(3)},
		{"hierarchical-site-16", hierarchicalSite(16)},
		{"hierarchical-site-204", hierarchicalSite(204)},
	} {
		for _, mode := range []struct {
			name string
			opts *d2talalayout.Options
		}{
			{"default", nil},
			{"seed-1", &d2talalayout.Options{Seeds: []int64{1}}},
		} {
			b.Run(diagram.name+"/"+mode.name, func(b *testing.B) {
				b.ReportAllocs()
				ctx := b.Context()
				ruler, err := textmeasure.NewRuler()
				if err != nil {
					b.Fatal(err)
				}
				for b.Loop() {
					b.StopTimer()
					g, _, err := d2compiler.Compile("", strings.NewReader(diagram.source), &d2compiler.CompileOptions{Context: ctx})
					if err != nil {
						b.Fatal(err)
					}
					if err := g.ApplyTheme(d2themescatalog.NeutralDefault.ID); err != nil {
						b.Fatal(err)
					}
					if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
						b.Fatal(err)
					}
					b.StartTimer()
					if err := d2talalayout.Layout(ctx, g, mode.opts); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
