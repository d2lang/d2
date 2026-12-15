package d2svg

import (
	"bytes"
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/internal/xsort"
)

type crossingEffect struct {
	id                string
	mask              bool
	replacesEmptyMask bool
	labelGaps         []d2target.SequenceLabelGap
}

func (c crossingEffect) attribute() svg.Attribute {
	name := "clip-path"
	if c.mask {
		name = "mask"
	}
	return svg.Attr(name, svg.LocalIRI(svg.LiteralID(c.id)))
}

type crossingViewport struct {
	left, top, width, height int
}

// Circle masks compress well for a few stationary crossings because they
// reuse the board mask's markup. Switch to paths before the masks accumulate,
// or immediately if a masked shaft or its board will animate.
const staticCrossingMaskElements = 48

func needsLabelMask(diagram *d2target.Diagram) bool {
	for i := range diagram.Shapes {
		if hasBorderLabel(&diagram.Shapes[i]) {
			return true
		}
	}
	for i := range diagram.Connections {
		c := &diagram.Connections[i]
		if c.HasLabel() || c.HasStaticIcon() || hollowArrowhead(c.SrcArrow) || hollowArrowhead(c.DstArrow) {
			return true
		}
	}
	return false
}

func (v crossingViewport) planCrossings(boardID string, crossings [][]d2target.ConnectionGap, diagram *d2target.Diagram, frame bool, labelGaps map[int][]d2target.SequenceLabelGap) map[int]crossingEffect {
	elements := 0
	animated := frame
	for i, gaps := range crossings {
		if len(gaps) != 0 {
			elements += 2 + len(gaps) // mask, white rectangle, black circles
			animated = animated || diagram.Connections[i].Animated
		}
	}
	if elements == 0 && len(labelGaps) == 0 {
		return nil
	}
	defaultStyles := UsesDefaultStylesheet()
	useClips := defaultStyles && (animated || elements > staticCrossingMaskElements)
	// Each crossing effect covers exactly the board. Keep a separate label
	// mask only if a caption, icon or border label could cut the shaft.
	emptyMask := defaultStyles && !needsLabelMask(diagram)

	effects := make(map[int]crossingEffect)
	for i, gaps := range crossings {
		if len(gaps) == 0 && len(labelGaps[i]) == 0 {
			continue
		}
		id := boardID + "-cg" + strconv.Itoa(i)
		if !defaultStyles {
			// Custom stylesheets may select the original groups and IDs.
			id = "crossings-" + boardID + "-" + strconv.Itoa(i)
		}
		effects[i] = crossingEffect{id: id, mask: len(labelGaps[i]) != 0 || !useClips || !v.canClip(gaps), replacesEmptyMask: emptyMask, labelGaps: labelGaps[i]}
	}
	return effects
}

// Write definitions in connection order even when z-index changes paint order.
func (v crossingViewport) writeCrossings(buf *bytes.Buffer, effects map[int]crossingEffect, crossings [][]d2target.ConnectionGap) {
	if len(effects) == 0 {
		return
	}
	var bounds []svg.Attribute
	var backdrop, shell string
	for i, gaps := range crossings {
		effect, ok := effects[i]
		if !ok {
			continue
		}
		if effect.mask {
			if bounds == nil {
				bounds, backdrop = v.maskBounds()
			}
			writeStrokeMask(buf, bounds, backdrop, effect.id, gaps, effect.labelGaps)
			continue
		}
		if shell == "" {
			x := strconv.Itoa(v.left)
			shell = "M" + x + " " + strconv.Itoa(v.top) + "h" + strconv.Itoa(v.width) + "v" + strconv.Itoa(v.height) + "H" + x + "Z"
		}
		writeCrossingClip(buf, effect.id, shell, gaps)
	}
}

func (v crossingViewport) maskBounds() ([]svg.Attribute, string) {
	bounds := []svg.Attribute{svg.IntAttr("x", v.left), svg.IntAttr("y", v.top), svg.IntAttr("width", v.width), svg.IntAttr("height", v.height)}
	return bounds, svg.EmptyElement("rect", append(bounds, svg.Attr("fill", "white"))...)
}

