package geo

import (
	"math"
	"testing"
)

// The last bit must not depend on whether the machine has a fused
// multiply-add. The standard library's Hypot gives other values on arm64.
func TestHypotSameOnEveryMachine(t *testing.T) {
	for _, tc := range []struct{ x, y, want float64 }{
		{27, 42, 0x1.8f708a1d25d96p+05},
		{-167, 233, 0x1.1eaac411758c2p+08},
		{209, -216, 0x1.2c8fa6fe4c5c1p+08},
		{3, 4, 5},
		{0, 0, 0},
		{0, -7, 7},
		{math.Inf(-1), 1, math.Inf(1)},
	} {
		if got := Hypot(tc.x, tc.y); got != tc.want {
			t.Errorf("Hypot(%v, %v) = %x, want %x", tc.x, tc.y, got, tc.want)
		}
	}
}
