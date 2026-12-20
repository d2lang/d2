package d2lib

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/util-go/go2"
)

func TestStandaloneSequencePadding(t *testing.T) {
	const sequence = "shape: sequence-diagram\na -> b: call"
	for _, tc := range []struct {
		name, input string
		override    *int64
		want        int64
	}{
		{"default", sequence, nil, 24},
		{"source", "vars.d2-config.pad: 0\n" + sequence, nil, 0},
		{"explicit", "vars.d2-config.pad: 8\n" + sequence, go2.Pointer(int64(100)), 100},
		{"ordinary", "a -> b", nil, 100},
		{"nested", "s: {" + sequence + "}", nil, 100},
		{"legacy", "shape: sequence_diagram\na -> b: call", nil, 100},
		{"multiple boards", sequence + "\nlayers: {map: {a -> b}}", nil, 100},
		{"shared canvas", sequence + "\nsteps: {more: {b -> a: reply}}", nil, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, err := Compile(t.Context(), tc.input, &CompileOptions{LayoutFunc: d2talalayout.DefaultLayout, Pad: tc.override})
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == 100 && tc.override == nil && d.Config.Pad != nil {
				t.Fatalf("unexpected padding override %d", *d.Config.Pad)
			}
			got, err := d2svg.Render(d, nil)
			if err != nil {
				t.Fatal(err)
			}
			explicit, err := d2svg.Render(d, &d2svg.RenderOpts{Pad: &tc.want})
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(explicit) {
				t.Fatalf("implicit rendering differs from pad=%d", tc.want)
			}
		})
	}
}
