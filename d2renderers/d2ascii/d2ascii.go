// Set DEBUG_ASCII=1 environment variable to enable verbose ASCII rendering debug logs.
package d2ascii

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/d2lang/d2/d2renderers/d2ascii/internal/asciicanvas"
	"github.com/d2lang/d2/d2renderers/d2ascii/internal/asciiroute"
	"github.com/d2lang/d2/d2renderers/d2ascii/internal/asciishapes"
	"github.com/d2lang/d2/d2renderers/d2ascii/internal/charset"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
)

const (
	defaultFontWidth  = 9.75
	defaultFontHeight = 18.0
	defaultScale      = 1.0

	// Fitting a box goes no further, or a tiny one would stretch the drawing.
	minFittedFontWidth = 6
)

// Charset selects the glyph set used by the ASCII renderer.
type Charset int

const (
	// Unicode draws box outlines and arrows using Unicode box-drawing glyphs.
	Unicode Charset = iota
	// ASCII restricts output to 7-bit printable ASCII characters.
	ASCII
)

type ASCIIartist struct {
	canvas  *asciicanvas.Canvas
	fw      float64
	fh      float64
	chars   charset.Set
	scale   float64
	diagram d2target.Diagram
	ctx     context.Context
}

type RenderOpts struct {
	Scale   *float64
	Charset Charset
	// MaxCells bounds the dense canvas allocation. Zero leaves the size unrestricted.
	MaxCells int
}

// Render draws diagram as plain text using either Unicode box-drawing glyphs
// (the default) or 7-bit ASCII characters.
func Render(ctx context.Context, diagram *d2target.Diagram, opts *RenderOpts) ([]byte, error) {
	return NewASCIIartist().Render(ctx, diagram, opts)
}

func (a *ASCIIartist) getBoundary(s d2target.Shape, xOffset, yOffset int) (asciiroute.Point, asciiroute.Point) {
	// Outside captions are drawn separately and never widen the outline.
	if outsideCaption(&s) {
		s.Label = ""
	}
	// For multiple shapes, expand boundary to match the expanded rendering
	posX := float64(s.Pos.X + xOffset)
	posY := float64(s.Pos.Y + yOffset)
	width := float64(s.Width)
	height := float64(s.Height)

	if s.Multiple {
		posX -= d2target.MULTIPLE_OFFSET   // Move left to include shadow area
		width += d2target.MULTIPLE_OFFSET  // Include shadow width
		height += d2target.MULTIPLE_OFFSET // Include shadow height
	}

	// Use the same calibration logic as the drawing functions
	shapeCtx := &asciishapes.Context{
		Canvas:        a.canvas,
		SequenceLabel: s.IsSequenceHeader(),
		MarkdownLabel: s.MarkdownWrapped,
		Chars:         a.chars,
		FW:            a.fw,
		FH:            a.fh,
		Scale:         a.scale,
		Ctx:           a.ctx,
	}
	x1, y1, wC, hC := shapeCtx.Calibrate(posX, posY, width, height)
	if s.SequenceRole == "span" {
		return asciiroute.Point{X: x1, Y: y1}, asciiroute.Point{X: x1 + wC, Y: y1 + hC}
	}

	// Apply the same width adjustments as the drawing code
	preserveWidth := hasConnectionsAtRightEdge(s, a.diagram.Connections, a.fw)
	preserveHeight := preserveShapeHeight(s, a.diagram.Connections, a.fh)
	if preserveWidth && s.Label != "" {
		columns, _ := labelCells(s.Label)
		availableSpace := wC - columns
		if availableSpace >= asciishapes.MinLabelPadding && availableSpace%2 == 1 {
			// Adjust the original width before recalibrating
			width += float64(int(a.fw / a.scale))
			x1, y1, wC, hC = shapeCtx.Calibrate(posX, posY, width, height)
		}
	}

	// Apply the same height adjustments as the drawing code
	outline := 0
	switch s.Type {
	case d2target.ShapePage, d2target.ShapePackage, d2target.ShapeDocument:
		outline = shapeCtx.OutlineRows(s.Label, s.LabelPosition)
	}
	if hC <= outline {
		hC = outline - 1
	} else if !preserveHeight {
		shapeCtx.SideWires = a.sideWires(&s)
		y1, hC = shapeCtx.FitRows(posY, height, y1, hC, s.Label, s.LabelPosition, drawnAsRect(s.Type))
	}

	// Apply the same width adjustments as DrawRect for labels
	wC = asciishapes.AdjustWidthForLabel(shapeCtx, posX, posY, width, height, wC, s.Label)

	x2, y2 := x1+wC, y1+hC

	return asciiroute.Point{X: x1, Y: y1}, asciiroute.Point{X: x2, Y: y2}
}

// sideWires returns how far from the middle of a shape connections meet its
// left and right side: the one next to the middle, the highest and the lowest.
// Layouts place boxes at whole pixels, so there can be up to one between the
// middle and a straight connection, enough to round them to different rows.
func (a *ASCIIartist) sideWires(s *d2target.Shape) (wires [3]float64) {
	left, right := float64(s.Pos.X), float64(s.Pos.X+s.Width)
	middle := float64(s.Pos.Y) + float64(s.Height)/2
	for i := range a.diagram.Connections {
		c := &a.diagram.Connections[i]
		for _, dst := range []bool{false, true} {
			id, at := c.Src, 0
			if dst {
				id, at = c.Dst, len(c.Route)-1
			}
			if id != s.ID || len(c.Route) == 0 {
				continue
			}
			p := c.Route[at]
			if math.Abs(p.X-left) > 1 && math.Abs(p.X-right) > 1 {
				continue
			}
			offset := p.Y - middle
			if math.Abs(offset) <= 1 {
				wires[0] = offset
			} else {
				wires[1], wires[2] = min(wires[1], offset), max(wires[2], offset)
			}
		}
	}
	return wires
}

// drawnAsRect reports whether a shape has no outline of its own in text.
func drawnAsRect(shapeType string) bool {
	switch shapeType {
	case d2target.ShapeRectangle, d2target.ShapeSquare, d2target.ShapeCloud, d2target.ShapeCircle, d2target.ShapeOval, d2target.ShapeC4Person, d2target.ShapeImage, d2target.ShapeText, d2target.ShapeCode:
		return true
	}
	return false
}

type routeDrawer struct {
	a                *ASCIIartist
	xOffset, yOffset int
	skipHeaders      bool
	wireLabels       []wireLabel
}

