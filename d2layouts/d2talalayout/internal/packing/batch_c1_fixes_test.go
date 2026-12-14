package packing

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func TestBinPackBoxOverlapsHierarchyDetectsAllCornerAndStraddleOverlaps(t *testing.T) {
	boxes := []binPackHierarchyBox{
		{topLeft: geo.Point{X: 100, Y: 100}, bottomRight: geo.Point{X: 200, Y: 200}},
	}
	guard, err := limits.NewWorkGuard(context.Background(), "TestBinPackBoxOverlapsHierarchy", 1000)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		tl   geo.Point
		br   geo.Point
		want bool
	}{
		{
			name: "top-right corner inside hierarchy",
			tl:   geo.Point{X: 50, Y: 150},
			br:   geo.Point{X: 150, Y: 250},
			want: true,
		},
		{
			name: "bottom-left corner inside hierarchy",
			tl:   geo.Point{X: 150, Y: 50},
			br:   geo.Point{X: 250, Y: 150},
			want: true,
		},
		{
			name: "cross-straddling with all four corners outside",
			tl:   geo.Point{X: 50, Y: 120},
			br:   geo.Point{X: 250, Y: 180},
			want: true,
		},
		{
			name: "surrounding hierarchy completely",
			tl:   geo.Point{X: 50, Y: 50},
			br:   geo.Point{X: 250, Y: 250},
			want: true,
		},
		{
			name: "disjoint to the left",
			tl:   geo.Point{X: 0, Y: 100},
			br:   geo.Point{X: 99, Y: 200},
			want: false,
		},
		{
			name: "disjoint below",
			tl:   geo.Point{X: 100, Y: 201},
			br:   geo.Point{X: 200, Y: 250},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := binPackBoxOverlapsHierarchy(boxes, tc.tl, tc.br, guard)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("binPackBoxOverlapsHierarchy(%v..%v) = %v, want %v", tc.tl, tc.br, got, tc.want)
			}
		})
	}
}
