package d2talalayout

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestTrialGroupsSplitWorkers(t *testing.T) {
	for workers := 1; workers <= 5; workers++ {
		for n := 2; n <= 5; n++ {
			ctx := context.WithValue(t.Context(), trialWorkersKey{}, workers)
			seen := make([]int, n)
			ran := runTrialGroups(ctx, n, func(child context.Context, i int) {
				seen[i] += child.Value(trialWorkersKey{}).(int)
			})
			if ran != (seedsRunConcurrently && workers >= 2) {
				t.Fatalf("%d workers, %d trials: ran=%v", workers, n, ran)
			}
			if ran {
				for i, got := range seen {
					want := max(1, (workers+n-1-i)/n)
					if got != want {
						t.Fatalf("%d workers, %d trials: trial %d got %d slots, want %d", workers, n, i, got, want)
					}
				}
			}
		}
	}
}

func TestHierarchyTrialsAcrossWorkerCounts(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{
		"layout: hierarchical\n" + keywordOrderTrialLinks[0],
		`layout: hierarchical
entry -> service
service -> a -> sink
service -> b -> sink
service -> c -> sink
service -> d -> sink
service -> e -> sink
service -> f -> sink
service -> g -> sink
service -> h -> sink
a -> f
b -> g
c -> h
d -> e
`,
	} {
		var baseline []byte
		for _, workers := range []int{1, 2, 3, 5} {
			g, _, err := d2compiler.Compile("", strings.NewReader(source), nil)
			if err != nil {
				t.Fatal(err)
			}
			if err = g.SetDimensions(nil, ruler, nil, nil); err != nil {
				t.Fatal(err)
			}
			if err = Layout(t.Context(), g, &Options{Seeds: []int64{1, 2, 3, 4, 5}, MaxConcurrency: workers}); err != nil {
				t.Fatal(err)
			}
			got := snapshotD2Graph(t, g).serialized
			if workers == 1 {
				baseline = got
			} else if !bytes.Equal(baseline, got) {
				t.Fatalf("drawing changed with %d workers", workers)
			}
		}
	}
}
