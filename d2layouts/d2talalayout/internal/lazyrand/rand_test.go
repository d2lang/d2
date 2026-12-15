package lazyrand

import (
	"math"
	"math/rand"
	"testing"
)

func TestSeededStream(t *testing.T) {
	for _, seed := range []int64{0, 1, 2, 3, 37, -1, math.MaxInt64, math.MinInt64} {
		a, b := New(seed), rand.New(rand.NewSource(seed))
		for i := range 1500 {
			if i == 700 {
				a.Seed(seed + 1)
				b.Seed(seed + 1)
			}
			if a.Int63() != b.Int63() || a.Uint64() != b.Uint64() || a.Float64() != b.Float64() || a.Intn(33) != b.Intn(33) {
				t.Fatalf("seed %d at draw group %d", seed, i)
			}
		}
	}
}

func TestIndependentStreams(t *testing.T) {
	a, b := New(5), New(5)
	first := a.Int63()
	_ = a.Int63()
	if b.Int63() != first {
		t.Fatal("the two streams shared state")
	}
}