func (r routeDrawer) GetCanvas() *asciicanvas.Canvas { return r.a.canvas }
func (r routeDrawer) GetChars() charset.Set          { return r.a.chars }
func (r routeDrawer) GetDiagram() *d2target.Diagram  { return &r.a.diagram }
func (r routeDrawer) GetFontWidth() float64          { return r.a.fw }
func (r routeDrawer) GetFontHeight() float64         { return r.a.fh }
func (r routeDrawer) GetScale() float64              { return r.a.scale }
func (r routeDrawer) GetContext() context.Context    { return r.a.ctx }
func (r routeDrawer) GetBoundaryForShape(s d2target.Shape) (asciiroute.Point, asciiroute.Point) {
	// Crossed steps meet the lifeline. A bend aligned with a header
	// edge several rows above it must not become a T-junction.
	if r.skipHeaders && s.SequenceRole == "actor" {
		return asciiroute.Point{}, asciiroute.Point{}
	}
	if s.PortMarker != "" {
		return r.a.portBounds(s, r.xOffset, r.yOffset)
	}
	return r.a.getBoundary(s, r.xOffset, r.yOffset)
}
func (r routeDrawer) CalibrateXY(x, y float64) (float64, float64) {
	return r.a.calibrateXY(x, y)
}

func NewASCIIartist() *ASCIIartist {
	artist := &ASCIIartist{
		fw:      defaultFontWidth,
		fh:      defaultFontHeight,
		scale:   defaultScale,
		chars:   charset.New(charset.Unicode),
		diagram: *d2target.NewDiagram(),
	}

	return artist
}

func labelCells(text string) (columns, rows int) {
	for line := range strings.SplitSeq(text, "\n") {
		columns = max(columns, utf8.RuneCountInString(line))
		rows++
	}
	return columns, rows
}

func (a *ASCIIartist) labelGridSize(text string) (width, height float64) {
	columns, rows := labelCells(text)
	return float64(columns) * a.fw, float64(rows) * a.fh
}

// Port captions share their owner's fixed grid with routes. A narrow
// proportional label can occupy more terminal columns than its box. Fit
// these columns before rounding any of the endpoints or borders. The owner
// has to hold its own label as well, since it cannot move a border off its
// ports to make room.
func (a *ASCIIartist) fitPortCaptions(diagram *d2target.Diagram) {
	var ports []*d2target.Shape
	for i := range diagram.Shapes {
		if diagram.Shapes[i].PortMarker != "" {
			ports = append(ports, &diagram.Shapes[i])
		}
	}
	for i := range diagram.Shapes {
		s := &diagram.Shapes[i]
		if s.Label == "" || s.Opacity == 0 {
			continue
		}
		if s.PortMarker == "" {
			if ownsPort(s, ports) && !strings.Contains(s.LabelPosition, "OUTSIDE") {
				cols, _ := labelCells(s.Label)
				a.fw = min(a.fw, max(minFittedFontWidth, float64(s.Width)/float64(cols+asciishapes.MinLabelPadding)))
			}
			continue
		}
		cols, _ := portCaption(s).Size()
		// An inset caption can use its padding. A tab needs a border on both sides.
		width, cells := s.LabelWidth, cols-asciishapes.MinLabelPadding
		if s.PortMarker == "tab" {
			width, cells = s.Width, cols+2
		}
		if width > 0 && cells > 0 {
			a.fw = min(a.fw, max(1, float64(width)/float64(cells)))
		}
	}
}

// A label can need more columns than its box has. Narrow the columns when
// the widened box would reach a neighbor or its container's border.
func (a *ASCIIartist) fitLabels(diagram *d2target.Diagram) {
	for i := range diagram.Shapes {
		s := &diagram.Shapes[i]
		if s.Label == "" || s.Opacity == 0 || s.PortMarker != "" || s.SequenceRole != "" || strings.Contains(s.LabelPosition, "OUTSIDE") {
			continue
		}
		cols, _ := labelCells(s.Label)
		boxRight := float64(s.Pos.X + s.Width)
		right := float64(s.Pos.X) + float64(cols+asciishapes.MinLabelPadding)*a.fw
		if right <= boxRight {
			continue
		}
		for j := range diagram.Shapes {
			t := &diagram.Shapes[j]
			if i == j || t.PortMarker != "" || t.Pos.Y >= s.Pos.Y+s.Height || s.Pos.Y >= t.Pos.Y+t.Height {
				continue
			}
			// Leave three columns for a connection, or one before a border.
			edge, room := float64(t.Pos.X), 3*a.fw
			if strings.HasPrefix(s.ID, t.ID+".") {
				edge, room = float64(t.Pos.X+t.Width), a.fw
			}
			if edge >= boxRight && right+room > edge {
				a.fw = min(a.fw, max(minFittedFontWidth, float64(s.Width)/(float64(cols)+1.5)))
				break
			}
		}
	}
}

func (a *ASCIIartist) calculateExtendedBounds(diagram *d2target.Diagram) (tl, br d2target.Point) {
	tl, br = diagram.NestedBoundingBox()
	for i := range diagram.Shapes {
		s := &diagram.Shapes[i]
		if s.MarkdownWrapped && strings.HasPrefix(s.LabelPosition, "OUTSIDE_LEFT_") {
			// A double-width glyph can be wider than the whole label box.
			cells, _ := (asciicanvas.Caption{Text: s.Label, DisplayWidth: true}).Size()
			tl.X = min(tl.X, s.Pos.X-int(math.Ceil(float64(cells+1)*a.fw/a.scale)))
		}
		if s.PortMarker == "tab" && s.Opacity > 0 {
			start, _ := a.portBounds(*s, 0, 0)
			tl.X = min(tl.X, int(math.Floor(float64(start.X)*a.fw/a.scale)))
			tl.Y = min(tl.Y, int(math.Floor(float64(start.Y)*a.fh/a.scale)))
		}
	}

	for _, conn := range diagram.Connections {
		// NestedBoundingBox already includes a Markdown message's measured
		// viewport. Its raw source (including URLs) is never drawn.
		if conn.Label != "" && len(conn.Route) > 1 && !(conn.SequenceRole == "message" && conn.Language == "markdown") {
			maxDiff := 0.0
			bestX := 0.0
			width, height := a.labelGridSize(conn.Label)
			midY := (conn.Route[0].Y + conn.Route[len(conn.Route)-1].Y) / 2
			for i := 0; i < len(conn.Route)-1; i++ {
				diffY := math.Abs(conn.Route[i].Y - conn.Route[i+1].Y)
				diffX := math.Abs(conn.Route[i].X - conn.Route[i+1].X)
				diff := math.Max(diffY, diffX)
				if diff > maxDiff {
					maxDiff = diff
					bestX = conn.Route[i].X
					if height > a.fh {
						midY = (conn.Route[i].Y + conn.Route[i+1].Y) / 2
					}
					if diff == diffX {
						bestX = conn.Route[i].X + (math.Copysign(1, conn.Route[i+1].X-conn.Route[i].X) * diff / 2)
					}
				}
			}
			labelX := bestX - width/2
			labelX2 := bestX + width/2
			labelY := midY - height
			labelY2 := midY + height
			if int(labelX) < tl.X {
				tl.X = int(labelX)
			}
			if int(labelX2) > br.X {
				br.X = int(labelX2)
			}
			if int(labelY) < tl.Y {
				tl.Y = int(labelY)
			}
			if int(labelY2) > br.Y {
				br.Y = int(labelY2)
			}
		}

		if conn.DstLabel != nil && len(conn.Route) > 0 {
			lastRoute := conn.Route[len(conn.Route)-1]
			width, height := a.labelGridSize(conn.DstLabel.Label)
			labelX := lastRoute.X - width
			labelX2 := lastRoute.X + width
			labelY := lastRoute.Y - height
			labelY2 := lastRoute.Y + height
			if int(labelX) < tl.X {
				tl.X = int(labelX)
			}
			if int(labelX2) > br.X {
				br.X = int(labelX2)
			}
			if int(labelY) < tl.Y {
				tl.Y = int(labelY)
			}
			if int(labelY2) > br.Y {
				br.Y = int(labelY2)
			}
		}

		if conn.SrcLabel != nil && len(conn.Route) > 0 {
			firstRoute := conn.Route[0]
			width, height := a.labelGridSize(conn.SrcLabel.Label)
			labelX := firstRoute.X - width
			labelX2 := firstRoute.X + width
			labelY := firstRoute.Y - height
			labelY2 := firstRoute.Y + height
			if int(labelX) < tl.X {
				tl.X = int(labelX)
			}
			if int(labelX2) > br.X {
				br.X = int(labelX2)
			}
			if int(labelY) < tl.Y {
				tl.Y = int(labelY)
			}
			if int(labelY2) > br.Y {
				br.Y = int(labelY2)
			}
		}
	}

	return tl, br
}

