package d2lib

import (
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
)

const restoreGrid = `layout: grid {rows: 2; columns: 3; gap: 12}
classes: {job: {width: 145; height: 60; style.stroke-width: 1}}
blob.class: job; audit.class: job; ledger.class: job
catalog.class: job; images.class: job

steps: {reprioritize: {
  blob: null; audit: null; catalog: null; images: null
  audit.class: job; catalog.class: job; images.class: job
  search.class: job; thumb.class: job
}}`

// Ledger, Audit and Catalog used to coincide halfway through the shuffle.
// Sample every millisecond in both directions, including the transitions
// between moving into a lane, sliding and returning to a grid slot.
func TestGridPass(t *testing.T) {
	for _, tc := range []struct{ name, layout string }{
		{"row", "rows: 2; columns: 3"},
		{"column", "columns: 2; rows: 3; flow: column"},
		{"touching", "rows: 2; columns: 3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(restoreGrid, "rows: 2; columns: 3", tc.layout, 1)
			if tc.name == "touching" {
				src = strings.Replace(src, "gap: 12", "gap: 0", 1)
			}
			a, g := compileContinuity(t, src, nil)
			b := a.Steps[0]
			forward := newGridMotion(a, b, g, g.Steps[0])
			reverse := newGridMotion(b, a, g.Steps[0], g)
			if forward == nil || reverse == nil {
				t.Fatal("missing motion")
			}
			const duration = 900
			for ms := 0; ms <= duration; ms++ {
				frame := forward.sample(b, float64(ms), duration)
				back := reverse.sample(a, float64(duration-ms), duration)
				checkPassFrame(t, frame, ms)
				if len(frame.Shapes) != len(back.Shapes) {
					t.Fatalf("at %d ms, reversing changed membership", ms)
				}
				for _, s := range frame.Shapes {
					p := s.RenderedPosition()
					r := shapeByID(t, back, s.ID)
					q := r.RenderedPosition()
					if math.Hypot(p.X-q.X, p.Y-q.Y) > 1e-6 || s.Width != r.Width || s.Height != r.Height ||
						s.FontSize != r.FontSize || s.LabelWidth != r.LabelWidth || s.LabelHeight != r.LabelHeight || s.BorderRadius != r.BorderRadius ||
						math.Abs(s.Opacity-r.Opacity) > 1e-6 {
						t.Fatalf("at %d ms, %s does not retrace its path", ms, s.ID)
					}
				}
				if ms == 0 || ms == duration {
					end := a
					if ms == duration {
						end = b
					}
					if len(frame.Shapes) != len(end.Shapes) {
						t.Fatal("membership changed at endpoint")
					}
					for _, s := range frame.Shapes {
						want := shapeByID(t, end, s.ID)
						if !sameSlot(&s, &want) || s.Opacity != want.Opacity || s.FontSize != want.FontSize {
							t.Fatalf("at %d ms, %s missed its slot", ms, s.ID)
						}
					}
				}
			}
		})
	}
}

// A 100 px card in a three-row grid reached 65 px at 210 ms in one
// direction and just under 65 px at the mirrored time. It must keep the
// same body and painted origin when the clock runs backwards.
func TestGridPassWholePixel(t *testing.T) {
	for _, scale := range []float64{.65, math.Nextafter(.65, 0)} {
		s := d2target.Shape{Width: 100, Height: 55}
		center := gridEdgeCenter(&s)
		scalePassCell(&s, center, scale, 1, .5)
		if s.Width != 65 || s.RenderedPosition().X != 17.5 {
			t.Fatalf("at scale %.17g got width %d at x = %g", scale, s.Width, s.RenderedPosition().X)
		}
	}
}

func TestGridPassKeepsExistingMotion(t *testing.T) {
	a, g := compileContinuity(t, restoreGrid, nil)
	b := a.Steps[0]
	for _, tc := range []struct {
		name   string
		change func(*d2target.Diagram)
	}{
		{"attached", func(d *d2target.Diagram) {
			d.Connections = []d2target.Connection{{ID: "edge", Src: "audit", Dst: "ledger"}}
		}},
		{"no obstruction", func(d *d2target.Diagram) {
			// Restore Ledger to the right column so Catalog can move straight up.
			d.Shapes[0].Pos, d.Shapes[2].Pos = d.Shapes[2].Pos, d.Shapes[0].Pos
		}},
		{"resized", func(d *d2target.Diagram) { d.Shapes[1].Width++ }},
		{"paint frames", func(d *d2target.Diagram) { d.TweenFrames = []*d2target.Diagram{a} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := *b
			next.Shapes = append([]d2target.Shape(nil), b.Shapes...)
			tc.change(&next)
			m := newGridMotion(a, &next, g, g.Steps[0])
			if m == nil || len(m.passes) != 0 {
				t.Fatal("expected the original grid transition")
			}
		})
	}
}

// This shuffle requires two cells in one column to preserve their
// ordering, while other cells can share a lane. Check the compiled frames.
func TestGridPassOrdering(t *testing.T) {
	d, _ := compileContinuity(t, `vars: {d2-config: {animate-duration: 900ms; animate-interval: 1200ms}}
layout: grid {rows: 3; columns: 2; gap: 12}
classes: {job: {width: 145; height: 60; style.stroke-width: 1}}
blob.class: job; audit.class: job; ledger.class: job
catalog.class: job; images.class: job

steps: {reprioritize: {
  blob: null; audit: null; ledger: null; images: null
  audit.class: job; images.class: job; ledger.class: job
  search.class: job; thumb.class: job
}}`, nil)
	fs := d.Steps[0].TweenFrames
	if len(fs) < 3 {
		t.Fatal("missing grid samples")
	}
	for i, frame := range fs {
		checkPassFrame(t, frame, i)
	}
}

func checkPassFrame(t *testing.T, frame *d2target.Diagram, sample int) {
	t.Helper()
	for _, id := range []string{"audit", "ledger", "catalog", "images"} {
		s := shapeByID(t, frame, id)
		if s.Opacity != 1 || s.Width < 65 || s.Height < 27 {
			t.Fatalf("sample %d, %s is hidden or too small", sample, id)
		}
	}
	for i, s := range frame.Shapes {
		p := s.RenderedPosition()
		for _, o := range frame.Shapes[:i] {
			q := o.RenderedPosition()
			if p.X < q.X+float64(o.Width) && q.X < p.X+float64(s.Width) &&
				p.Y < q.Y+float64(o.Height) && q.Y < p.Y+float64(s.Height) {
				t.Fatalf("sample %d, %s overlaps %s", sample, s.ID, o.ID)
			}
		}
	}
}
