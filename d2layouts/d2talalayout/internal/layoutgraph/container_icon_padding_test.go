package layoutgraph

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestContainerPaddingDirectionalIconReserve(t *testing.T) {
	t.Parallel()

	base := float64(ContainerPadding)
	iconPad := float64(MaxIconSize + 2*label.PADDING)

	t.Run("unfixed icon reserves top band only", func(t *testing.T) {
		t.Parallel()
		g := NewGraph()
		c := NewNode(1, 300, 200)
		c.SetContainer(true)
		c.Icon = &Icon{}
		g.AddNewNodeToContainer(nil, c)

		pad := g.ContainerPadding(c, false)
		assert.Equal(t, iconPad, pad.Top())
		assert.Equal(t, base, pad.Bottom())
		assert.Equal(t, base, pad.Left())
		assert.Equal(t, base, pad.Right())
	})

	t.Run("fixed inside icons reserve only their own side except centered icon", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name     string
			pos      label.Position
			wantTop  float64
			wantBot  float64
			wantLeft float64
			wantRgt  float64
		}{
			{"top-left", label.InsideTopLeft, iconPad, base, base, base},
			{"bottom-center", label.InsideBottomCenter, base, iconPad, base, base},
			{"middle-left", label.InsideMiddleLeft, base, base, iconPad, base},
			{"middle-right", label.InsideMiddleRight, base, base, base, iconPad},
			{"center-center", label.InsideMiddleCenter, iconPad, iconPad, iconPad, iconPad},
			{"outside-top-center", label.OutsideTopCenter, base, base, base, base},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				g := NewGraph()
				c := NewNode(1, 300, 200)
				c.SetContainer(true)
				c.Icon = &Icon{Position: tc.pos}
				c.Icon.FixPosition()
				g.AddNewNodeToContainer(nil, c)

				pad := g.ContainerPadding(c, false)
				assert.Equal(t, tc.wantTop, pad.Top())
				assert.Equal(t, tc.wantBot, pad.Bottom())
				assert.Equal(t, tc.wantLeft, pad.Left())
				assert.Equal(t, tc.wantRgt, pad.Right())
			})
		}
	})

	t.Run("child container icon does not inflate parent padding while leaf child icon pads top only", func(t *testing.T) {
		t.Parallel()

		g := NewGraph()
		outer := NewNode(1, 400, 300)
		outer.SetContainer(true)
		g.AddNewNodeToContainer(nil, outer)

		inner := NewNode(2, 200, 150)
		inner.SetContainer(true)
		inner.Icon = &Icon{}
		g.AddNewNodeToContainer(outer, inner)

		outerPad := g.ContainerPadding(outer, true)
		assert.Equal(t, base, outerPad.Top(), "child container places its own icon inside itself")
		assert.Equal(t, base, outerPad.Bottom())
		assert.Equal(t, base, outerPad.Left())
		assert.Equal(t, base, outerPad.Right())

		leaf := NewNode(3, 80, 60)
		leaf.Icon = &Icon{}
		g.AddNewNodeToContainer(inner, leaf)

		innerPad := g.ContainerPadding(inner, true)
		assert.Equal(t, iconPad, innerPad.Top(), "leaf child with unfixed icon reserves top band only")
		assert.Equal(t, base, innerPad.Bottom())
		assert.Equal(t, base, innerPad.Left())
		assert.Equal(t, base, innerPad.Right())
	})

	t.Run("circle container preserves full directional iconPad floor after quartering", func(t *testing.T) {
		t.Parallel()

		circleBase := base / 4.

		g := NewGraph()
		c := NewNode(1, 300, 300)
		c.SetShape(shape.CIRCLE_TYPE)
		c.SetContainer(true)
		c.Icon = &Icon{Position: label.InsideBottomCenter}
		c.Icon.FixPosition()
		g.AddNewNodeToContainer(nil, c)

		pad := g.ContainerPadding(c, false)
		assert.Equal(t, circleBase, pad.Top())
		assert.Equal(t, iconPad, pad.Bottom(), "circle container must not quarter icon clearance")
		assert.Equal(t, circleBase, pad.Left())
		assert.Equal(t, circleBase, pad.Right())

		// Leaf child with unfixed icon inside a circle container also retains full top iconPad.
		leaf := NewNode(2, 60, 40)
		leaf.Icon = &Icon{}
		g.AddNewNodeToContainer(c, leaf)

		padWithLeaf := g.ContainerPadding(c, true)
		assert.Equal(t, iconPad, padWithLeaf.Top())
		assert.Equal(t, iconPad, padWithLeaf.Bottom())
		assert.Equal(t, circleBase, padWithLeaf.Left())
		assert.Equal(t, circleBase, padWithLeaf.Right())
	})
}