func (a *ASCIIartist) Render(ctx context.Context, diagram *d2target.Diagram, opts *RenderOpts) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opts == nil {
		opts = &RenderOpts{}
	}

	if os.Getenv("DEBUG_ASCII") == "" {
		ctx = log.Leveled(ctx, slog.LevelInfo)
	}
	a.ctx = ctx
	chars := a.chars
	if opts.Charset == ASCII {
		chars = charset.New(charset.ASCII)
	} else if opts.Charset == Unicode {
		chars = charset.New(charset.Unicode)
	}
	originalChars := a.chars
	a.chars = chars
	originalFW, originalFH := a.fw, a.fh
	diagram = expandTabs(diagram)
	defer func() {
		a.chars = originalChars
		a.fw, a.fh = originalFW, originalFH
	}()
	if err := a.wrapMarkdownShapes(diagram); err != nil {
		return nil, err
	}
	a.fitPortCaptions(diagram)
	a.fitLabels(diagram)
	xOffset := 0
	yOffset := 0
	a.diagram = *diagram
	tl, br := a.calculateExtendedBounds(diagram)
	if err := a.prepareSequenceText(&tl, &br); err != nil {
		return nil, err
	}
	if tl.X < 0 {
		xOffset = -tl.X
		br.X += -tl.X
	}
	if tl.Y < 0 {
		yOffset = -tl.Y
		br.Y += -tl.Y
	}
	bends := a.planSequenceGrid(yOffset, &br)
	a.avoidFlightEvents(bends)
	diagram = &a.diagram
	// Shapes keep their distance from the origin, so the canvas starts there
	// as well. The empty rows and columns are trimmed from the output.
	w := int(math.Round((float64(br.X) / a.fw) * a.scale))
	h := int(math.Round((float64(br.Y) / a.fh) * a.scale))

	// A box grows to its label, which reaches past it by at most its widest
	// line and its line breaks. Leave some rows for rounding.
	maxLabelLen, maxColumns, maxLabelRows := 0, 0, 64
	for _, shape := range diagram.Shapes {
		columns, rows := labelCells(shape.Label)
		cells, _ := (asciicanvas.Caption{Text: shape.Label, DisplayWidth: true}).Size()
		maxColumns = max(maxColumns, columns, cells)
		maxLabelRows = max(maxLabelRows, rows)
		maxLabelLen = max(maxLabelLen, utf8.RuneCountInString(shape.Label))
	}
	width := w + maxColumns + asciishapes.MinLabelPadding + 1
	height := h + min(maxLabelLen, maxLabelRows) + asciishapes.MinLabelPadding + 1
	log.Debug(ctx, "canvas setup", slog.Int("maxLabelLen", maxLabelLen), slog.Int("maxLabelRows", maxLabelRows), slog.Int("width", width), slog.Int("height", height))

	if opts.MaxCells > 0 && (width <= 0 || height <= 0 || width > opts.MaxCells/height) {
		return nil, fmt.Errorf("text canvas exceeds limit of %d cells", opts.MaxCells)
	}
	a.canvas = asciicanvas.New(width, height)

	// A message and a note or repeated headers below it can round to the same
	// terminal row. Keep the earliest wire on each row so the whole set
	// of headers moves together, including lanes the wire does not cross.
	messageRows := make(map[int]float64)
	// Lifelines are behind frame borders, actors and activations. Their
	// routes already contain the gaps for notes and repeated headers.
	for _, conn := range diagram.Connections {
		if conn.SequenceRole == "message" && conn.Opacity > 0 {
			for _, p := range conn.Route {
				_, row := a.calibrateXY(0, p.Y+float64(yOffset))
				if wire, exists := messageRows[int(row)]; !exists || p.Y < wire {
					messageRows[int(row)] = p.Y
				}
			}
		}
		if conn.SequenceRole == "lifeline" && conn.Opacity > 0 && len(conn.Route) == 2 {
			x, start := a.calibrateXY(conn.Route[0].X+float64(xOffset), conn.Route[0].Y+float64(yOffset))
			_, end := a.calibrateXY(conn.Route[1].X+float64(xOffset), conn.Route[1].Y+float64(yOffset))
			for y := int(start); y <= int(end); y++ {
				a.canvas.Set(int(x), y, a.chars.Vertical())
			}
		}
	}
	// Branch dividers and dotted waits sit behind activation bars. Leave
	// lifelines visible where an undirected message crosses other lanes.
	for _, conn := range diagram.Connections {
		if conn.Opacity <= 0 || len(conn.Route) != 2 {
			continue
		}
		divider := conn.SequenceRole == "divider"
		if !divider && (!isDottedSeparator(&conn) || conn.StrokeWidth <= 0 || !color.PaintVisibleThroughout(conn.Stroke)) {
			continue
		}
		start, y := a.calibrateXY(conn.Route[0].X+float64(xOffset), conn.Route[0].Y+float64(yOffset))
		end, _ := a.calibrateXY(conn.Route[1].X+float64(xOffset), 0)
		left, right := int(min(start, end)), int(max(start, end))
		if divider {
			for x := left + 1; x < right; x += 2 {
				a.canvas.Set(x, int(y), a.chars.Hyphen())
			}
		} else {
			for x := max(0, left+1); x < min(a.canvas.Width(), right); x++ {
				if a.canvas.Get(x, int(y)) == " " {
					a.canvas.Set(x, int(y), a.chars.Dot())
				}
			}
		}
	}
	log.Debug(ctx, "processing shapes", slog.Int("count", len(diagram.Shapes)), slog.Int("xOffset", xOffset), slog.Int("yOffset", yOffset))
	// Preserve ordinary shapes' positions in the paint order, while placing
	// sequence frames below their contents regardless of declaration order.
	var sequenceShapes []d2target.Shape
	var ports []*d2target.Shape
	portCenters := make(map[string]*geo.Point)
	for i, shape := range diagram.Shapes {
		if shape.SequenceRole != "" {
			sequenceShapes = append(sequenceShapes, shape)
		}
		if shape.PortMarker != "" {
			ports = append(ports, &diagram.Shapes[i])
			portCenters[shape.ID] = portCenter(&shape, xOffset, yOffset)
		}
	}
	sort.SliceStable(sequenceShapes, func(i, j int) bool {
		if sequenceShapes[i].ZIndex != sequenceShapes[j].ZIndex {
			return sequenceShapes[i].ZIndex < sequenceShapes[j].ZIndex
		}
		return sequenceShapes[i].Level < sequenceShapes[j].Level
	})
	for i, shape := range diagram.Shapes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if shape.SequenceRole != "" {
			shape, sequenceShapes = sequenceShapes[0], sequenceShapes[1:]
			shape.Label = shape.VisualLabel()
		}
		if shape.SequenceRole == "branch" || (shape.SequenceRole != "" && shape.Opacity == 0) {
			continue
		}
		if shape.PortMarker != "" {
			continue
		}
		// The text grid anchors frame titles and outside captions after
		// routing. A generic rectangle would center them inside the body.
		if shape.SequenceRole == "group" || outsideCaption(&shape) {
			shape.Label = ""
		}
		if shape.Blend {
			// The title of an old sequence group would cover the first lifeline.
			shape.LabelPosition = label.InsideTopCenter.String()
		}
		log.Debug(ctx, "processing shape", slog.Int("index", i), slog.String("id", shape.ID), slog.String("type", shape.Type), slog.Float64("x", float64(shape.Pos.X)), slog.Float64("y", float64(shape.Pos.Y)), slog.Float64("width", float64(shape.Width)), slog.Float64("height", float64(shape.Height)))

		originalX, originalY := shape.Pos.X, shape.Pos.Y
		adjustedX := shape.Pos.X + xOffset
		adjustedY := shape.Pos.Y + yOffset
		if a.sequenceText(&shape) {
			// Titles and footers have no border. Center their display cells
			// in the adjusted grid, including any space added for messages.
			if shape.Label != "" {
				caption := asciicanvas.Caption{Text: shape.Label, DisplayWidth: true}
				w, h := caption.Size()
				x, y := a.calibrateXY(float64(adjustedX)+float64(shape.Width)/2, float64(adjustedY))
				_, height := a.calibrateXY(0, float64(shape.Height))
				left, top := max(0, int(x)-w/2), int(y)+max(0, (int(height)-h)/2)
				if a.sequenceCaptionCollides(left, top, caption, true) {
					a.canvas.DrawCaptionAbove(left, top, caption)
				} else {
					a.canvas.DrawCaption(left, top, caption)
				}
			}
			continue
		}
		if shape.SequenceRole == "delete" {
			if shape.StrokeWidth > 0 && color.PaintVisibleThroughout(shape.Stroke) {
				x, y := a.calibrateXY(float64(adjustedX+shape.Width/2), float64(adjustedY+shape.Height/2))
				a.canvas.Set(int(x), int(y), "X")
			}
			continue
		}
		log.Debug(ctx, "position adjusted", slog.Float64("originalX", float64(originalX)), slog.Float64("originalY", float64(originalY)), slog.Int("newX", adjustedX), slog.Int("newY", adjustedY))

		preserveWidth := hasConnectionsAtRightEdge(shape, diagram.Connections, a.fw)
		preserveHeight := preserveShapeHeight(shape, diagram.Connections, a.fh)
		log.Debug(ctx, "edge connections", slog.Bool("preserveWidth", preserveWidth))

		shapeCtx := &asciishapes.Context{
			Canvas:        a.canvas,
			SequenceLabel: shape.IsSequenceHeader() || shape.SequenceRole == "note" || shape.SequenceRole == "event",
			MarkdownLabel: shape.MarkdownWrapped,
			Chars:         a.chars,
			FW:            a.fw,
			FH:            a.fh,
			Scale:         a.scale,
			Ctx:           ctx,
			SideWires:     a.sideWires(&shape),
		}

		if shape.SequenceRole == "span" {
			x, y, w, h := shapeCtx.Calibrate(float64(adjustedX), float64(adjustedY), float64(shape.Width), float64(shape.Height))
			// An activation is opaque over the lifeline and the frame borders.
			for row := max(0, y+1); row < min(a.canvas.Height(), y+h); row++ {
				for col := max(0, x+1); col < min(a.canvas.Width(), x+w); col++ {
					a.canvas.Set(col, row, " ")
				}
			}
			asciishapes.DrawBorder(shapeCtx, x, y, x+w, y+h)
			continue
		}
		// Round each side independently. The usual rectangle adjustments for
		// centering a label can shift the border a cell away from its ports.
		if ownsPort(&shape, ports) {
			left, top := a.calibrateXY(float64(adjustedX), float64(adjustedY))
			right, bottom := a.calibrateXY(float64(adjustedX+shape.Width), float64(adjustedY+shape.Height))
			x, y, r, b := int(left), int(top), int(right), int(bottom)
			asciishapes.DrawBorder(shapeCtx, x, y, r, b)
			asciishapes.DrawBoxLabel(shapeCtx, x, y, r, b, shape.Label, shape.LabelPosition)
			continue
		}
		originalWidth := shape.Width
		adjustedWidth := shape.Width
		if preserveWidth && shape.Label != "" {
			wC := int(math.Round((float64(shape.Width) / a.fw) * a.scale))
			columns, _ := labelCells(shape.Label)
			availableSpace := wC - columns
			log.Debug(ctx, "width preservation check", slog.Int("calibrated", wC), slog.Int("labelChars", columns), slog.Int("available", availableSpace))
			if availableSpace >= asciishapes.MinLabelPadding && availableSpace%2 == 1 {
				adjustedWidth += int(a.fw / a.scale)
				log.Debug(ctx, "width adjusted", slog.Int("originalWidth", originalWidth), slog.Int("newWidth", adjustedWidth))
			}
		}

		// For multiple shapes, expand to fill the entire space that would be occupied by the multiple effect
		drawX := float64(adjustedX)
		drawY := float64(adjustedY)
		drawWidth := float64(adjustedWidth)
		drawHeight := float64(shape.Height)

		if shape.SequenceRole == "actor" && (shape.Type == d2target.ShapeRectangle || shape.Type == d2target.ShapeSquare) {
			drawY = a.sequenceHeaderTop(shape, yOffset)
		} else if shape.SequenceRole == "repeat" || shape.SequenceRole == "note" || shape.SequenceRole == "event" {
			_, row := a.calibrateXY(0, drawY)
			if wire, exists := messageRows[int(row)]; exists && wire < float64(shape.Pos.Y) {
				drawY = (row + 1) * a.fh / a.scale
			}
		} else if shape.SequenceRole == "group" {
			// Round both corners in the same coordinate system. Rounding
			// the size separately can put a nested frame outside its parent.
			left, top := a.calibrateXY(drawX, drawY)
			right, bottom := a.calibrateXY(drawX+drawWidth, drawY+drawHeight)
			drawWidth = (right - left) * a.fw / a.scale
			drawHeight = (bottom - top) * a.fh / a.scale
		}

		if shape.Multiple {
			log.Debug(ctx, "multiple shape adjustments", slog.Int("offset", d2target.MULTIPLE_OFFSET))
			// Move position to top-left of total occupied area (shadow extends left and down)
			drawX -= d2target.MULTIPLE_OFFSET // Move left to include shadow area
			// Y stays the same since shadow goes down, not up

			// Expand size to fill entire multiple effect area
			drawWidth += d2target.MULTIPLE_OFFSET  // Include shadow width
			drawHeight += d2target.MULTIPLE_OFFSET // Include shadow height
			log.Debug(ctx, "multiple dimensions", slog.Float64("origX", float64(shape.Pos.X)), slog.Float64("origY", float64(shape.Pos.Y)), slog.Float64("origW", float64(shape.Width)), slog.Float64("origH", float64(shape.Height)), slog.Float64("drawX", drawX), slog.Float64("drawY", drawY), slog.Float64("drawW", drawWidth), slog.Float64("drawH", drawHeight))
		}

		log.Debug(ctx, "final draw parameters", slog.Float64("x", drawX), slog.Float64("y", drawY), slog.Float64("width", drawWidth), slog.Float64("height", drawHeight), slog.String("label", shape.Label))

		log.Debug(ctx, "drawing shape", slog.String("type", shape.Type))
		switch shape.Type {
		case d2target.ShapeRectangle:
			asciishapes.DrawRect(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition, "", preserveHeight)
		case d2target.ShapeSquare:
			asciishapes.DrawRect(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition, "", preserveHeight)
		case d2target.ShapePage:
			asciishapes.DrawPage(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition, shape.SequenceRole == "note")
		case d2target.ShapeHexagon:
			asciishapes.DrawHex(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition)
		case d2target.ShapePerson:
			asciishapes.DrawPerson(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition)
		case d2target.ShapeStoredData:
			asciishapes.DrawStoredData(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition)
		case d2target.ShapeCylinder:
			asciishapes.DrawCylinder(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition)
		case d2target.ShapePackage:
			asciishapes.DrawPackage(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition)
		case d2target.ShapeParallelogram:
			asciishapes.DrawParallelogram(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition)
		case d2target.ShapeQueue:
			asciishapes.DrawQueue(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition)
		case d2target.ShapeStep:
			asciishapes.DrawStep(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition)
		case d2target.ShapeCallout:
			asciishapes.DrawCallout(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition)
		case d2target.ShapeDocument:
			asciishapes.DrawDocument(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition)
		case d2target.ShapeDiamond:
			asciishapes.DrawDiamond(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition)
		case d2target.ShapeClass:
			asciishapes.DrawClass(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape)
		case d2target.ShapeSQLTable:
			asciishapes.DrawSQLTable(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape)
		default:
			symbol := ""
			switch shape.Type {
			case d2target.ShapeCloud:
				symbol = a.chars.Cloud()
			case d2target.ShapeCircle:
				symbol = a.chars.Circle()
			case d2target.ShapeOval:
				symbol = a.chars.Oval()
			default:
				symbol = ""
			}
			asciishapes.DrawRect(shapeCtx, drawX, drawY, drawWidth, drawHeight, shape.Label, shape.LabelPosition, symbol, preserveHeight)
		}
	}
	// Paint arrowless guides before messages, then place sequence captions on
	// top so spaces and punctuation remain legible where a lifeline crosses.
	var wireGrid asciiroute.Grid
	drawer := routeDrawer{a: a, xOffset: xOffset, yOffset: yOffset}
	for pass := range wireGrid.Passes(diagram) {
		for i, conn := range diagram.Connections {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if wireGrid.Pass(&conn) != pass || conn.SequenceRole != "" && conn.Opacity == 0 {
				continue
			}
			if conn.SequenceRole == "lifeline" || conn.SequenceRole == "divider" || isDottedSeparator(&conn) {
				continue
			}
			route := make([]*geo.Point, len(conn.Route))
			for i, point := range conn.Route {
				route[i] = geo.NewPoint(point.X+float64(xOffset), point.Y+float64(yOffset))
			}
			if conn.SequenceRole == "message" {
				conn.Label = ""
				if len(route) == 2 {
					_, y0 := a.calibrateXY(0, route[0].Y)
					_, y1 := a.calibrateXY(0, route[1].Y)
					if y0 != y1 {
						route = bends[i].route(route[0], route[1])
					}
				}
			}
			drawer.skipHeaders = bends[i].track != 0
			src, dst := portCenters[conn.Src], portCenters[conn.Dst]
			if len(route) >= 2 && (src != nil || dst != nil) {
				// Clip at the terminal marker's grid boundary, even if the
				// original pixel endpoint rounded just outside it. Otherwise a
				// shared port's previous wire can push the next arrow past its bend.
				if src != nil {
					route[0] = src
				}
				if dst != nil {
					route[len(route)-1] = dst
				}
			}
			conn.Route = route
			wireGrid.DrawRoute(&drawer, conn)
		}
	}
	// A host can be drawn after a branch (in particular an arrowless
	// join). Paint junctions last so neither shaft can erase the mark.
	for i := range diagram.Connections {
		c := &diagram.Connections[i]
		if (!c.SrcIsConnection && !c.DstIsConnection) || len(c.Route) < 2 || c.Opacity == 0 || c.StrokeWidth == 0 {
			continue
		}
		for _, dst := range []bool{false, true} {
			if !c.CenteredJunction(dst) {
				continue
			}
			pt, arrow := c.Route[0], c.SrcArrow
			if dst {
				pt, arrow = c.Route[len(c.Route)-1], c.DstArrow
			}
			mark := a.chars.Circle()
			if arrow == d2target.CircleArrowhead && opts.Charset != ASCII {
				mark = "○"
			}
			x, y := a.calibrateXY(pt.X+float64(xOffset), pt.Y+float64(yOffset))
			if p, ok := wireGrid.Junction(c, dst); ok {
				x, y = float64(p.X), float64(p.Y)
			}
			a.canvas.Set(int(x), int(y), mark)
		}
	}
	for _, port := range ports {
		a.drawPort(*port, xOffset, yOffset, opts.Charset)
	}
	for _, s := range diagram.Shapes {
		outside := outsideCaption(&s)
		if (outside || s.SequenceRole == "branch" || s.SequenceRole == "group" || s.SequenceRole == "span") && s.Opacity > 0 && s.Label != "" && color.PaintVisibleThroughout(s.GetFontColor()) {
			pos := label.FromString(s.LabelPosition)
			at := s.LabelTopLeft(pos, s.LabelBox(pos, s.Geometry()))
			if at == nil {
				continue
			}
			caption := asciicanvas.Caption{Text: s.VisualLabel(), DisplayWidth: true}
			x, y := a.sequenceCaptionCell(s.Text, caption, at, xOffset, yOffset)
			if outside {
				// Graphical anchoring can round onto the shape's outline.
				// Keep side labels outside the terminal body as well.
				left, top := a.calibrateXY(float64(s.Pos.X+xOffset), float64(s.Pos.Y+yOffset))
				w, h := a.calibrateXY(float64(s.Width), float64(s.Height))
				columns, lines := caption.Size()
				switch {
				case strings.HasPrefix(s.LabelPosition, "OUTSIDE_LEFT_"):
					x = max(0, min(x, int(left)-columns-1))
				case strings.HasPrefix(s.LabelPosition, "OUTSIDE_RIGHT_"):
					x = max(x, int(left+w)+2)
				case strings.HasPrefix(s.LabelPosition, "OUTSIDE_TOP_"):
					y = max(0, min(y, int(top)-lines))
				case strings.HasPrefix(s.LabelPosition, "OUTSIDE_BOTTOM_"):
					y = max(y, int(top+h)+1)
				}
				if a.sequenceCaptionCollides(x, y, caption, true) {
					a.canvas.DrawCaptionAbove(x, y, caption)
				} else {
					a.canvas.DrawCaption(x, y, caption)
				}
				continue
			}
			if strings.HasPrefix(s.LabelPosition, "INSIDE_TOP_") {
				_, border := a.calibrateXY(0, float64(s.Pos.Y+yOffset))
				y = max(y, int(border)+1)
			}
			if strings.HasSuffix(s.LabelPosition, "_LEFT") {
				x = int(math.Ceil((at.X + float64(xOffset)) / a.fw * a.scale))
			}
			if (s.SequenceRole == "span" || s.SequenceRole == "group") && !pos.IsOutside() {
				left, _ := a.calibrateXY(float64(s.Pos.X+xOffset), 0)
				width, _ := a.calibrateXY(float64(s.Width), 0)
				if s.SequenceRole == "group" {
					right, _ := a.calibrateXY(float64(s.Pos.X+xOffset+s.Width), 0)
					width = right - left
				}
				captionWidth, _ := caption.Size()
				if captionWidth >= int(width) {
					x = int(left+width) + 1
				} else {
					x = max(int(left)+1, min(x, int(left+width)-captionWidth))
				}
			}
			a.canvas.DrawCaption(x, y, caption)
		}
	}
	for i, c := range diagram.Connections {
		if c.SequenceRole != "message" || c.Opacity == 0 || !c.HasLabel() || !color.PaintVisibleThroughout(c.GetFontColor()) || len(c.Route) < 2 {
			continue
		}
		at := c.GetLabelTopLeft()
		if at == nil {
			continue
		}
		caption := asciicanvas.Caption{DisplayWidth: true}
		if c.Language == "markdown" {
			visible, err := a.markdownCaption(&c)
			if err != nil {
				return nil, err
			}
			caption.Text = visible
		} else {
			caption.Text = c.PlainCaption()
		}
		x, y := a.sequenceCaptionCell(c.Text, caption, at, xOffset, yOffset)
		if isDottedSeparator(&c) {
			if label.FromString(c.LabelPosition) == label.InsideMiddleCenter {
				// Center between the rounded endpoints. Rounding the
				// graphical midpoint separately can cost a whole cell.
				left, _ := a.calibrateXY(c.Route[0].X+float64(xOffset), 0)
				right, _ := a.calibrateXY(c.Route[1].X+float64(xOffset), 0)
				w, _ := caption.Size()
				x = max(0, (int(left+right)-w+1)/2)
			}
			a.drawSeparatorCaption(x, y, &c, caption)
			continue
		}
		// Preserve the chosen side of the wire even when the text and wire
		// round into the same terminal row. This also handles self-calls.
		first, last := c.Route[0].Y, c.Route[len(c.Route)-1].Y
		_, top := a.calibrateXY(0, min(first, last)+float64(yOffset))
		_, bottom := a.calibrateXY(0, max(first, last)+float64(yOffset))
		above := at.Y+float64(c.LabelHeight) <= min(first, last)
		below := at.Y >= max(first, last)
		if c.IsSlantedMessage() && !label.FromString(c.LabelPosition).IsOnEdge() {
			// A caption clear of a diagonal can still cover the step.
			// Keep it on the chosen side of both horizontal segments.
			xCenter := at.X + float64(c.LabelWidth)/2
			fraction := (xCenter - c.Route[0].X) / (c.Route[1].X - c.Route[0].X)
			above = at.Y+float64(c.LabelHeight)/2 < first+fraction*(last-first)
			below = !above
		}
		if bend, ok := bends[i]; ok {
			// A stepped wire has no diagonal on which to place a floating
			// caption. Keep it with its send, even if the tips arrive in reverse.
			if bend.track != 0 && label.FromString(c.LabelPosition).IsUnlocked() {
				above, below = true, false
			}
			mid := (c.Route[0].X+c.Route[1].X)/2 - bend.caption
			at.X = mid - float64(c.LabelWidth)/2
			x, _ = a.sequenceCaptionCell(c.Text, caption, at, xOffset, yOffset)
		} else {
			// An explicit edge anchor can place wide terminal glyphs
			// across one endpoint even though the measured label fits.
			a0, _ := a.calibrateXY(c.Route[0].X+float64(xOffset), 0)
			a1, _ := a.calibrateXY(c.Route[1].X+float64(xOffset), 0)
			left, right := int(min(a0, a1)), int(max(a0, a1))
			width, _ := caption.Size()
			if right-left > width {
				x = max(left+1, min(x, right-width))
			}
		}
		insertAt := y
		if above {
			y = min(y, int(top)-strings.Count(caption.Text, "\n")-1)
			insertAt = int(top)
		} else if below {
			y = max(y, int(bottom)+1)
			insertAt = int(bottom) + 1
		}
		// An outside caption may span more terminal cells than its measured
		// text box. Insert any extra rows against its own wire so it cannot
		// cover a header, another arrow, or a previous message's caption.
		if a.sequenceCaptionCollides(x, y, caption, above || below) {
			a.canvas.DrawCaptionAbove(x, insertAt, caption)
		} else {
			a.canvas.DrawCaption(x, y, caption)
		}
	}
	// A caption painted during routing could hide the next wire's midpoint.
	for _, label := range drawer.wireLabels {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		a.drawWireLabel(label)
	}
	return a.canvas.ToByteArrayContext(ctx, a.chars, opts.MaxCells)
}

