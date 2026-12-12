package d2talalayout

import (
	"context"
	"strings"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/d2layouts"
	"github.com/d2lang/d2/lib/textmeasure"
)

// layoutFixture runs a single-board diagram through TALA. These tests exercise
// internal passes and cannot import d2lib, which now depends on TALA.
func layoutFixture(ctx context.Context, source string, layout d2graph.LayoutGraph) (*d2target.Diagram, *d2graph.Graph, error) {
	g, _, err := d2compiler.Compile("", strings.NewReader(source), &d2compiler.CompileOptions{Context: ctx})
	if err != nil {
		return nil, nil, err
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		return nil, nil, err
	}
	if err := g.ApplyTheme(d2themescatalog.NeutralDefault.ID); err != nil {
		return nil, nil, err
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		return nil, nil, err
	}
	if err := d2layouts.LayoutNested(ctx, g, d2layouts.NestedGraphInfo(g.Root), layout, RouteEdges); err != nil {
		return nil, nil, err
	}
	d, err := d2exporter.Export(ctx, g, nil, nil)
	return d, g, err
}
