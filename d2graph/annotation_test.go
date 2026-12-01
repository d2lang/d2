package d2graph_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestSetAnnotationDimensionsPropagatesMarkdownErrorWithRuler(t *testing.T) {
	t.Parallel()

	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}

	makeGraph := func(note string) *d2graph.Graph {
		g := d2graph.NewGraph()
		obj := g.Root.EnsureChild([]d2ast.String{d2ast.FlatUnquotedString("a")})
		obj.Annotation = &d2graph.Annotation{
			Label: d2graph.Scalar{Value: note},
		}
		return g
	}

	// When a ruler is available, invalid native Markdown SVG HTML must surface
	// instead of silently falling back to heuristic dimensions.
	g := makeGraph("hello <script>alert(1)</script> world")
	err = g.SetDimensions(nil, ruler, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "does not support HTML element <script>") {
		t.Fatalf("SetDimensions with ruler = %v, want unsupported <script> error", err)
	}

	// Board caption and edge annotations must also surface errors with a ruler.
	captionGraph := d2graph.NewGraph()
	captionGraph.Root.Annotation = &d2graph.Annotation{
		Label: d2graph.Scalar{Value: `<iframe src="x"></iframe>`},
	}
	err = captionGraph.SetDimensions(nil, ruler, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "does not support HTML element <iframe>") {
		t.Fatalf("caption SetDimensions with ruler = %v, want unsupported <iframe> error", err)
	}

	edgeGraph := d2graph.NewGraph()
	edge, err := edgeGraph.Root.Connect(
		[]d2ast.String{d2ast.FlatUnquotedString("a")},
		[]d2ast.String{d2ast.FlatUnquotedString("b")},
		false, true, "",
	)
	if err != nil {
		t.Fatal(err)
	}
	edge.Annotation = &d2graph.Annotation{
		Label: d2graph.Scalar{Value: `<svg></svg>`},
	}
	err = edgeGraph.SetDimensions(nil, ruler, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "does not support HTML element <svg>") {
		t.Fatalf("edge SetDimensions with ruler = %v, want unsupported <svg> error", err)
	}

	// Without a ruler, unmeasured annotations fall back to heuristic estimation
	// when other texts are pre-measured.
	valid := makeGraph("**hot** path")
	shapeText := valid.Objects[0].Text()
	shapeText.Dimensions = *d2target.NewTextDimensions(20, 20)
	if err := valid.SetDimensions([]*d2target.MText{shapeText}, nil, nil, nil); err != nil {
		t.Fatalf("SetDimensions without ruler = %v, want nil", err)
	}
	if valid.Objects[0].Annotation.LabelDimensions.Width <= 0 || valid.Objects[0].Annotation.LabelDimensions.Height <= 0 {
		t.Fatalf("heuristic annotation dimensions = %+v, want positive", valid.Objects[0].Annotation.LabelDimensions)
	}
}