func (a *ASCIIartist) sequenceText(s *d2target.Shape) bool {
	return a.diagram.Root.SequenceRole == "container" && s.SequenceRole == "" && s.Type == d2target.ShapeText
}

// expandTabs replaces the tabs in labels by the spaces that they are measured
// as. A tab in the output would move the rest of its row.
func expandTabs(diagram *d2target.Diagram) *d2target.Diagram {
	spaces := strings.Repeat(" ", textmeasure.TAB_SIZE)
	d := *diagram
	d.Shapes, d.Connections = slices.Clone(d.Shapes), slices.Clone(d.Connections)
	for i := range d.Shapes {
		s := &d.Shapes[i]
		s.Label, s.WrappedLabel = strings.ReplaceAll(s.Label, "\t", spaces), strings.ReplaceAll(s.WrappedLabel, "\t", spaces)
	}
	for i := range d.Connections {
		c := &d.Connections[i]
		c.Label, c.WrappedLabel = strings.ReplaceAll(c.Label, "\t", spaces), strings.ReplaceAll(c.WrappedLabel, "\t", spaces)
		for _, end := range []**d2target.Text{&c.SrcLabel, &c.DstLabel} {
			if *end != nil {
				text := **end
				text.Label = strings.ReplaceAll(text.Label, "\t", spaces)
				*end = &text
			}
		}
	}
	return &d
}