func writeStrokeMask(buf *bytes.Buffer, bounds []svg.Attribute, backdrop, id string, gaps []d2target.ConnectionGap, labelGaps []d2target.SequenceLabelGap) {
	attrs := []svg.Attribute{svg.Attr("id", id), svg.Attr("maskUnits", "userSpaceOnUse")}
	buf.WriteString(svg.OpenElement("mask", append(attrs, bounds...)...))
	buf.WriteString(backdrop)
	for _, g := range gaps {
		buf.WriteString(svg.EmptyElement("circle", svg.FloatAttr("cx", g.Center.X), svg.FloatAttr("cy", g.Center.Y), svg.FloatAttr("r", g.Radius), svg.Attr("fill", "black")))
	}
	for _, g := range labelGaps {
		attrs := []svg.Attribute{svg.FloatAttr("x", g.TopLeft.X), svg.FloatAttr("y", g.TopLeft.Y), svg.FloatAttr("width", g.Width), svg.FloatAttr("height", g.Height), svg.Attr("fill", "black")}
		if g.Opacity != 1 {
			attrs = append(attrs, svg.FloatAttr("opacity", g.Opacity))
		}
		buf.WriteString(svg.EmptyElement("rect", attrs...))
	}
	buf.WriteString(svg.CloseElement("mask"))
}

// The rectangle and the circular holes wind in opposite directions. Clipping
// the original shaft preserves its markers and its dash phase through each gap.
func writeCrossingClip(buf *bytes.Buffer, id, shell string, gaps []d2target.ConnectionGap) {
	var path strings.Builder
	path.WriteString(shell)
	for _, g := range gaps {
		// SVG scales undersized circular arc radii to half the distance
		// between their endpoints. Only the diameter needs to vary per gap.
		r := svg.FormatFloat(min(1, g.Radius))
		d := svg.FormatFloat(2 * g.Radius)
		arc := r + " " + r + " 0 0 0 "
		path.WriteString("M" + svg.FormatFloat(g.Center.X-g.Radius) + " " + svg.FormatFloat(g.Center.Y) + "a" + arc + d + " 0 " + arc + "-" + d + " 0Z")
	}
	buf.WriteString(svg.OpenElement("clipPath", svg.Attr("id", id)))
	buf.WriteString(svg.CompactEmptyElement("path", svg.Attr("d", path.String())))
	buf.WriteString(svg.CloseElement("clipPath"))
}

func (v crossingViewport) canClip(gaps []d2target.ConnectionGap) bool {
	first := gaps[0].Center
	xmin, xmax, ymin, ymax := first.X, first.X, first.Y, first.Y
	for _, g := range gaps {
		x, y, r := g.Center.X, g.Center.Y, g.Radius
		// A hole outside the shell would add visible area beyond the viewport.
		if x-r < float64(v.left) || x+r > float64(v.left)+float64(v.width) ||
			y-r < float64(v.top) || y+r > float64(v.top)+float64(v.height) {
			return false
		}
		xmin, xmax, ymin, ymax = min(xmin, x), max(xmax, x), min(ymin, y), max(ymax, y)
	}
	if len(gaps) < 2 {
		return true
	}

	// Overlapping subpaths would reveal their intersection. Sweep along the
	// longer axis and keep the original mask for ambiguous or very dense sets.
	start := func(g d2target.ConnectionGap) float64 { return g.Center.X - g.Radius }
	if ymax-ymin > xmax-xmin {
		start = func(g d2target.ConnectionGap) float64 { return g.Center.Y - g.Radius }
	}
	sorted := slices.Clone(gaps)
	xsort.SharedFunc(sorted, func(a, b d2target.ConnectionGap) int { return cmp.Compare(start(a), start(b)) })
	budget := 16 * len(sorted)
	for i, a := range sorted {
		end := start(a) + 2*a.Radius
		for _, b := range sorted[i+1:] {
			if start(b) >= end {
				break
			}
			budget--
			if budget == 0 || math.Hypot(a.Center.X-b.Center.X, a.Center.Y-b.Center.Y) < a.Radius+b.Radius {
				return false
			}
		}
	}
	return true
}
