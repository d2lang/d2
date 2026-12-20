package d2talalayout

import (
	"slices"
	"testing"
)

func TestSelectInterfaceAnchorSeedsNeverIncludesUnconfiguredZero(t *testing.T) {
	cases := []struct {
		name          string
		seeds         []int64
		incumbentSeed int64
		placementSeed int64
		want          []int64
	}{
		{
			name:          "single configured seed ignores zeroed incumbent seed",
			seeds:         []int64{42},
			incumbentSeed: 0,
			placementSeed: 42,
			want:          []int64{42},
		},
		{
			name:          "multi-seed falls back to placementSeed first when incumbent zeroed",
			seeds:         []int64{1, 2, 3, 4},
			incumbentSeed: 0,
			placementSeed: 3,
			want:          []int64{3, 1, 2},
		},
		{
			name:          "prefers configured incumbentSeed over placementSeed",
			seeds:         []int64{1, 2, 3},
			incumbentSeed: 2,
			placementSeed: 1,
			want:          []int64{2, 1, 3},
		},
		{
			name:          "allows seed 0 when explicitly configured",
			seeds:         []int64{0, 5},
			incumbentSeed: 0,
			placementSeed: 5,
			want:          []int64{0, 5},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := selectInterfaceAnchorSeeds(tc.seeds, tc.incumbentSeed, tc.placementSeed)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("selectInterfaceAnchorSeeds(%v, %d, %d) = %v, want %v",
					tc.seeds, tc.incumbentSeed, tc.placementSeed, got, tc.want)
			}
		})
	}
}
