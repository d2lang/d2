package d2lib

import (
	"os"
	"testing"
)

// BenchmarkCompileLayoutCorpus runs the public Go compile API on the same on-disk inputs
// as the packed-browser benchmark. It includes parsing, text measurement and layout,
// and excludes CLI startup, reading the source file and SVG rendering.
func BenchmarkCompileLayoutCorpus(b *testing.B) {
	for _, tc := range []struct{ name, path string }{
		{"shared-source", "../d2layouts/d2talalayout/testdata/shared-source.d2"},
		{"shared-target", "../d2layouts/d2talalayout/testdata/shared-target.d2"},
		{"flipt", "../docs/examples/flipt/input.d2"},
		{"twitter", "../docs/examples/twitter/in.d2"},
		{"japan-grid", "../docs/examples/japan-grid/japan.d2"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			data, err := os.ReadFile(tc.path)
			if err != nil {
				b.Fatal(err)
			}
			source := string(data)
			ctx := b.Context()
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := Compile(ctx, source, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
