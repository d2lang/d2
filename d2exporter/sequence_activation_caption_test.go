package d2exporter_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/d2scenebuild"
)

func TestSequenceOutsideCaptionAcrossActivation(t *testing.T) {
	const src = `shape: sequence-diagram
style.fill: transparent
Shop; Bank: Alice {shape: person}; ERP
Shop -> Bank.hold: Confirm
Bank.event: Awaiting approval {shape: person}
Bank.again: {shape: actor}
Bank.note: Remove after sixty seconds {shape: page; label.near: outside-bottom-center}
ERP.note: {shape: page}
Bank.hold -> Shop: Confirmed
Shop -> Bank.audit: Audit
Bank.status: Verified {shape: diamond}
Bank.audit -> Shop: Done
`
	d, err := compile(t.Context(), src)
	require.NoError(t, err)
	for _, sketch := range []bool{false, true} {
		_, bars := d.SequenceLabelGaps(sketch, nil)
		require.Len(t, bars, 1, "an inside event label should not cut the later activation on the same lifeline")
		require.Len(t, bars["Bank.hold"], 3)
		out, err := d2svg.Render(d, &d2svg.RenderOpts{Sketch: &sketch})
		require.NoError(t, err)
		require.Regexp(t, `mask="url\(#[^"]+-activation-[^"]+\)"`, string(out))
		doc, err := d2scenebuild.Build(t.Context(), d, d2scenebuild.Options{
			Sketch:       sketch,
			SketchBudget: d2scenebuild.SketchBudget{MaxOperationSets: 1000, MaxOperations: 10000, MaxPathCommands: 10000},
		})
		require.NoError(t, err)
		var visit func(*d2scene.Node)
		var mask *d2scene.Mask
		visit = func(n *d2scene.Node) {
			for _, child := range n.Children {
				if child.ID == "Bank.hold" {
					mask = n.Mask
				}
				visit(child)
			}
		}
		visit(doc.Root)
		require.NotNil(t, mask)
		require.Len(t, mask.Root.Children, 4, "one backing and three caption cutouts")
		for i, gap := range bars["Bank.hold"] {
			box := mask.Root.Children[i+1].Primitive.(d2scene.Rect).Box
			require.Equal(t, d2scene.Box{X: gap.TopLeft.X, Y: gap.TopLeft.Y, Width: gap.Width, Height: gap.Height}, box)
		}
	}
}
