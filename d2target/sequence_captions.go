package d2target

import (
	"math"
	"slices"

	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const (
	SequenceFrameRadius    = 8
	SequenceTitlePadding   = 8
	SequenceTitleIconSize  = 20
	SequenceTitleIconWidth = SequenceTitleIconSize + 6 // Includes the gap before the text.
)

// AppendixIconRadius is shared by the SVG badges and their numbered static replacements.
const AppendixIconRadius = 16

// SequenceAppendixOffset keeps the badges below a pinned top caption.
func SequenceAppendixOffset(pos label.Position, height int) int {
	switch pos {
	case label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight:
		return AppendixIconRadius
	case label.BorderTopLeft, label.BorderTopCenter, label.BorderTopRight:
		return AppendixIconRadius + (height+1)/2 + label.PADDING
	}
	return 0
}

// A title pinned to the right corner leaves the left corner for badges.
func SequenceFrameBadgesLeft(p label.Position) bool {
	switch p {
	case label.InsideTopRight, label.OutsideTopRight, label.BorderTopRight, label.BorderRightTop, label.OutsideRightTop:
		return true
	}
	return false
}

// SequenceAppendixCenters docks icons alongside an activation or on a free corner.
// The link paints to the left of the tooltip. A positioned tooltip has its own box.
func (s *Shape) SequenceAppendixCenters() (tip, link Point, ok bool) {
	if s.SequenceRole != "span" && s.SequenceRole != "group" && s.SequenceRole != "branch" && !s.SequenceAppendixLeft {
		return
	}
	badge := s.Tooltip != "" && s.TooltipPosition == ""
	if !badge && s.Link == "" {
		return
	}
	offset := label.PADDING + AppendixIconRadius
	extra := 0
	if badge && s.Link != "" {
		extra = 2 * AppendixIconRadius
	}
	if s.SequenceRole == "branch" {
		// A guard is a short line of text with no upper corner.
		x, y := s.Pos.X+s.Width+AppendixIconRadius, s.Pos.Y+s.Height/2
		return Point{X: x + extra, Y: y}, Point{X: x, Y: y}, true
	}
	if s.SequenceRole != "span" {
		x := s.Pos.X + s.Width - extra
		if s.SequenceAppendixLeft || SequenceFrameBadgesLeft(label.FromString(s.LabelPosition)) {
			x = s.Pos.X
		}
		return Point{X: x + extra, Y: s.Pos.Y}, Point{X: x, Y: s.Pos.Y}, true
	}
	x := s.Pos.X + s.Width + offset
	if s.SequenceAppendixLeft {
		x = s.Pos.X - offset - extra
	}
	y := s.Pos.Y + SequenceAppendixOffset(label.FromString(s.LabelPosition), s.LabelHeight)
	return Point{X: x + extra, Y: y}, Point{X: x, Y: y}, true
}

// HasSequenceTitleIcon pairs an unpositioned group icon with its title.
// An explicit icon.near uses ordinary shape icon placement.
func (s *Shape) HasSequenceTitleIcon() bool {
	return s.Icon != nil && s.IconPosition == "" && (s.SequenceRole == "group" || s.SequenceRole == "branch")
}

// HasSequenceFrameTitle includes explicitly centered titles on both actor
// and message groups. Each group needs a mask local to its own border.
func (s *Shape) HasSequenceFrameTitle() bool {
	return s.SequenceRole == "group" && s.Label != "" && s.LabelPosition == label.BorderTopCenter.String()
}

// SequenceFrameMask cuts only the frame's own top rule. Using the shared
// connection mask would also punch holes in the fill behind every message.
func (s *Shape) SequenceFrameMask(sketch bool) (geo.Box, SequenceLabelGap) {
	half := math.Ceil(s.StrokeWidth / 2)
	margin := half + 4
	if sketch {
		half += sketchSideDeviation(s.Width)
		margin += sketchSideDeviation(max(s.Width, s.Height))
	}
	tl := s.LabelTopLeft(label.BorderTopCenter, s.LabelBox(label.BorderTopCenter, s.Geometry()))
	x, y := float64(s.Pos.X), float64(s.Pos.Y)
	backing := geo.Box{TopLeft: geo.NewPoint(x-margin, y-margin), Width: float64(s.Width) + 2*margin, Height: float64(s.Height) + 2*margin}
	gap := geo.Box{TopLeft: geo.NewPoint(tl.X-SequenceTitlePadding, y-half), Width: float64(s.LabelWidth) + 2*SequenceTitlePadding, Height: 2 * half}
	s.includeTitleIcon(&gap)
	return backing, SequenceLabelGap{Box: gap, Opacity: 1}
}

// ResolveSequenceFrameFill selects adaptive paint on the renderer's shape
// copy. Exported diagrams retain the ordinary N5 palette entry used by older
// readers. An actor group has no frame caption backdrop.
func (s *Shape) ResolveSequenceFrameFill() {
	if s.SequenceRole == "branch" && s.LabelFill == color.N5 {
		s.LabelFill = color.NestedFrameFill
		return
	}
	if s.SequenceRole != "group" || s.Blend || s.Fill != color.N5 || (s.LabelFill == "" && !s.HasSequenceFrameTitle()) {
		return
	}
	s.Fill = color.NestedFrameFill
	if s.LabelFill == color.N5 {
		s.LabelFill = color.NestedFrameFill
	}
}

// LabelFillBox gives the painted backdrop around a caption. A sequence
// frame's top-left title tab extends toward its outline and around its text.
func (s *Shape) LabelFillBox(text *geo.Point) geo.Box {
	pad := 0.
	if s.SequenceRole == "group" && s.LabelPosition == label.InsideTopLeft.String() {
		pad = label.PADDING - 1
	} else if s.SequenceRole == "branch" {
		pad = 2
	}
	box := geo.Box{TopLeft: geo.NewPoint(text.X-pad, text.Y-pad), Width: float64(s.LabelWidth) + 2*pad, Height: float64(s.LabelHeight) + 2*pad}
	s.includeTitleIcon(&box)
	return box
}

// Both the frame's border gap and the tab backdrop extend over the icon.
func (s *Shape) includeTitleIcon(box *geo.Box) {
	if s.HasSequenceTitleIcon() {
		box.TopLeft.X -= SequenceTitleIconWidth
		box.Width += SequenceTitleIconWidth
	}
}

// SequenceActivationZIndex is the layer for activation bars. Frame captions
// are painted immediately above it and below the messages.
const SequenceActivationZIndex = 4

func (d *Diagram) HasSequenceActivations() bool {
	return slices.ContainsFunc(d.Shapes, func(s Shape) bool { return s.SequenceRole == "span" && s.Opacity > 0 })
}

// OverlaySequenceCaption reports whether to move a frame title or branch guard
// into the foreground when the diagram has activations.
func (s *Shape) OverlaySequenceCaption(shapes []Shape, sketch bool) bool {
	// Only frame tabs and branch guards can cross an activation. Titles on
	// the frame's top border already have clear space.
	if s.Label == "" || s.Opacity <= 0 || !(s.SequenceRole == "branch" || s.SequenceRole == "group" && s.LabelFill != "") {
		return false
	}
	if s.Opacity == 1 || s.SequenceRole == "branch" {
		return true
	}
	// A translucent frame normally composites its body and its text together
	// before applying opacity. Split that group only where a bar crosses it.
	position := label.FromString(s.LabelPosition)
	tl := s.LabelTopLeft(position, s.LabelBox(position, s.Geometry()))
	if p := s.MotionOffset; p != nil {
		tl.X += p.X
		tl.Y += p.Y
	}
	caption := s.LabelFillBox(tl)
	for i := range shapes {
		bar := &shapes[i]
		if bar.SequenceRole != "span" || bar.Opacity <= 0 {
			continue
		}
		box := bar.renderedBox()
		r := bar.StrokeWidth / 2
		if sketch {
			r += sketchLineDeviation(box.Height, bar.Animated)
		}
		box.TopLeft.X -= r
		box.TopLeft.Y -= r
		box.Width += 2 * r
		box.Height += 2 * r
		if caption.Overlaps(*box) {
			return true
		}
	}
	return false
}

// IsHiddenSequenceNote reports whether a page reserves time but has no visible
// content or interactive region in this frame.
func (s *Shape) IsHiddenSequenceNote() bool {
	return s.SequenceRole == "note" && s.Opacity == 0
}

// IsHiddenSequenceShape reports whether the shape keeps its space but has
// no visible content or interactive region in this frame.
func (s *Shape) IsHiddenSequenceShape() bool {
	return s.SequenceRole != "" && s.Opacity == 0
}

// IsHiddenSequenceConnection is the counterpart for messages and waits.
func (c *Connection) IsHiddenSequenceConnection() bool {
	return c.SequenceRole != "" && c.Opacity == 0
}

// UsesLinkColor keeps sequence messages and waits in the caption's own color.
// An underline still identifies the link on light and dark backgrounds.
func (c *Connection) UsesLinkColor() bool {
	return c.Link != "" && c.SequenceRole != "message"
}
