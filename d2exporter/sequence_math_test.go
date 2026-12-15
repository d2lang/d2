package d2exporter_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2svg"
)

func TestSequenceFormulaBackdrop(t *testing.T) {
	const start = "shape: sequence-diagram\n"
	const span = "App; Cache; Bank\nCache.sync: {style.fill: slategray; width: 70}\nApp -> Cache.sync: Start\n"
	const caption = "App -> Bank: |latex x^2 + y^2 = z^2 |"
	const end = "\nCache.sync -> App: Done"
	for _, tc := range []struct{ name, source, expected string }{
		{"over activation", start + span + caption + end, "edge-label-wash"},
		{"explicit", start + caption + " {style.fill: lightgreen}", `fill="lightgreen"`},
		{"inline", start + "shape.numbered: inline\n" + caption + " {style.fill: lightgreen}", `fill="lightgreen"`},
		{"transparent", start + span + caption + " {style.fill: transparent}" + end, ""},
		{"unobstructed", start + caption, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := compile(t.Context(), tc.source)
			require.NoError(t, err)
			for _, c := range d.Connections {
				if c.Language == "latex" {
					require.Equal(t, tc.expected != "", c.Fill != "")
				}
			}
			svg, err := d2svg.Render(d, nil)
			require.NoError(t, err)
			if tc.expected != "" {
				require.Contains(t, string(svg), tc.expected)
			}
		})
	}
}