// A title or footer can overhang the diagram in a monospace font. Grow
// the canvas at either end without widening the lanes. Use only the text
// that will actually be drawn, preserving the source for graphical exports.
func (a *ASCIIartist) prepareSequenceText(tl, br *d2target.Point) error {
	copied := false
	for i := range a.diagram.Shapes {
		s := &a.diagram.Shapes[i]
		standalone := a.sequenceText(s)
		if (!standalone && s.SequenceRole == "") || s.Label == "" {
			continue
		}
		text := s.Label
		if s.Opacity <= 0 || !color.PaintVisibleThroughout(s.GetFontColor()) {
			text = ""
		} else if s.Language == "markdown" {
			visible, err := textmeasure.MarkdownText(text)
			if err != nil {
				return err
			}
			text = visible
		}
		if text != s.Label {
			if !copied {
				a.diagram.Shapes = slices.Clone(a.diagram.Shapes)
				copied = true
			}
			a.diagram.Shapes[i].Label = text
		}
		if !standalone {
			// Other sequence labels get their cells from reserveTextCells.
			continue
		}
		columns, _ := (asciicanvas.Caption{Text: text, DisplayWidth: true}).Size()
		half := float64(columns) * a.fw / a.scale / 2
		center := float64(s.Pos.X) + float64(s.Width)/2
		tl.X = min(tl.X, int(math.Floor(center-half)))
		br.X = max(br.X, int(math.Ceil(center+half)))
	}
	return nil
}

