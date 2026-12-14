package routing

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestDistanceToBoundary(t *testing.T) {
	a := NewOVGNode(geo.NewPoint(0, 0))
	b := layoutgraph.NewNode(1, 1, 1)
	b.TopLeft = geo.NewPoint(6, 0)
	assert.Equal(t, 6.0, a.distanceToBoundary(b))

	a.Point = geo.NewPoint(10, 10)
	b.TopLeft = geo.NewPoint(5, 6)
	assert.Equal(t, 5.0, a.distanceToBoundary(b))
}

func TestAddEdge(t *testing.T) {
	n1 := NewOVGNode(geo.NewPoint(0, 0))
	n2 := NewOVGNode(geo.NewPoint(1, 1))
	e := NewOVGEdge(n1, n2)

	n1.addEdge(e)

	assert.Equal(t, 1, len(n1.Edges))
	assert.Equal(t, 0, len(n2.Edges))
}

func TestAdjacent(t *testing.T) {
	n1 := NewOVGNode(geo.NewPoint(0, 0))
	n2 := NewOVGNode(geo.NewPoint(1, 1))
	e := NewOVGEdge(n1, n2)

	assert.Equal(t, n2, n1.adjacent(e))
	assert.Equal(t, n1, n2.adjacent(e))
}

func TestPortDirectionsForObstacleWithoutOwnerAreUnrestricted(t *testing.T) {
	n := NewOVGNode(geo.NewPoint(0, 0))
	owner := layoutgraph.NewNode(1, 10, 10)

	directions := n.portDirectionsForObstacle(owner)
	assert.Zero(t, directions)
	assert.True(t, directions.any(func(direction geo.Orientation) bool {
		return direction == geo.NONE
	}))
}

func TestPortStepMatchesEachRepresentedDirection(t *testing.T) {
	// Include combinations of rounded ports, unknown bits, and empty metadata.
	for mask := 0; mask <= math.MaxUint16; mask++ {
		directions := portDirectionSet(mask)
		for _, dx := range []float64{-1, 0, 1, math.NaN()} {
			for _, dy := range []float64{-1, 0, 1, math.NaN()} {
				for _, overlap := range []bool{false, true} {
					want := directions.any(func(direction geo.Orientation) bool {
						switch direction {
						case geo.Top:
							return dy < 0 || overlap && dy != 0
						case geo.Bottom:
							return dy > 0 || overlap && dy != 0
						case geo.Left:
							return dx < 0 || overlap && dx != 0
						case geo.Right:
							return dx > 0 || overlap && dx != 0
						default:
							return true
						}
					})
					if directions.allowsStep(3, 4, 3+dx, 4+dy, overlap) != want {
						t.Fatalf("mask %#x, delta (%g,%g), overlap %t: want %t", mask, dx, dy, overlap, want)
					}
				}
			}
		}
	}
}
