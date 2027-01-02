package channels

import (
	"cmp"
	"math/rand/v2"

	"github.com/d2lang/d2/internal/xsort"
)

// Relax all the layers together. Neighbor averaging discourages long
// horizontal steps. Removing the mean on each row keeps an entire layer
// from moving as a unit. Sifting then uses exact crossing counts.
func (p *plan) relaxRows(rows []*row, seed int) error {
	// On a wide row, two tightly connected regions can be dozens of
	// hops apart. Let the order diffuse farther before sorting. Each
	// round is linear in the graph, unlike the pairwise sweeps.
	rounds := int64(24)
	if len(p.links) > 300 {
		rounds = 192
	}
	if err := p.guard.Add(rounds * int64(3*len(p.cells)+2*len(p.links))); err != nil {
		return err
	}
	if seed > 0 {
		// Use the same set of starting positions across configurations.
		// This stream is local to the ordering step.
		gen := rand.NewPCG(uint64(seed), 1)
		for i := range p.cells {
			p.cells[i].key = float64(int32(gen.Uint64() >> 32))
		}
	}
	for range rounds {
		for _, r := range rows {
			mean := 0.
			for _, v := range r.cells {
				sum := 0.
				for _, l := range v.before {
					sum += l.a.key
				}
				for _, l := range v.after {
					sum += l.b.key
				}
				v.target = v.key + sum/float64(max(1, len(v.before)+len(v.after)))
				mean += v.target
			}
			mean /= float64(len(r.cells))
			for _, v := range r.cells {
				v.target -= mean
			}
		}
		for _, r := range rows {
			for _, v := range r.cells {
				v.key = v.target
			}
		}
	}
	for _, r := range rows {
		xsort.Func(r.cells, func(a, b *cell) int {
			if a.group != b.group {
				return a.group - b.group
			}
			if d := cmp.Compare(a.target, b.target); d != 0 {
				return d
			}
			return a.order - b.order
		})
	}
	p.root.index(0, 1)
	return nil
}