func outsideCaption(s *d2target.Shape) bool {
	return (s.MarkdownWrapped || s.IsSequenceHeader() || s.SequenceRole == "note" || s.SequenceRole == "event" || s.SequenceRole == "span") && label.FromString(s.LabelPosition).IsOutside()
}

func portCenter(s *d2target.Shape, xOffset, yOffset int) *geo.Point {
	return geo.NewPoint(float64(s.Pos.X+xOffset)+float64(s.Width)/2, float64(s.Pos.Y+yOffset)+float64(s.Height)/2)
}

// ownsPort reports whether a rectangle has ports on its border.
func ownsPort(s *d2target.Shape, ports []*d2target.Shape) bool {
	return s.Type == d2target.ShapeRectangle && slices.ContainsFunc(ports, func(p *d2target.Shape) bool {
		return p.Level == s.Level+1 && strings.HasPrefix(p.ID, s.ID+".")
	})
}

// portCaption measures and draws wide characters, such as Chinese ones, in the
// two cells that they take in a terminal.
func portCaption(s *d2target.Shape) asciicanvas.Caption {
	return asciicanvas.Caption{Text: s.Label, DisplayWidth: true}
}

// Only a tab grows to contain its caption. Otherwise the endpoint is one
// cell on the owner's border, regardless of the length of the caption.
func (a *ASCIIartist) portBounds(s d2target.Shape, xOffset, yOffset int) (asciiroute.Point, asciiroute.Point) {
	center := portCenter(&s, xOffset, yOffset)
	x, y := a.calibrateXY(center.X, center.Y)
	at := asciiroute.Point{X: int(x), Y: int(y)}
	if s.PortMarker != "tab" {
		return at, at
	}
	cols, rows := portCaption(&s).Size()
	at.X -= cols/2 + 1
	at.Y -= rows/2 + 1
	return at, asciiroute.Point{X: at.X + cols + 1, Y: at.Y + rows + 1}
}

func (a *ASCIIartist) drawPort(s d2target.Shape, xOffset, yOffset int, chars Charset) {
	if s.Opacity == 0 {
		return
	}
	at, end := a.portBounds(s, xOffset, yOffset)
	switch s.PortMarker {
	case "tab":
		ctx := &asciishapes.Context{Canvas: a.canvas, Chars: a.chars}
		asciishapes.DrawBorder(ctx, at.X, at.Y, end.X, end.Y)
		if color.PaintVisibleThroughout(s.GetFontColor()) {
			a.canvas.DrawCaption(at.X+1, at.Y+1, portCaption(&s))
		}
		return
	case "square":
		marker := "□"
		if chars == ASCII {
			marker = "o"
		}
		a.canvas.Set(at.X, at.Y, marker)
	}
	if s.Label != "" && color.PaintVisibleThroughout(s.GetFontColor()) {
		// Keep a column of clearance on either side of the marker.
		box := geo.NewBox(geo.NewPoint(float64(at.X-1), float64(at.Y)), 3, 1)
		caption := portCaption(&s)
		cols, rows := caption.Size()
		p := label.FromString(s.LabelPosition).GetPointOnBox(box, 0, float64(cols), float64(rows))
		a.canvas.DrawCaption(int(p.X), int(p.Y), caption)
	}
}

// Keep explicit solid lines, endpoint labels, self-loops, and dashed replies
// on the ordinary route renderer.
func isDottedSeparator(c *d2target.Connection) bool {
	return c.SequenceRole == "message" && c.StrokeDash > 0 && len(c.Route) == 2 &&
		c.SrcArrow == d2target.NoArrowhead && c.DstArrow == d2target.NoArrowhead &&
		c.SrcLabel == nil && c.DstLabel == nil && c.Route[0].Y == c.Route[1].Y &&
		(!c.HasLabel() || label.FromString(c.LabelPosition).IsOnEdge())
}

func (a *ASCIIartist) drawSeparatorCaption(x, y int, c *d2target.Connection, caption asciicanvas.Caption) {
	// Leave one empty cell on either side of the inline caption.
	// On a separate row those spaces would erase an endpoint lifeline.
	above := caption
	caption.Text = " " + strings.ReplaceAll(caption.Text, "\n", " \n ") + " "
	x--
	// A proportional caption can occupy more cells on a terminal. Keep
	// the rule intact if the caption would consume it or cover an actor.
	columns, _ := a.calibrateXY(math.Abs(c.Route[1].X-c.Route[0].X), 0)
	lines := strings.Split(caption.Text, "\n")
	row := y + len(lines)/2
	width := 0
	for _, line := range lines {
		width = max(width, caption.LineWidth(line))
	}
	if width >= int(columns)-1 {
		a.canvas.DrawCaptionAbove(max(0, x+1), row, above)
		return
	}
	// Slide the caption within its own gap before adding an extra row.
	// This matters for left- and right-aligned labels around an activation.
	left, right := x+width/2, x+width/2
	for a.canvas.Get(left-1, row) == a.chars.Dot() {
		left--
	}
	for a.canvas.Get(right, row) == a.chars.Dot() {
		right++
	}
	if right-left >= width+2 {
		x = max(left+1, min(x, right-width-1))
	} else if right-left >= width {
		x = max(left, min(x, right-width))
	}
	for i, line := range lines {
		for j := range caption.LineWidth(line) {
			cell := a.canvas.Get(x+j, y+i)
			if cell != " " && cell != a.chars.Dot() {
				a.canvas.DrawCaptionAbove(max(0, x+1), row, above)
				return
			}
		}
	}
	a.canvas.DrawCaption(x, y, caption)
}

// Center the terminal glyphs in the same measured text box as the graphical
// exports. A fixed-width cell and a proportional SVG glyph have different widths.
func (a *ASCIIartist) sequenceCaptionCell(text d2target.Text, caption asciicanvas.Caption, topLeft *geo.Point, xOffset, yOffset int) (int, int) {
	x, y := a.calibrateXY(topLeft.X+float64(xOffset)+float64(text.LabelWidth)/2, topLeft.Y+float64(yOffset)+float64(text.LabelHeight)/2)
	width, height := caption.Size()
	return max(0, min(int(x)-width/2, a.canvas.Width()-width)), int(y) - height/2
}

func (a *ASCIIartist) sequenceCaptionCollides(x, y int, caption asciicanvas.Caption, outside bool) bool {
	for i, line := range strings.Split(caption.Text, "\n") {
		if y+i < 0 || y+i >= a.canvas.Height() {
			return true
		}
		width := caption.LineWidth(line)
		// Rounded labels can be disjoint yet read as one word, particularly
		// where a stepped message shares its row with an endpoint caption.
		if a.canvas.TouchesText(x, y+i, width) {
			return true
		}
		for j := range width {
			cell := a.canvas.Get(x+j, y+i)
			if outside && cell != "" && cell != " " && cell != a.chars.Vertical() {
				return true
			}
			switch cell {
			case "X", a.chars.ArrowLeft(), a.chars.ArrowRight(), a.chars.ArrowUp(), a.chars.ArrowDown():
				return true
			}
		}
	}
	return false
}

func (a *ASCIIartist) calibrateXY(x, y float64) (float64, float64) {
	xC := float64(math.Round((x / a.fw) * a.scale))
	yC := float64(math.Round((y / a.fh) * a.scale))
	return xC, yC
}

// A creation arrow ends at the middle of the header. Rounding its top
// and height separately can put the arrow on the top border. Anchor the
// middle row to the actual message, retaining the layout's other rows.
func (a *ASCIIartist) sequenceHeaderTop(s d2target.Shape, yOffset int) float64 {
	center := float64(s.Pos.Y) + float64(s.Height)/2
	for i := range a.diagram.Connections {
		c := &a.diagram.Connections[i]
		if c.SequenceRole != "message" || len(c.Route) != 2 {
			continue
		}
		var tip *geo.Point
		switch {
		case c.Dst == s.ID && c.DstArrow != d2target.NoArrowhead:
			tip = c.Route[1]
		case c.Src == s.ID && c.SrcArrow != d2target.NoArrowhead:
			tip = c.Route[0]
		}
		// The exported header position is an integer, the route can
		// still include a fractional pixel.
		if tip != nil && math.Abs(tip.Y-center) < 1 {
			_, middle := a.calibrateXY(0, tip.Y+float64(yOffset))
			_, height := a.calibrateXY(0, float64(s.Height))
			return (middle - math.Floor(height/2)) * a.fh / a.scale
		}
	}
	return float64(s.Pos.Y + yOffset)
}

func hasConnectionsAtRightEdge(shape d2target.Shape, connections []d2target.Connection, fontWidth float64) bool {
	shapeRight := float64(shape.Pos.X + shape.Width)
	shapeTop := float64(shape.Pos.Y)
	shapeBottom := float64(shape.Pos.Y + shape.Height)

	for _, conn := range connections {
		if len(conn.Route) == 0 {
			continue
		}

		firstPoint := conn.Route[0]
		lastPoint := conn.Route[len(conn.Route)-1]

		tolerance := fontWidth / 2

		if math.Abs(firstPoint.X-shapeRight) < tolerance &&
			firstPoint.Y >= shapeTop && firstPoint.Y <= shapeBottom {
			return true
		}

		if math.Abs(lastPoint.X-shapeRight) < tolerance &&
			lastPoint.Y >= shapeTop && lastPoint.Y <= shapeBottom {
			return true
		}
	}

	return false
}

func preserveShapeHeight(shape d2target.Shape, connections []d2target.Connection, fontHeight float64) bool {
	// A compact header occupies two row intervals: border, name, border.
	// Expanding it for centering exposes part of the lifeline in its body.
	if shape.IsSequenceHeader() && (shape.Type == d2target.ShapeRectangle || shape.Type == d2target.ShapeSquare) {
		return true
	}
	shapeTop := float64(shape.Pos.Y)
	shapeLeft := float64(shape.Pos.X)
	shapeRight := float64(shape.Pos.X + shape.Width)

	for _, conn := range connections {
		if len(conn.Route) < 2 {
			continue
		}

		// Check if route has horizontal segments connecting to top edge
		for i := 0; i < len(conn.Route)-1; i++ {
			p1 := conn.Route[i]
			p2 := conn.Route[i+1]

			// Check if this is a horizontal segment
			if math.Abs(p1.Y-p2.Y) < 0.1 {
				segmentY := p1.Y
				segmentLeft := math.Min(p1.X, p2.X)
				segmentRight := math.Max(p1.X, p2.X)

				tolerance := fontHeight

				// Check if horizontal segment connects to shape's top edge
				if math.Abs(segmentY-shapeTop) < tolerance &&
					segmentRight >= shapeLeft && segmentLeft <= shapeRight {
					return true
				}
			}
		}
	}

	return false
}
