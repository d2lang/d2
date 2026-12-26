package d2target

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/d2lang/util-go/go2"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/internal/boardpath"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
	"github.com/d2lang/d2/lib/textmeasure"
)

const (
	DEFAULT_SHAPE_STROKE_WIDTH = 2

	DEFAULT_ICON_SIZE = 32
	MAX_ICON_SIZE     = 64

	SHADOW_SIZE_X    = 3
	SHADOW_SIZE_Y    = 5
	THREE_DEE_OFFSET = 15
	MULTIPLE_OFFSET  = 10

	INNER_BORDER_OFFSET = 5

	BG_COLOR = color.N7
	FG_COLOR = color.N1

	MIN_ARROWHEAD_STROKE_WIDTH = 2
	ARROWHEAD_PADDING          = 2.

	DEFAULT_LABEL_FILL_OPACITY          = 0.86
	DEFAULT_LABEL_FILL_RADIUS           = 4.0
	ENDPOINT_LABEL_PAD_X                = 7
	ENDPOINT_LABEL_PAD_Y                = 2
	DEFAULT_ENDPOINT_LABEL_STROKE_WIDTH = 1.0

	CONNECTION_ICON_LABEL_GAP = 8
)

// DefaultLayoutEngine is used when neither the caller nor the diagram selects a layout.
const DefaultLayoutEngine = "tala"

var BorderOffset = geo.NewVector(5, 5)

type Config struct {
	AnimateProgress      *bool           `json:"animateProgress,omitempty"`
	AnimateProgressColor string          `json:"animateProgressColor,omitempty"`
	AnimateInterval      *int64          `json:"animateInterval,omitempty"` // Milliseconds per board.
	AnimateDuration      *int64          `json:"animateDuration,omitempty"` // Milliseconds for step transitions and linked layer zooms.
	Scale                *float64        `json:"scale,omitempty"`
	ForceAppendix        *bool           `json:"forceAppendix,omitempty"`
	Sketch               *bool           `json:"sketch"`
	ThemeID              *int64          `json:"themeID"`
	DarkThemeID          *int64          `json:"darkThemeID"`
	Pad                  *int64          `json:"pad"`
	Center               *bool           `json:"center"`
	LayoutEngine         *string         `json:"layoutEngine"`
	Title                string          `json:"title,omitempty"`
	Description          string          `json:"description,omitempty"`
	Background           string          `json:"background,omitempty"`
	ThemeOverrides       *ThemeOverrides `json:"themeOverrides,omitempty"`
	DarkThemeOverrides   *ThemeOverrides `json:"darkThemeOverrides,omitempty"`
	// Data is a data structure for holding user-defined data
	// useful for layout engines that allow users to configure within source code
	Data map[string]interface{} `json:"data,omitempty"`
}

// ResolveAnimateInterval returns the explicit render setting, falling back to
// the source configuration. A nil result leaves the output format's default intact.
func (c *Config) ResolveAnimateInterval(override *int64) *int64 {
	if override != nil || c == nil {
		return override
	}
	return c.AnimateInterval
}

// ResolveAnimateProgress defaults to showing progress when a positive playback
// interval was configured. A format's automatic interval does not count.
func (c *Config) ResolveAnimateProgress(override *bool, hasInterval bool) bool {
	if override != nil {
		return *override
	}
	if c != nil && c.AnimateProgress != nil {
		return *c.AnimateProgress
	}
	return hasInterval
}

// ResolveAnimateProgressColor gives a nonempty render setting precedence over the source.
func (c *Config) ResolveAnimateProgressColor(override string) string {
	if override != "" || c == nil {
		return override
	}
	return c.AnimateProgressColor
}

// ResolveTitle gives a nonempty render setting precedence over the source.
func (c *Config) ResolveTitle(override string) string {
	if override != "" || c == nil {
		return override
	}
	return c.Title
}

// ResolveDescription gives a nonempty render setting precedence over the source.
func (c *Config) ResolveDescription(override string) string {
	if override != "" || c == nil {
		return override
	}
	return c.Description
}

// ValidateBackground checks the optional canvas setting for SVG and PNG.
func ValidateBackground(value string) error {
	if value != "" && !strings.EqualFold(value, "transparent") {
		return fmt.Errorf(`expected "transparent", got %q`, value)
	}
	return nil
}

// ResolveBackground uses the source setting when the caller omits the option.
func (c *Config) ResolveBackground(override string) string {
	if override != "" || c == nil {
		return override
	}
	return c.Background
}

// CanvasFill applies the export setting only to the default canvas. Authored
// fills and other uses of the theme's background color keep their own paint.
func (d *Diagram) CanvasFill(override string) string {
	fill := d.Root.Fill
	if (fill == "" || fill == BG_COLOR) && strings.EqualFold(d.Config.ResolveBackground(override), "transparent") {
		return "transparent"
	}
	return fill
}

// ValidateAnimateProgressColor permits an unset override or a solid, opaque
// color with the same meaning in SVG and raster exports.
func ValidateAnimateProgressColor(paint string) error {
	if paint == "" || color.ColorHexRegex.MatchString(paint) {
		return nil
	}
	name := strings.ToLower(paint)
	if name != "transparent" && name != "currentcolor" && go2.Contains(color.NamedColors, name) {
		return nil
	}
	return fmt.Errorf("expected an opaque named color or a hex color (#RGB or #RRGGBB), got %q", paint)
}

// ResolveForceAppendix preserves an explicit false when the source enables footnotes.
func (c *Config) ResolveForceAppendix(override *bool) *bool {
	if override != nil || c == nil {
		return override
	}
	return c.ForceAppendix
}

type ThemeOverrides struct {
	N1  *string `json:"n1"`
	N2  *string `json:"n2"`
	N3  *string `json:"n3"`
	N4  *string `json:"n4"`
	N5  *string `json:"n5"`
	N6  *string `json:"n6"`
	N7  *string `json:"n7"`
	B1  *string `json:"b1"`
	B2  *string `json:"b2"`
	B3  *string `json:"b3"`
	B4  *string `json:"b4"`
	B5  *string `json:"b5"`
	B6  *string `json:"b6"`
	AA2 *string `json:"aa2"`
	AA4 *string `json:"aa4"`
	AA5 *string `json:"aa5"`
	AB4 *string `json:"ab4"`
	AB5 *string `json:"ab5"`
}

// Limits shared by D2 source compilation and callers supplying sampled targets.
const (
	MaxTweenDurationMS = 600_000
	TweenFPS           = 60
	// Keep the full sampling rate for transitions up to 4.8 seconds.
	MaxTweenFrames = 288
)

// TweenFrameCount rounds up so a positive transition always gets a sample.
func TweenFrameCount(durationMS int) int {
	ms := min(max(durationMS, 0), MaxTweenDurationMS)
	return min(MaxTweenFrames, (ms*TweenFPS+999)/1000)
}

type Diagram struct {
	Name   string  `json:"name"`
	Config *Config `json:"config,omitempty"`
	// See docs on the same field in d2graph to understand what it means.
	IsFolderOnly bool   `json:"isFolderOnly"`
	Description  string `json:"description,omitempty"`
	// SequenceDescription is an SVG fallback, separate from an authored description.
	SequenceDescription string `json:"sequenceDescription,omitempty"`
	// SequenceWidth keeps the unscaled column width available to renderers
	// that add footnotes to a sequence after layout.
	SequenceWidth  int64               `json:"sequenceWidth,omitempty"`
	FontFamily     *d2fonts.FontFamily `json:"fontFamily,omitempty"`
	MonoFontFamily *d2fonts.FontFamily `json:"monoFontFamily,omitempty"`

	Shapes      []Shape      `json:"shapes"`
	Connections []Connection `json:"connections"`

	Root   Shape   `json:"root"`
	Legend *Legend `json:"legend,omitempty"`
	// Maybe Icon can be used as a watermark in the root shape

	Layers    []*Diagram `json:"layers,omitempty"`
	Scenarios []*Diagram `json:"scenarios,omitempty"`
	Steps     []*Diagram `json:"steps,omitempty"`

	// TweenFrames are samples of this board's incoming transition,
	// starting at time zero. The board itself supplies the exact endpoint.
	TweenFrames     []*Diagram `json:"tweenFrames,omitempty"`
	TweenDurationMS int        `json:"tweenDurationMS,omitempty"`
	// TweenFrameEndsMS holds exclusive sample ends for nonuniform playback.
	// The authored endpoint takes over when the final sample ends.
	// Omit it for uniformly spaced samples.
	TweenFrameEndsMS []int `json:"tweenFrameEndsMS,omitempty"`
	// GridMotion keeps a common coordinate system for raster playback as cells reflow.
	GridMotion bool `json:"gridMotion,omitempty"`
	// HasCycleLayout includes local rings nested in other layouts. Their
	// outermost ink can be a custom path, a marker shoulder or a caption.
	HasCycleLayout bool `json:"hasCycleLayout,omitempty"`
	// LayoutContinuity means the board shares layout coordinates with its
	// layout predecessor. Animated scenarios can share coordinates with
	// the preceding sibling. Independent layers start their own coordinate system.
	LayoutContinuity bool `json:"layoutContinuity,omitempty"`
	// Canvas is a box the board's bounds always include. An animation with
	// annotations gives every board and frame the same canvas, so the picture
	// keeps one size while notes come and go.
	Canvas *MotionBox `json:"canvas,omitempty"`
}

type Legend struct {
	Label       string       `json:"label,omitempty"`
	Shapes      []Shape      `json:"shapes,omitempty"`
	Connections []Connection `json:"connections,omitempty"`
}

// TweenFrameEndMS returns the exclusive end of an existing sample on a
// whole-millisecond clock. Uniform sample boundaries round down.
func (d *Diagram) TweenFrameEndMS(i int) int {
	if len(d.TweenFrameEndsMS) != 0 {
		return d.TweenFrameEndsMS[i]
	}
	return int(int64(i+1) * int64(d.TweenDurationMS) / int64(len(d.TweenFrames)))
}

// renderChildren includes sampled frames for hashing, font subsetting and
// bounding boxes. Navigation only exposes the authored boards.
func (d *Diagram) renderChildren() [4][]*Diagram {
	return [4][]*Diagram{d.Layers, d.Scenarios, d.Steps, d.TweenFrames}
}

// ScenarioPredecessors identifies the parent or sibling on screen just before
// each drawable scenario. A folder consumes no time, but one of its children
// may interrupt the comparison.
func (d *Diagram) ScenarioPredecessors() map[*Diagram]*Diagram {
	bases := make(map[*Diagram]*Diagram)
	var last, lastScenarioParent *Diagram
	var visit func(board, scenarioParent *Diagram)
	visit = func(board, scenarioParent *Diagram) {
		if !board.IsFolderOnly {
			if scenarioParent != nil && (last == scenarioParent || lastScenarioParent == scenarioParent) {
				bases[board] = last
			}
			last, lastScenarioParent = board, scenarioParent
		}
		for _, layer := range board.Layers {
			visit(layer, nil)
		}
		for _, scenario := range board.Scenarios {
			visit(scenario, board)
		}
		for _, step := range board.Steps {
			visit(step, nil)
		}
	}
	visit(d, nil)
	return bases
}

func (d *Diagram) GetBoard(boardPath []string) *Diagram {
	board, _ := d.ResolveBoard(boardPath)
	return board
}

// ResolveBoard also returns the fully qualified path relative to d. A target
// may omit board namespaces, while a compiled shape link always includes them.
func (d *Diagram) ResolveBoard(path []string) (*Diagram, []string) {
	return boardpath.Resolve(d, path, func(b *Diagram) (string, []*Diagram, []*Diagram, []*Diagram) {
		return b.Name, b.Layers, b.Scenarios, b.Steps
	})
}

func (diagram Diagram) Bytes() ([]byte, error) {
	b1, err := marshalHashJSON(diagram.Shapes)
	if err != nil {
		return nil, err
	}
	b2, err := marshalHashJSON(diagram.Connections)
	if err != nil {
		return nil, err
	}
	b3, err := marshalHashJSON(diagram.Root)
	if err != nil {
		return nil, err
	}
	base := append(append(b1, b2...), b3...)

	if diagram.Config != nil {
		b, err := json.Marshal(diagram.Config)
		if err != nil {
			return nil, err
		}
		base = append(base, b...)
	}

	if diagram.TweenDurationMS != 0 {
		base = append(base, "tween-ms:"...)
		base = strconv.AppendInt(base, int64(diagram.TweenDurationMS), 10)
		for _, ms := range diagram.TweenFrameEndsMS {
			base = append(base, ',')
			base = strconv.AppendInt(base, int64(ms), 10)
		}
	}
	for _, group := range diagram.renderChildren() {
		for _, child := range group {
			frameBytes, err := child.Bytes()
			if err != nil {
				return nil, err
			}
			base = append(base, frameBytes...)
		}
	}
	return base, nil
}

// json.Marshal follows the declaration order of struct fields. Go 1.26
// reorganized net/url.URL, which otherwise changes diagram hashes (and every
// SVG identifier derived from them) without changing the diagram. Keep URL
// values in the order used through Go 1.25 for stable hashes across toolchains.
// This is applied only to Shape, Connection, and Root JSON used by Bytes.
func marshalHashJSON(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	// The only URL values in these types are icon fields. json.Marshal emits
	// compact field names and escapes quotation marks inside string values, so
	// this marker cannot be hidden by whitespace or matched inside label text.
	// Most diagrams have no icons; avoid decoding their entire JSON again.
	if !bytes.Contains(b, []byte(`"icon":{`)) {
		return b, nil
	}
	return stabilizeHashURLs(b)
}

var legacyURLFieldOrder = [...]string{
	"Scheme",
	"Opaque",
	"User",
	"Host",
	"Path",
	"RawPath",
	"OmitHost",
	"ForceQuery",
	"RawQuery",
	"Fragment",
	"RawFragment",
}

func stabilizeHashURLs(b []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	var out bytes.Buffer
	lastWrite := 0

	var walkValue func() error
	walkValue = func() error {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return nil
		}

		switch delim {
		case '{':
			for dec.More() {
				keyToken, err := dec.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok {
					return fmt.Errorf("decode diagram hash JSON: object key has type %T", keyToken)
				}
				if key != "icon" {
					if err := walkValue(); err != nil {
						return err
					}
					continue
				}

				valueStart, err := hashJSONValueStart(b, int(dec.InputOffset()))
				if err != nil {
					return err
				}
				var raw json.RawMessage
				if err := dec.Decode(&raw); err != nil {
					return fmt.Errorf("decode icon URL for stable diagram hash: %w", err)
				}
				if bytes.Equal(raw, []byte("null")) {
					continue
				}

				stable, err := stableHashURL(raw)
				if err != nil {
					return err
				}
				valueEnd := int(dec.InputOffset())
				if valueEnd < valueStart || valueEnd > len(b) {
					return fmt.Errorf("decode icon URL for stable diagram hash: invalid offsets %d:%d", valueStart, valueEnd)
				}
				out.Write(b[lastWrite:valueStart])
				out.Write(stable)
				lastWrite = valueEnd
			}
			closeToken, err := dec.Token()
			if err != nil {
				return err
			}
			if closeToken != json.Delim('}') {
				return fmt.Errorf("decode diagram hash JSON: got closing token %v, want }", closeToken)
			}
		case '[':
			for dec.More() {
				if err := walkValue(); err != nil {
					return err
				}
			}
			closeToken, err := dec.Token()
			if err != nil {
				return err
			}
			if closeToken != json.Delim(']') {
				return fmt.Errorf("decode diagram hash JSON: got closing token %v, want ]", closeToken)
			}
		default:
			return fmt.Errorf("decode diagram hash JSON: unexpected delimiter %q", delim)
		}
		return nil
	}

	if err := walkValue(); err != nil {
		return nil, err
	}
	out.Write(b[lastWrite:])
	return out.Bytes(), nil
}

func hashJSONValueStart(b []byte, keyEnd int) (int, error) {
	i := keyEnd
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	if i < len(b) && b[i] == ':' {
		i++
	}
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	if i >= len(b) {
		return 0, fmt.Errorf("decode icon URL for stable diagram hash: missing value")
	}
	return i, nil
}

func stableHashURL(raw json.RawMessage) ([]byte, error) {
	fields := make(map[string]json.RawMessage, len(legacyURLFieldOrder))
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("decode icon URL for stable diagram hash: %w", err)
	}
	if len(fields) != len(legacyURLFieldOrder) {
		return nil, fmt.Errorf("decode icon URL for stable diagram hash: got %d fields, want %d", len(fields), len(legacyURLFieldOrder))
	}

	var out bytes.Buffer
	out.WriteByte('{')
	for i, name := range legacyURLFieldOrder {
		value, ok := fields[name]
		if !ok {
			return nil, fmt.Errorf("decode icon URL for stable diagram hash: missing field %q", name)
		}
		if i > 0 {
			out.WriteByte(',')
		}
		out.WriteByte('"')
		out.WriteString(name)
		out.WriteString(`":`)
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

func (diagram Diagram) HasShape(condition func(Shape) bool) bool {
	for _, group := range diagram.renderChildren() {
		for _, child := range group {
			if child.HasShape(condition) {
				return true
			}
		}
	}
	for _, s := range diagram.Shapes {
		if condition(s) {
			return true
		}
	}
	return false
}

func (diagram Diagram) HashID(salt *string) (string, error) {
	bytes, err := diagram.Bytes()
	if err != nil {
		return "", err
	}
	h := fnv.New32a()
	h.Write(bytes)
	if salt != nil {
		h.Write([]byte(*salt))
	}
	// CSS names can't start with numbers, so prepend a little something
	return fmt.Sprintf("d2-%d", h.Sum32()), nil
}

func (diagram Diagram) NestedBoundingBox() (topLeft, bottomRight Point) {
	tl, br := diagram.BoundingBox()
	for _, group := range diagram.renderChildren() {
		for _, child := range group {
			tl2, br2 := child.NestedBoundingBox()
			tl.X = go2.Min(tl.X, tl2.X)
			tl.Y = go2.Min(tl.Y, tl2.Y)
			br.X = go2.Max(br.X, br2.X)
			br.Y = go2.Max(br.Y, br2.Y)
		}
	}
	return tl, br
}

func (diagram Diagram) BoundingBox() (topLeft, bottomRight Point) {
	inkTL, inkBR := diagram.InkBoundingBox()
	tl, br := inkTL, inkBR
	for _, a := range []*Annotation{diagram.Root.LeavingAnnotation, diagram.Root.Annotation} {
		if caption := a.CaptionBox(inkTL, inkBR); caption != nil {
			tl.X = min(tl.X, int(math.Floor(caption.TopLeft.X)))
			tl.Y = min(tl.Y, int(math.Floor(caption.TopLeft.Y)))
			br.X = max(br.X, int(math.Ceil(caption.TopLeft.X+caption.Width)))
			br.Y = max(br.Y, int(math.Ceil(caption.TopLeft.Y+caption.Height)))
		}
	}
	if c := diagram.Canvas; c != nil {
		tl.X, tl.Y = min(tl.X, c.X), min(tl.Y, c.Y)
		br.X, br.Y = max(br.X, c.X+c.Width), max(br.Y, c.Y+c.Height)
	}
	return tl, br
}

// InkBoundingBox bounds everything drawn on the board except its caption,
// which is placed under this box.
func (diagram Diagram) InkBoundingBox() (topLeft, bottomRight Point) {
	diagram = *diagram.WithIconLabelInsets()
	if len(diagram.Shapes) == 0 {
		return Point{0, 0}, Point{0, 0}
	}
	x1 := int(math.MaxInt32)
	y1 := int(math.MaxInt32)
	x2 := int(math.MinInt32)
	y2 := int(math.MinInt32)

	var maxBorder float64
	for i := range diagram.Shapes {
		maxBorder = max(maxBorder, diagram.Shapes[i].StrokeWidth/2)
		left, top, right, bottom := diagram.shapeInkBounds(&diagram.Shapes[i])
		x1, y1 = min(x1, left), min(y1, top)
		x2, y2 = max(x2, right), max(y2, bottom)
	}

	var widths map[string]float64
	for _, connection := range diagram.Connections {
		stroke := StrokeWidthExtent(connection.StrokeWidth)
		halfStroke := stroke/2 + stroke%2
		if connection.IconAnimation != nil {
			// Reserve the entire trip so playback keeps the same viewport across emissions.
			halfStroke = max(halfStroke, connection.IconSize()/2)
		}
		for _, point := range connection.Route {
			x1 = go2.Min(x1, int(math.Floor(point.X))-halfStroke)
			y1 = go2.Min(y1, int(math.Floor(point.Y))-halfStroke)
			x2 = go2.Max(x2, int(math.Ceil(point.X))+halfStroke)
			y2 = go2.Max(y2, int(math.Ceil(point.Y))+halfStroke)
		}

		if len(connection.Route) >= 2 && (connection.SrcArrow != NoArrowhead || connection.DstArrow != NoArrowhead) {
			for _, dst := range [2]bool{false, true} {
				r := connection.Route
				head, id, a, b := connection.SrcArrow, connection.Src, r[1], r[0]
				if dst {
					head, id, a, b = connection.DstArrow, connection.Dst, r[len(r)-2], r[len(r)-1]
				}
				if head == NoArrowhead || head == "" || connection.CenteredJunction(dst) {
					continue
				}
				w, h := head.InkDimensions(connection.StrokeWidth)
				// Most markers fit even at the largest border width.
				// Test a square, then the actual direction. Only build
				// the width index if a marker can expand the canvas.
				pad := w + h/2 + maxBorder
				if b.X-pad >= float64(x1) && b.X+pad <= float64(x2) && b.Y-pad >= float64(y1) && b.Y+pad <= float64(y2) {
					continue
				}
				if widths == nil {
					lo, hi, ok := projectedBounds(a, b, w+maxBorder, h, 0)
					if !ok || lo.X >= float64(x1) && hi.X <= float64(x2) && lo.Y >= float64(y1) && hi.Y <= float64(y2) {
						continue
					}
					widths = diagram.shapeStrokeWidths()
				}
				if lo, hi, ok := projectedBounds(a, b, w, h, widths[id]/2); ok {
					x1, y1 = min(x1, int(math.Floor(lo.X))), min(y1, int(math.Floor(lo.Y)))
					x2, y2 = max(x2, int(math.Ceil(hi.X))), max(y2, int(math.Ceil(hi.Y)))
				}
			}
		}

		if connection.HasLabel() {
			labelTL := connection.GetLabelTopLeft()
			// The background of a caption on an outer wire or loop can be
			// the outermost ink, even when the label itself fits.
			if connection.Fill != "" && connection.Opacity != 0 {
				l, t, w, h := connection.LabelFillBounds(math.Round(labelTL.X), math.Round(labelTL.Y))
				x1, y1 = min(x1, int(l)), min(y1, int(t))
				x2, y2 = max(x2, int(l+w)), max(y2, int(t+h))
			}
			x1 = go2.Min(x1, int(labelTL.X))
			y1 = go2.Min(y1, int(labelTL.Y))
			x2 = go2.Max(x2, int(labelTL.X)+connection.LabelWidth)
			y2 = go2.Max(y2, int(labelTL.Y)+connection.LabelHeight)
		}
		if icon := connection.GetIconPosition(); icon != nil {
			x1, y1 = min(x1, int(math.Floor(icon.X))), min(y1, int(math.Floor(icon.Y)))
			x2, y2 = max(x2, int(math.Ceil(icon.X))+connection.IconSize()), max(y2, int(math.Ceil(icon.Y))+connection.IconSize())
		}
		for i, end := range [2]*Text{connection.SrcLabel, connection.DstLabel} {
			if end == nil || end.Label == "" {
				continue
			}
			labelTL := connection.GetArrowheadLabelPosition(i == 1)
			strokePad := 0
			if end.HasEndpointLabelStroke() {
				strokePad = StrokeWidthExtent(end.LabelStrokeWidth / 2)
			}
			x1 = min(x1, int(math.Floor(labelTL.X))-strokePad)
			y1 = min(y1, int(math.Floor(labelTL.Y))-strokePad)
			x2 = max(x2, int(math.Ceil(labelTL.X))+end.LabelWidth+strokePad)
			y2 = max(y2, int(math.Ceil(labelTL.Y))+end.LabelHeight+strokePad)
		}
	}

	// Annotations sit outside layout, so the viewport grows to hold them. A
	// frame that has drawn only part of a mark still reserves all of it.
	for _, mark := range diagram.annotationMarks(false) {
		if len(mark.Strokes) != 0 {
			mx1, my1, mx2, my2 := mark.Bounds()
			x1, y1 = min(x1, int(math.Floor(mx1))), min(y1, int(math.Floor(my1)))
			x2, y2 = max(x2, int(math.Ceil(mx2))), max(y2, int(math.Ceil(my2)))
		}
		if box := mark.LabelBox; box != nil {
			x1, y1 = min(x1, int(math.Floor(box.TopLeft.X))), min(y1, int(math.Floor(box.TopLeft.Y)))
			x2, y2 = max(x2, int(math.Ceil(box.TopLeft.X+box.Width))), max(y2, int(math.Ceil(box.TopLeft.Y+box.Height)))
		}
	}

	return Point{x1, y1}, Point{x2, y2}
}

// shapeInkBounds includes the complete painted group before enclosing it in
// integer viewport coordinates. Only this shape moves with its translation.
func (diagram *Diagram) shapeInkBounds(targetShape *Shape) (x1, y1, x2, y2 int) {
	stroke := StrokeWidthExtent(targetShape.StrokeWidth)
	halfStroke := stroke/2 + stroke%2
	x1, y1 = targetShape.Pos.X-halfStroke, targetShape.Pos.Y-halfStroke
	x2, y2 = targetShape.Pos.X+targetShape.Width+halfStroke, targetShape.Pos.Y+targetShape.Height+halfStroke
	if diagram.HasCycleLayout {
		// Custom silhouettes use pixel-snapped relative commands. A
		// callout tail, diamond corner or wide C4 head can extend past
		// the nominal box. Cubics stay in their control polygon.
		include := func(p geo.Point) {
			h := targetShape.StrokeWidth / 2
			x1, y1 = min(x1, int(math.Floor(p.X-h))), min(y1, int(math.Floor(p.Y-h)))
			x2, y2 = max(x2, int(math.Ceil(p.X+h))), max(y2, int(math.Ceil(p.Y+h)))
		}
		for _, path := range shape.GetPathCommands(targetShape.Geometry()) {
			for _, cmd := range path {
				if cmd.Kind == geo.PathCommandCubic {
					include(cmd.Control1)
					include(cmd.Control2)
				}
				if cmd.Kind != geo.PathCommandClose {
					include(cmd.End)
				}
			}
		}
	}
	if targetShape.Type == ShapeC4Person {
		headRadius := int(float64(targetShape.Width) * 0.22)
		headCenterY := int(float64(targetShape.Height) * 0.18)
		headTop := targetShape.Pos.Y + headCenterY - headRadius
		y1 = go2.Min(y1, headTop-stroke)
	}

	if targetShape.Tooltip != "" || targetShape.Link != "" {
		if targetShape.TooltipPosition != "" {
			tooltipMinX, tooltipMinY, tooltipMaxX, tooltipMaxY := calculateTooltipBounds(*targetShape, diagram.FontFamily, diagram.MonoFontFamily)
			x1 = go2.Min(x1, tooltipMinX)
			y1 = go2.Min(y1, tooltipMinY)
			x2 = go2.Max(x2, tooltipMaxX)
			y2 = go2.Max(y2, tooltipMaxY)
		}
		if tip, link, ok := targetShape.SequenceAppendixCenters(); ok {
			x1 = min(x1, link.X-AppendixIconRadius)
			x2 = max(x2, tip.X+AppendixIconRadius)
			y1 = min(y1, tip.Y-AppendixIconRadius)
			y2 = max(y2, tip.Y+AppendixIconRadius)
		} else if targetShape.TooltipPosition == "" {
			y1 = go2.Min(y1, targetShape.Pos.Y-stroke-AppendixIconRadius)
			x2 = go2.Max(x2, targetShape.Pos.X+stroke+targetShape.Width+AppendixIconRadius)
		}
	}
	if targetShape.Shadow {
		y2 = go2.Max(y2, targetShape.Pos.Y+targetShape.Height+halfStroke+SHADOW_SIZE_Y)
		x2 = go2.Max(x2, targetShape.Pos.X+targetShape.Width+halfStroke+SHADOW_SIZE_X)
	}

	if targetShape.ThreeDee {
		offsetY := THREE_DEE_OFFSET
		if targetShape.Type == ShapeHexagon {
			offsetY /= 2
		}
		y1 = go2.Min(y1, targetShape.Pos.Y-offsetY-stroke)
		x2 = go2.Max(x2, targetShape.Pos.X+THREE_DEE_OFFSET+targetShape.Width+stroke)
	}
	if targetShape.Multiple {
		y1 = go2.Min(y1, targetShape.Pos.Y-MULTIPLE_OFFSET-stroke)
		x2 = go2.Max(x2, targetShape.Pos.X+MULTIPLE_OFFSET+targetShape.Width+stroke)
	}

	iconPosition := label.FromString(targetShape.IconPosition)
	if targetShape.Icon != nil && targetShape.Type != ShapeImage && (iconPosition.IsOutside() || iconPosition.IsBorder() || targetShape.HasSequenceTitleIcon()) {
		box := geo.NewBox(geo.NewPoint(float64(targetShape.Pos.X), float64(targetShape.Pos.Y)), float64(targetShape.Width), float64(targetShape.Height))
		s := shape.NewShape(DSL_SHAPE_TO_SHAPE_TYPE[targetShape.Type], box)
		if targetShape.Type == ShapeCloud && targetShape.ContentAspectRatio != nil {
			s.SetInnerBoxAspectRatio(*targetShape.ContentAspectRatio)
		}
		icon := targetShape.IconBounds(s)
		x1 = min(x1, int(math.Floor(icon.TopLeft.X)))
		y1 = min(y1, int(math.Floor(icon.TopLeft.Y)))
		x2 = max(x2, int(math.Ceil(icon.TopLeft.X+icon.Width)))
		y2 = max(y2, int(math.Ceil(icon.TopLeft.Y+icon.Height)))
	}

	if targetShape.Label != "" {
		position := label.FromString(targetShape.LabelPosition)
		box := geo.NewBox(geo.NewPoint(float64(targetShape.Pos.X), float64(targetShape.Pos.Y)), float64(targetShape.Width), float64(targetShape.Height))
		if position.IsOutside() || position.IsBorder() {
			box = targetShape.OuterLabelBox(box)
		}
		labelTL := targetShape.LabelTopLeft(position, box)
		left, top := int(labelTL.X), int(labelTL.Y)
		right, bottom := left+targetShape.LabelWidth, top+targetShape.LabelHeight
		if position.IsBorder() || diagram.HasCycleLayout && position.IsOutside() {
			left, top = int(math.Floor(labelTL.X)), int(math.Floor(labelTL.Y))
			right = int(math.Ceil(labelTL.X + float64(targetShape.LabelWidth)))
			bottom = int(math.Ceil(labelTL.Y + float64(targetShape.LabelHeight)))
		}
		x1, y1 = min(x1, left), min(y1, top)
		x2, y2 = max(x2, right), max(y2, bottom)
	}
	if p := targetShape.MotionOffset; p != nil {
		x1 += int(math.Floor(p.X))
		y1 += int(math.Floor(p.Y))
		x2 += int(math.Ceil(p.X))
		y2 += int(math.Ceil(p.Y))
	}
	return
}

func CalculateTooltipPosition(shapeX, shapeY, shapeWidth, shapeHeight float64, tooltipWidth, tooltipHeight int, position string) (x, y float64) {
	padding := 10.0

	switch position {
	case "top-left":
		x = shapeX
		y = shapeY - float64(tooltipHeight) - padding
	case "top-center":
		x = shapeX + shapeWidth/2 - float64(tooltipWidth)/2
		y = shapeY - float64(tooltipHeight) - padding
	case "top-right":
		x = shapeX + shapeWidth - float64(tooltipWidth)
		y = shapeY - float64(tooltipHeight) - padding
	case "center-left":
		x = shapeX - float64(tooltipWidth) - padding
		y = shapeY + shapeHeight/2 - float64(tooltipHeight)/2
	case "center-right":
		x = shapeX + shapeWidth + padding
		y = shapeY + shapeHeight/2 - float64(tooltipHeight)/2
	case "bottom-left":
		x = shapeX
		y = shapeY + shapeHeight + padding
	case "bottom-center":
		x = shapeX + shapeWidth/2 - float64(tooltipWidth)/2
		y = shapeY + shapeHeight + padding
	case "bottom-right":
		x = shapeX + shapeWidth - float64(tooltipWidth)
		y = shapeY + shapeHeight + padding
	default:
		x = shapeX + shapeWidth/2 - float64(tooltipWidth)/2
		y = shapeY - float64(tooltipHeight) - padding
	}

	return x, y
}

func calculateTooltipBounds(targetShape Shape, diagramFontFamily, diagramMonoFontFamily *d2fonts.FontFamily) (minX, minY, maxX, maxY int) {
	if targetShape.Tooltip == "" || targetShape.TooltipPosition == "" {
		return 0, 0, 0, 0
	}

	var tooltipWidth, tooltipHeight int

	ruler, err := textmeasure.NewRuler()
	if err != nil {
		textLength := len(targetShape.Tooltip)
		tooltipWidth = go2.Min(textLength*8+20, 200)
		tooltipHeight = 30
	} else {
		fontFamily := diagramFontFamily
		if fontFamily == nil {
			family := d2fonts.SourceSansPro
			fontFamily = &family
		}
		monoFontFamily := diagramMonoFontFamily
		if monoFontFamily == nil {
			family := d2fonts.SourceCodePro
			monoFontFamily = &family
		}
		if strings.EqualFold(targetShape.FontFamily, "mono") {
			fontFamily = monoFontFamily
		} else if targetShape.FontFamily != "" && !strings.EqualFold(targetShape.FontFamily, "default") {
			if family, ok := d2fonts.LookupFamily(targetShape.FontFamily); ok {
				fontFamily = &family
			}
		}

		layout, err := textmeasure.LayoutMarkdownCallout(targetShape.Tooltip, ruler, fontFamily, monoFontFamily, d2fonts.FONT_SIZE_M)
		if err != nil {
			textLength := len(targetShape.Tooltip)
			tooltipWidth = go2.Min(textLength*8+20, 200)
			tooltipHeight = 30
		} else {
			tooltipWidth = layout.Width + 20
			tooltipHeight = layout.Height + 20
		}
	}

	shapeX := float64(targetShape.Pos.X)
	shapeY := float64(targetShape.Pos.Y)
	shapeWidth := float64(targetShape.Width)
	shapeHeight := float64(targetShape.Height)

	x, y := CalculateTooltipPosition(shapeX, shapeY, shapeWidth, shapeHeight, tooltipWidth, tooltipHeight, targetShape.TooltipPosition)

	minX = int(math.Floor(x))
	minY = int(math.Floor(y))
	maxX = int(math.Ceil(x)) + tooltipWidth
	maxY = int(math.Ceil(y)) + tooltipHeight

	return minX, minY, maxX, maxY
}

func (diagram Diagram) GetNestedCorpus() string {
	var corpus strings.Builder
	diagram.appendNestedCorpus(&corpus)
	return corpus.String()
}

func (diagram Diagram) appendNestedCorpus(corpus *strings.Builder) {
	diagram.appendCorpus(corpus)
	for _, group := range diagram.renderChildren() {
		for _, child := range group {
			child.appendNestedCorpus(corpus)
		}
	}
}

func (diagram Diagram) GetCorpus() string {
	var corpus strings.Builder
	diagram.appendCorpus(&corpus)
	return corpus.String()
}

func (diagram Diagram) appendCorpus(corpus *strings.Builder) {
	appendixCount := 0
	if a := diagram.Root.Annotation; a != nil {
		corpus.WriteString(a.Label)
	}
	if a := diagram.Root.LeavingAnnotation; a != nil {
		corpus.WriteString(a.Label)
	}
	for _, s := range diagram.Shapes {
		corpus.WriteString(s.Label)
		if s.Annotation != nil {
			corpus.WriteString(s.Annotation.Label)
		}
		if s.LeavingAnnotation != nil {
			corpus.WriteString(s.LeavingAnnotation.Label)
		}
		if s.Tooltip != "" {
			corpus.WriteString(s.Tooltip)
			appendixCount++
			corpus.WriteString(strconv.Itoa(appendixCount))
		}
		if s.Link != "" {
			corpus.WriteString(s.Link)
			appendixCount++
			corpus.WriteString(strconv.Itoa(appendixCount))
		}
		corpus.WriteString(s.PrettyLink)
		if s.Type == ShapeClass {
			for _, cf := range s.Fields {
				corpus.WriteString(cf.Text(0).Text)
				corpus.WriteString(cf.VisibilityToken())
			}
			for _, cm := range s.Methods {
				corpus.WriteString(cm.Text(0).Text)
				corpus.WriteString(cm.VisibilityToken())
			}
		}
		if s.Type == ShapeSQLTable {
			keyLayout := s.PrimaryKeyLayout()
			for index, c := range s.Columns {
				columnTexts := c.Texts(0)
				constraint, _ := keyLayout.Constraint(index, columnTexts[2].Text)
				columnTexts[2].Text = constraint
				for _, t := range columnTexts {
					corpus.WriteString(t.Text)
				}
				corpus.WriteString(constraint)
			}
		}
	}
	for _, c := range diagram.Connections {
		corpus.WriteString(SequenceCaption(c.SequenceOrdinal(), c.Label))
		if c.Annotation != nil {
			corpus.WriteString(c.Annotation.Label)
		}
		if c.LeavingAnnotation != nil {
			corpus.WriteString(c.LeavingAnnotation.Label)
		}
		if c.SrcLabel != nil {
			corpus.WriteString(c.SrcLabel.Label)
		}
		if c.DstLabel != nil {
			corpus.WriteString(c.DstLabel.Label)
		}
	}

	if diagram.Legend != nil {
		if diagram.Legend.Label != "" {
			corpus.WriteString(diagram.Legend.Label)
		} else {
			corpus.WriteString("Legend")
		}
		for _, s := range diagram.Legend.Shapes {
			corpus.WriteString(s.Label)
		}
		for _, c := range diagram.Legend.Connections {
			corpus.WriteString(SequenceCaption(c.SequenceOrdinal(), c.Label))
		}
	}
}

// ResolveFontFamily returns the configured font for a diagram text role.
func (diagram *Diagram) ResolveFontFamily(role string) d2fonts.FontFamily {
	if strings.EqualFold(role, "mono") {
		if diagram.MonoFontFamily != nil && *diagram.MonoFontFamily != "" {
			return *diagram.MonoFontFamily
		}
		return d2fonts.SourceCodePro
	}
	if role != "" && !strings.EqualFold(role, "default") {
		if family, ok := d2fonts.LookupFamily(role); ok {
			return family
		}
	}
	if diagram.FontFamily != nil && *diagram.FontFamily != "" {
		return *diagram.FontFamily
	}
	return d2fonts.SourceSansPro
}

func NewDiagram() *Diagram {
	return &Diagram{
		Root: Shape{
			Fill: BG_COLOR,
		},
	}
}

// MotionClip is the visible rectangle of an unfolding grid cell, in diagram coordinates.
type MotionClip struct {
	Point
	Width  int `json:"width"`
	Height int `json:"height"`
}

// MotionBox holds reference bounds in diagram coordinates during an animation.
type MotionBox = MotionClip

// SketchFillTransition describes the pencil shading on one sampled frame.
type SketchFillTransition struct {
	From     string  `json:"from"`
	To       string  `json:"to"`
	Progress float64 `json:"progress"`
}

type Shape struct {
	ID   string `json:"id"`
	Type string `json:"type"`

	// PortMarker distinguishes a named endpoint from an ordinary rectangle
	// or text shape in renderers with their own sizing rules.
	PortMarker string `json:"portMarker,omitempty"`

	// SequenceRole preserves the v2 timeline role independently of shape geometry and paint order.
	SequenceRole string `json:"sequenceRole,omitempty"`
	// SequenceRepeatOf identifies the participant whose footnotes a repeated header shares.
	SequenceRepeatOf     string   `json:"sequenceRepeatOf,omitempty"`
	SequenceAppendixLeft bool     `json:"sequenceAppendixLeft,omitempty"`
	MarkdownWrapped      bool     `json:"markdownWrapped,omitempty"`
	WrappedLabel         string   `json:"wrappedLabel,omitempty"`
	Classes              []string `json:"classes,omitempty"`

	// MotionOffset preserves the fractional translation of a sampled shape. Pos
	// remains the integer coordinate used by layout and static render targets.
	// A non-nil zero denotes an integer sample on a continuous trajectory.
	MotionOffset *geo.Point `json:"motionOffset,omitempty"`
	// Only intermediate grid frames carry a viewport, caption anchor or LaTeX scale.
	MotionScale        float64     `json:"motionScale,omitempty"`
	MotionClip         *MotionClip `json:"motionClip,omitempty"`
	MotionLabelTopLeft *Point      `json:"motionLabelTopLeft,omitempty"`
	// MotionLabelBox holds the authored body bounds for a stationary inside label.
	MotionLabelBox *MotionBox    `json:"motionLabelBox,omitempty"`
	RowReveal      *SQLRowReveal `json:"rowReveal,omitempty"`
	// OutlineProgress traces an incoming container frame in a transition sample.
	OutlineProgress *float64 `json:"outlineProgress,omitempty"`

	Pos    Point `json:"pos"`
	Width  int   `json:"width"`
	Height int   `json:"height"`

	Opacity       float64 `json:"opacity"`
	StrokeDash    float64 `json:"strokeDash"`
	StrokeWidth   float64 `json:"strokeWidth"`
	StrokeOpacity float64 `json:"strokeOpacity,omitempty"`

	BorderRadius int `json:"borderRadius"`

	Fill                 string                `json:"fill"`
	FillPattern          string                `json:"fillPattern,omitempty"`
	FillPatternColor     string                `json:"fillPatternColor,omitempty"`
	SketchFillTransition *SketchFillTransition `json:"sketchFillTransition,omitempty"`
	Stroke               string                `json:"stroke"`

	Animated     bool `json:"animated"`
	Shadow       bool `json:"shadow"`
	ThreeDee     bool `json:"3d"`
	Multiple     bool `json:"multiple"`
	DoubleBorder bool `json:"double-border"`

	Tooltip          string        `json:"tooltip"`
	Link             string        `json:"link"`
	PrettyLink       string        `json:"prettyLink,omitempty"`
	Icon             *url.URL      `json:"icon"`
	IconBorderRadius int           `json:"iconBorderRadius,omitempty"`
	IconPosition     string        `json:"iconPosition"`
	ImageFit         ImageFit      `json:"imageFit,omitempty"`
	ImagePosition    ImagePosition `json:"imagePosition,omitempty"`

	// Whether the shape should allow shapes behind it to bleed through
	// Currently just used for sequence diagram groups
	Blend bool `json:"blend"`

	Class
	SQLTable

	ContentAspectRatio *float64 `json:"contentAspectRatio,omitempty"`

	Text

	LabelPosition   string `json:"labelPosition,omitempty"`
	TooltipPosition string `json:"tooltipPosition,omitempty"`

	// Annotation is drawn over the shape without taking part in layout. On a
	// diagram's root it is the board's caption.
	Annotation *Annotation `json:"annotation,omitempty"`
	// LeavingAnnotation is the previous board's annotation while a sampled
	// frame erases it.
	LeavingAnnotation *Annotation `json:"leavingAnnotation,omitempty"`

	ZIndex int `json:"zIndex"`
	Level  int `json:"level"`

	// These are used for special shapes, sql_table and class
	PrimaryAccentColor   string `json:"primaryAccentColor,omitempty"`
	SecondaryAccentColor string `json:"secondaryAccentColor,omitempty"`
	NeutralAccentColor   string `json:"neutralAccentColor,omitempty"`
}

// RenderedPosition includes a moving shape's fractional translation in diagram coordinates.
func (s *Shape) RenderedPosition() geo.Point {
	p := geo.Point{X: float64(s.Pos.X), Y: float64(s.Pos.Y)}
	if offset := s.MotionOffset; offset != nil {
		p.X += offset.X
		p.Y += offset.Y
	}
	return p
}

func (s *Shape) renderedBox() *geo.Box {
	p := s.RenderedPosition()
	return geo.NewBox(&p, float64(s.Width), float64(s.Height))
}

// paintedBox returns the shape's rendered box expanded for top-right 3D
// extrusions and multiple-card offsets drawn by the renderers.
func (s *Shape) paintedBox() *geo.Box {
	box := s.renderedBox()
	dx, dy := s.paintedEffectOffset()
	if dx == 0 && dy == 0 {
		return box
	}
	return geo.NewBox(geo.NewPoint(box.TopLeft.X, box.TopLeft.Y-float64(dy)), box.Width+float64(dx), box.Height+float64(dy))
}

func (s *Shape) paintedEffectOffset() (dx, dy int) {
	if s.ThreeDee {
		switch s.Type {
		case "", ShapeRectangle, ShapeSquare, ShapeSequenceDiagram, ShapeSequenceDiagramV2,
			ShapeSequenceDiagramEdgeGroup, ShapeSequenceDiagramActorGroup, ShapeSequenceDiagramActor, ShapeHierarchy:
			return THREE_DEE_OFFSET, THREE_DEE_OFFSET
		case ShapeHexagon:
			return THREE_DEE_OFFSET, THREE_DEE_OFFSET / 2
		}
	}
	if s.Multiple {
		switch s.Type {
		case ShapeClass, ShapeSQLTable, ShapeImage, ShapeText, ShapeCode:
			return 0, 0
		default:
			return MULTIPLE_OFFSET, MULTIPLE_OFFSET
		}
	}
	return 0, 0
}

// Geometry returns the same outline and inner content box used for rendering.
func (s *Shape) Geometry() shape.Shape {
	return s.geometry(s.Pos, s.Width, s.Height)
}

func (s *Shape) geometry(pos Point, width, height int) shape.Shape {
	g := shape.NewShape(DSL_SHAPE_TO_SHAPE_TYPE[s.Type], geo.NewBox(
		geo.NewPoint(float64(pos.X), float64(pos.Y)), float64(width), float64(height)))
	if s.Type == ShapeCloud && s.ContentAspectRatio != nil {
		g.SetInnerBoxAspectRatio(*s.ContentAspectRatio)
	}
	return g
}

// LabelBox is the outline or inside label placement box anchoring a caption.
func (s *Shape) LabelBox(position label.Position, outline shape.Shape) *geo.Box {
	if position.IsOutside() || position.IsBorder() {
		return s.OuterLabelBox(outline.GetBox())
	}
	return s.InsideLabelBox(outline, position)
}

// InsideLabelBox returns the placement box for an inside label on outline.
// Syntax-highlighted code blocks stay in the shape's main inner box because
// they paint a full shape-sized background frame from box.TopLeft.
func (s *Shape) InsideLabelBox(outline shape.Shape, position label.Position) *geo.Box {
	if s.SequenceRole == "note" && s.Type == ShapePage {
		return shape.PageNoteLabelBox(outline, position, float64(s.LabelWidth), float64(s.LabelHeight))
	}
	if s.Language != "" && s.Language != "latex" && s.Language != "markdown" {
		return outline.GetInnerBox()
	}
	return shape.GetInsideLabelBox(
		outline,
		position,
		label.PADDING,
		float64(s.LabelWidth),
		float64(s.LabelHeight),
	)
}

// LabelTopLeft resolves both ordinary captions and intermediate animation anchors.
func (s *Shape) LabelTopLeft(position label.Position, box *geo.Box) *geo.Point {
	if p := s.MotionLabelTopLeft; p != nil {
		return geo.NewPoint(float64(p.X), float64(p.Y))
	}
	if b := s.MotionLabelBox; b != nil {
		box = s.InsideLabelBox(s.geometry(b.Point, b.Width, b.Height), position)
	}
	// Anchor the title and its icon together, then return the start of the text.
	if s.HasSequenceTitleIcon() {
		pt := position.GetPointOnBox(box, label.PADDING, float64(s.LabelWidth)+SequenceTitleIconWidth, float64(s.LabelHeight))
		pt.X += SequenceTitleIconWidth
		return pt
	}
	return position.GetPointOnBox(box, label.PADDING, float64(s.LabelWidth), float64(s.LabelHeight))
}

// CodeBlockBounds places code inside a v2 page note. Other code backgrounds
// fill their enclosing shape's inner box (matching GetBox for code/rectangle
// shapes and staying within the body below a package shape's top tab).
func (s *Shape) CodeBlockBounds() *geo.Box {
	outline := s.Geometry()
	position := label.FromString(s.LabelPosition)
	if s.SequenceRole != "note" || position == label.Unset {
		return outline.GetInnerBox()
	}
	topLeft := s.LabelTopLeft(position, s.LabelBox(position, outline))
	return geo.NewBox(topLeft, float64(s.LabelWidth), float64(s.LabelHeight))
}

// ResolveGradientAngles applies the paint box for each CSS degree angle.
// Renderers call it on their local shape before creating paint resources.
func (s *Shape) ResolveGradientAngles() {
	w, h := float64(s.Width), float64(s.Height)
	s.Fill, s.Stroke = color.GradientForBox(s.Fill, w, h), color.GradientForBox(s.Stroke, w, h)
	lw, lh := float64(s.LabelWidth), float64(s.LabelHeight)
	s.Color, s.LabelFill = color.GradientForBox(s.Color, lw, lh), color.GradientForBox(s.LabelFill, lw, lh)
}

// ResolveGradientAngles uses the route box shared by the shaft and markers,
// and the label box for foreground and background text paints.
func (c *Connection) ResolveGradientAngles() {
	if strings.HasPrefix(c.Stroke, "linear-gradient(") && strings.Contains(c.Stroke, "deg") {
		box := c.GradientBounds()
		c.Stroke = color.GradientForBox(c.Stroke, box.Width, box.Height)
	}
	lw, lh := float64(c.LabelWidth), float64(c.LabelHeight)
	c.Color = color.GradientForBox(c.Color, lw, lh)
	_, _, width, height := c.LabelFillBounds(0, 0)
	c.Fill = color.GradientForBox(c.Fill, width, height)
	resolveEnd := func(end *Text) *Text {
		if end == nil {
			return nil
		}
		padX, padY := end.EndpointLabelPadding()
		tw, th := float64(end.LabelWidth-2*padX), float64(end.LabelHeight-2*padY)
		ew, eh := float64(end.LabelWidth), float64(end.LabelHeight)
		resolvedColor := color.GradientForBox(end.Color, tw, th)
		resolvedFill := color.GradientForBox(end.LabelFill, ew, eh)
		resolvedStroke := color.GradientForBox(end.LabelStroke, ew, eh)
		if resolvedColor == end.Color && resolvedFill == end.LabelFill && resolvedStroke == end.LabelStroke {
			return end
		}
		cloned := *end
		cloned.Color = resolvedColor
		cloned.LabelFill = resolvedFill
		cloned.LabelStroke = resolvedStroke
		return &cloned
	}
	c.SrcLabel = resolveEnd(c.SrcLabel)
	c.DstLabel = resolveEnd(c.DstLabel)
}

// LabelFillBounds returns the painted background of the connection label.
// Plain captions and sequence formulas use a padded background. Markdown paints its viewport.
func (c *Connection) LabelFillBounds(x, y float64) (left, top, width, height float64) {
	width, height = float64(c.LabelWidth), float64(c.LabelHeight)
	if c.Language == "" || c.Language == "latex" && c.SequenceRole == "message" {
		return x - 5, y - 2, width + 10, height + 4
	}
	return x, y, width, height
}

// CanShadeSketchFill reports whether the shape has a single solid sketch surface.
func (s *Shape) CanShadeSketchFill() bool {
	if s.ThreeDee || s.Multiple || (s.FillPattern != "" && s.FillPattern != "none") {
		return false
	}
	switch s.Type {
	case ShapeText, ShapeCode, ShapeImage, ShapeClass, ShapeSQLTable:
		return false
	}
	return validSketchFillPaint(s.Fill)
}

func validSketchFillPaint(paint string) bool {
	return color.IsThemeColor(paint) || (!color.IsGradient(paint) && color.ValidColor(paint))
}

// IsSequenceHeader also recognizes repeated participants drawn at a checkpoint
// or mirrored at the bottom of the diagram.
func (s *Shape) IsSequenceHeader() bool {
	return s.SequenceRole == "actor" || s.SequenceRole == "repeat"
}

func (s Shape) GetFontColor() string {
	if s.Type == ShapeClass || s.Type == ShapeSQLTable {
		if !color.IsThemeColor(s.Color) {
			return s.Color
		}
		return s.Stroke
	}
	if s.Color != color.Empty {
		return s.Color
	}
	return color.N1
}

// TODO remove this function, just set fields on themeable
func (s Shape) CSSStyle() string {
	out := ""

	out += "stroke-width:" + svg.FormatFloat(s.StrokeWidth) + ";"
	if s.StrokeOpacity > 0 && s.StrokeOpacity < 1 {
		out += "stroke-opacity:" + svg.FormatFloat(s.StrokeOpacity) + ";"
	}
	if s.StrokeDash != 0 {
		dashSize, gapSize := svg.GetStrokeDashAttributes(s.StrokeWidth, s.StrokeDash)
		out += "stroke-dasharray:" + svg.FormatFloat(dashSize) + "," + svg.FormatFloat(gapSize) + ";"
	}

	return out
}

func (s *Shape) SetType(t string) {
	// Some types are synonyms of other types, but with hinting for autolayout
	// They should only have one representation in the final export
	if strings.EqualFold(t, ShapeCircle) {
		t = ShapeOval
	} else if strings.EqualFold(t, ShapeSquare) || strings.EqualFold(t, ShapeHierarchy) {
		t = ShapeRectangle
	}
	s.Type = strings.ToLower(t)
}

func (s Shape) GetZIndex() int {
	return s.ZIndex
}

func (s Shape) GetID() string {
	return s.ID
}

// AppendixLinkText returns the text listed in a static export's appendix for
// the shape's link, or "" when the shape has no link. Every shape with a Link
// gets a numbered link marker, so it must also get an appendix entry: when no
// board label could be derived for PrettyLink (e.g. a link to the parent
// board), the link itself is listed so the marker and appendix numbers stay in
// one sequence.
func (s Shape) AppendixLinkText() string {
	if s.Link == "" {
		return ""
	}
	if s.PrettyLink != "" {
		return s.PrettyLink
	}
	return s.Link
}

// MarkdownStrikeTransition retains the previous markup when only strikethrough spans change.
type MarkdownStrikeTransition struct {
	From     string  `json:"from"`
	Progress float64 `json:"progress"`
	// On a plain destination these are the struck ranges of its shaped line,
	// in fractions of the total advance. Its own renderer paints the glyphs.
	PlainRanges [][2]float64 `json:"plainRanges,omitempty"`
}

func (t *MarkdownStrikeTransition) PlainRules(left, baseline, width, fontSize float64, draw func(x, y, width, height float64)) {
	if t == nil || t.Progress >= 1 {
		return
	}
	for _, span := range t.PlainRanges {
		draw(left+span[0]*width, baseline-.3*fontSize, (span[1]-span[0])*width*(1-t.Progress), math.Max(1, fontSize/16))
	}
}

// VisualLabel returns a plain note's layout breaks while Label retains the authored text.
func (s *Shape) VisualLabel() string {
	if s.WrappedLabel != "" && s.Label != "" && s.Language == "" && s.SequenceRole == "note" {
		return s.WrappedLabel
	}
	return s.Label
}

type Text struct {
	Label      string `json:"label"`
	FontSize   int    `json:"fontSize"`
	FontFamily string `json:"fontFamily"`
	Language   string `json:"language"`
	Color      string `json:"color"`

	// CodeFontColor selects an authored color over the syntax theme for code labels.
	CodeFontColor bool `json:"codeFontColor,omitempty"`

	Italic    bool `json:"italic"`
	Bold      bool `json:"bold"`
	Underline bool `json:"underline"`
	// UnderlineProgress is the visible fraction of the underline on a sampled frame.
	UnderlineProgress *float64                  `json:"underlineProgress,omitempty"`
	MarkdownStrike    *MarkdownStrikeTransition `json:"markdownStrike,omitempty"`

	LabelWidth        int      `json:"labelWidth"`
	LabelHeight       int      `json:"labelHeight"`
	LabelFill         string   `json:"labelFill,omitempty"`
	LabelStroke       string   `json:"labelStroke,omitempty"`
	LabelStrokeWidth  float64  `json:"labelStrokeWidth,omitempty"`
	LabelBorderRadius *float64 `json:"labelBorderRadius,omitempty"`
	LabelOpacity      *float64 `json:"labelOpacity,omitempty"`

	// MotionTopLeft places an endpoint label in transit on a sampled connection.
	MotionTopLeft *geo.Point `json:"motionTopLeft,omitempty"`
}

// HasEndpointLabelStroke reports whether an endpoint label paints a visible
// pill border.
func (t *Text) HasEndpointLabelStroke() bool {
	if t == nil {
		return false
	}
	return t.LabelStroke != "" && !strings.EqualFold(t.LabelStroke, color.None) && !strings.EqualFold(t.LabelStroke, "transparent") && t.LabelStrokeWidth > 0
}

// HasEndpointLabelPill reports whether an endpoint label paints a background
// pill or border.
func (t *Text) HasEndpointLabelPill() bool {
	if t == nil {
		return false
	}
	hasFill := t.LabelFill != "" && !strings.EqualFold(t.LabelFill, color.None) && !strings.EqualFold(t.LabelFill, "transparent")
	return hasFill || t.HasEndpointLabelStroke()
}

// EndpointLabelPadding returns the horizontal and vertical inset between a
// painted endpoint label pill and its inner text box.
func (t *Text) EndpointLabelPadding() (padX, padY int) {
	if !t.HasEndpointLabelPill() {
		return 0, 0
	}
	if t.LabelWidth <= 2*ENDPOINT_LABEL_PAD_X || t.LabelHeight <= 2*ENDPOINT_LABEL_PAD_Y {
		return 0, 0
	}
	return ENDPOINT_LABEL_PAD_X, ENDPOINT_LABEL_PAD_Y
}

// EndpointLabelPillRadius resolves the corner radius for a painted endpoint
// label pill. Nil defaults to a full capsule for single-line labels, and
// explicit values are clamped uniformly to half the shorter side so SVG and
// native raster renderers draw matching circular corners.
func (t *Text) EndpointLabelPillRadius(fontSize int) float64 {
	if t == nil {
		return 0
	}
	maxR := math.Min(float64(t.LabelWidth)/2, float64(t.LabelHeight)/2)
	if maxR < 0 {
		maxR = 0
	}
	if t.LabelBorderRadius != nil {
		if *t.LabelBorderRadius <= 0 {
			return 0
		}
		return math.Min(*t.LabelBorderRadius, maxR)
	}
	r := maxR
	if fontSize > 0 {
		r = math.Min(r, float64(fontSize))
	}
	return r
}

func BaseShape() *Shape {
	return &Shape{
		Opacity:     1,
		StrokeDash:  0,
		StrokeWidth: DEFAULT_SHAPE_STROKE_WIDTH,
		Text: Text{
			Bold:       true,
			FontFamily: "DEFAULT",
		},
	}
}

// MotionLabel anchors the caption and its mask while a partial route is drawn.
type MotionLabel struct {
	Point
	Opacity float64 `json:"opacity"`
}

// TraceEndpoint identifies which end of an animated polyline is still being drawn.
type TraceEndpoint string

const (
	TraceSource      TraceEndpoint = "source"
	TraceDestination TraceEndpoint = "destination"
)

// A nil Rate repeats one icon. An explicit rate emits icons per second;
// zero stops new emissions while icons already in flight finish their trips.
type ConnectionIconAnimation struct {
	Rate *float64 `json:"rate,omitempty"`
	// DurationMS sets the trip time of a single repeating icon. A positive duration
	// is mutually exclusive with Rate. Zero uses the diagram's default travel speed.
	DurationMS int64 `json:"durationMs,omitempty"`
	// Identifies an incoming stream across a board transition. Steps omit
	// an unchanged ID. Scenarios set it explicitly when continuing streams.
	// An empty predecessor marks a new or replacement stream.
	PreviousID *string `json:"previousID,omitempty"`
}

type Connection struct {
	ID string `json:"id"`

	SequenceNumber       int    `json:"sequenceNumber,omitempty"`
	SequenceNumberText   string `json:"sequenceNumberText,omitempty"`
	SequenceNumberStyle  string `json:"sequenceNumberStyle,omitempty"`
	SequenceNumberWidth  int    `json:"sequenceNumberWidth,omitempty"`
	SequenceRole         string `json:"sequenceRole,omitempty"`
	SequenceLost         bool   `json:"sequenceLost,omitempty"`
	SequenceEndpointSide string `json:"sequenceEndpointSide,omitempty"`
	// SequenceReplyInset trims the bare tail of a reply at a shared receipt.
	SequenceReplyInset float64 `json:"sequenceReplyInset,omitempty"`
	// SequenceLabelOffsetY clears neighboring captions and wires on shallow turns.
	SequenceLabelOffsetY float64      `json:"sequenceLabelOffsetY,omitempty"`
	WrappedLabel         string       `json:"wrappedLabel,omitempty"`
	MotionClip           *MotionClip  `json:"motionClip,omitempty"`
	MotionLabel          *MotionLabel `json:"motionLabel,omitempty"`
	// MotionCorners keeps terminal corners inside short approach segments.
	MotionCorners bool `json:"motionCorners,omitempty"`
	// MotionTip marks the free end of a partially drawn connection.
	MotionTip TraceEndpoint `json:"motionTip,omitempty"`
	// MotionDashOffset pins a backward trace’s dashes to its stationary end.
	MotionDashOffset float64 `json:"motionDashOffset,omitempty"`

	Classes []string `json:"classes,omitempty"`

	// When set, the corresponding ID names another connection. The route
	// already ends on its painted path so no synthetic shape is exported.
	SrcIsConnection bool      `json:"srcIsConnection,omitempty"`
	DstIsConnection bool      `json:"dstIsConnection,omitempty"`
	Src             string    `json:"src"`
	SrcArrow        Arrowhead `json:"srcArrow"`
	SrcLabel        *Text     `json:"srcLabel,omitempty"`

	Dst      string    `json:"dst"`
	DstArrow Arrowhead `json:"dstArrow"`
	DstLabel *Text     `json:"dstLabel,omitempty"`
	// FlipEndpointLabels uses the opposite side of the route when the
	// ordinary endpoint label lane is occupied.
	FlipEndpointLabels bool `json:"flipEndpointLabels,omitempty"`

	Opacity      float64 `json:"opacity"`
	StrokeDash   float64 `json:"strokeDash"`
	StrokeWidth  float64 `json:"strokeWidth"`
	Stroke       string  `json:"stroke"`
	Fill         string  `json:"fill,omitempty"`
	FillOpacity  float64 `json:"fillOpacity,omitempty"`
	BorderRadius float64 `json:"borderRadius,omitempty"`

	Text
	LabelPosition   string  `json:"labelPosition"`
	LabelPercentage float64 `json:"labelPercentage"`

	Link       string `json:"link"`
	PrettyLink string `json:"prettyLink,omitempty"`

	Route   []*geo.Point `json:"route"`
	IsCurve bool         `json:"isCurve,omitempty"`

	Animated         bool                     `json:"animated"`
	Tooltip          string                   `json:"tooltip"`
	Icon             *url.URL                 `json:"icon"`
	IconPosition     string                   `json:"iconPosition,omitempty"`
	IconBorderRadius float64                  `json:"iconBorderRadius,omitempty"`
	IconShape        string                   `json:"iconShape,omitempty"`
	IconAnimation    *ConnectionIconAnimation `json:"iconAnimation,omitempty"`
	// IconLabelInsets is derived from the current board's endpoint stroke widths.
	IconLabelInsets [2]float64 `json:"-"`
	// IconPositions holds sampled centers. Nil leaves playback to the renderer.
	IconPositions []geo.Point             `json:"-"`
	IconSchedule  *ConnectionIconSchedule `json:"-"`

	// Annotation is drawn over the connection without taking part in layout.
	Annotation *Annotation `json:"annotation,omitempty"`
	// LeavingAnnotation is the previous board's annotation while a sampled
	// frame erases it.
	LeavingAnnotation *Annotation `json:"leavingAnnotation,omitempty"`

	ZIndex int `json:"zIndex"`
}

// SequenceNumberGap separates the ordinal from a rich message label, in pixels.
const SequenceNumberGap = 4

// NumberedCaption formats an ordinal for plain text renderers without changing the authored label.
func NumberedCaption(number int, label string) string {
	return SequenceCaption(SequenceOrdinal(number, ""), label)
}

// SequenceCaption combines a display ordinal with its plain text message.
func SequenceCaption(n, label string) string {
	if n == "" {
		return label
	}
	if label == "" {
		return n
	}
	return n + ". " + label
}

// PlainCaption inserts a message number and uses layout line breaks without
// changing the authored Label exposed in the render target.
func (c Connection) PlainCaption() string {
	return SequenceCaption(c.SequenceOrdinal(), c.displayLabel())
}

func (c *Connection) displayLabel() string {
	if c.WrappedLabel != "" && c.Label != "" && c.Language == "" && c.SequenceRole == "message" {
		return c.WrappedLabel
	}
	return c.Label
}

func (c Connection) HasLabel() bool { return c.Label != "" || c.SequenceNumber > 0 }

// Rich labels reserve room for a separate number so the parser sees only the authored content.
func (c Connection) RichNumber() string {
	if c.SequenceNumber <= 0 || c.Language == "" || IsSequenceBadge(c.SequenceNumberStyle) {
		return ""
	}
	return c.SequenceOrdinal() + "."
}

const ConnectionIconTriangle = "triangle"

var ConnectionIconShapes = []string{ShapeCircle, ShapeSquare, ConnectionIconTriangle, ShapeDiamond}

func (c *Connection) HasStaticIcon() bool {
	return c.IconAnimation == nil && (c.Icon != nil || c.IconShape != "")
}

func (c *Connection) IconSize() int {
	return c.iconFootprint().size()
}

func (c *Connection) GetIconPosition() *geo.Point {
	if !c.HasStaticIcon() {
		return nil
	}

	size := float64(c.IconSize())
	if c.HasLabel() {
		labelTL := c.GetLabelTopLeft()
		if labelTL != nil {
			// Position icon to the left of the label with a small gap
			return &geo.Point{
				X: labelTL.X - CONNECTION_ICON_LABEL_GAP - size,
				Y: labelTL.Y + float64(c.LabelHeight)/2 - size/2,
			}
		}
	}

	point, _ := label.FromString(c.IconPosition).GetPointOnRoute(
		c.Route,
		c.StrokeWidth,
		c.LabelPercentage,
		size,
		size,
	)
	return point
}

func BaseConnection() *Connection {
	return &Connection{
		SrcArrow:     NoArrowhead,
		DstArrow:     NoArrowhead,
		Route:        make([]*geo.Point, 0),
		Opacity:      1,
		StrokeDash:   0,
		StrokeWidth:  2,
		BorderRadius: 8,
		Text: Text{
			Italic:     false,
			FontFamily: "DEFAULT",
		},
	}
}

func (c Connection) GetFontColor() string {
	if c.Color != color.Empty {
		return c.Color
	}
	return color.N1
}

func (c Connection) CSSStyle() string {
	out := ""

	out += "stroke-width:" + svg.FormatFloat(c.StrokeWidth) + ";"
	strokeDash := c.StrokeDash
	if strokeDash == 0 && c.Animated {
		strokeDash = 5
	}
	if strokeDash != 0 {
		dashSize, gapSize := svg.GetStrokeDashAttributes(c.StrokeWidth, strokeDash)
		out += "stroke-dasharray:" + svg.FormatFloat(dashSize) + "," + svg.FormatFloat(gapSize) + ";"

		if c.MotionDashOffset != 0 {
			out += "stroke-dashoffset:" + svg.FormatFloat(c.MotionDashOffset) + ";"
		}

		if c.Animated {
			dashOffset := -10
			if c.SrcArrow != NoArrowhead && c.DstArrow == NoArrowhead {
				dashOffset = 10
			}
			out += "stroke-dashoffset:" + svg.FormatFloat(float64(dashOffset)*(dashSize+gapSize)) + ";"
			out += "animation: dashdraw " + svg.FormatFloat(gapSize*0.5) + "s linear infinite;"
		}
	}
	return out
}

func (c *Connection) GetLabelTopLeft() *geo.Point {
	return c.MovingIconFootprint().connectionLabelTopLeft(c)
}

func (icon MovingIconFootprint) connectionLabelTopLeft(c *Connection) *geo.Point {
	if p := c.MotionLabel; p != nil {
		return geo.NewPoint(float64(p.X), float64(p.Y))
	}
	p := icon.LabelTopLeft(c, label.FromString(c.LabelPosition), c.LabelPercentage, float64(c.LabelWidth), float64(c.LabelHeight), nil)
	if p != nil {
		p.Y += c.SequenceLabelOffsetY
	}
	return p
}

func (c Connection) GetZIndex() int {
	return c.ZIndex
}

func (c Connection) GetID() string {
	return c.ID
}

type Arrowhead string

const (
	NoArrowhead               Arrowhead = "none"
	ArrowArrowhead            Arrowhead = "arrow"
	UnfilledTriangleArrowhead Arrowhead = "unfilled-triangle"
	TriangleArrowhead         Arrowhead = "triangle"
	DiamondArrowhead          Arrowhead = "diamond"
	FilledDiamondArrowhead    Arrowhead = "filled-diamond"
	CircleArrowhead           Arrowhead = "circle"
	FilledCircleArrowhead     Arrowhead = "filled-circle"
	CrossArrowhead            Arrowhead = "cross"
	BoxArrowhead              Arrowhead = "box"
	FilledBoxArrowhead        Arrowhead = "filled-box"

	// For fat arrows
	LineArrowhead Arrowhead = "line"

	// Crows feet notation
	CfOne          Arrowhead = "cf-one"
	CfMany         Arrowhead = "cf-many"
	CfOneRequired  Arrowhead = "cf-one-required"
	CfManyRequired Arrowhead = "cf-many-required"

	DefaultArrowhead Arrowhead = TriangleArrowhead
)

// IsArrowhead reports whether s (case-insensitive) is a valid arrowhead shape name.
func IsArrowhead(s string) bool {
	_, ok := Arrowheads[strings.ToLower(s)]
	return ok
}

// valid values for arrowhead.shape
var Arrowheads = map[string]struct{}{
	string(NoArrowhead):       {},
	string(ArrowArrowhead):    {},
	string(TriangleArrowhead): {},
	string(DiamondArrowhead):  {},
	string(CircleArrowhead):   {},
	string(BoxArrowhead):      {},
	string(CfOne):             {},
	string(CfMany):            {},
	string(CfOneRequired):     {},
	string(CfManyRequired):    {},
	string(CrossArrowhead):    {},
}

func ToArrowhead(arrowheadType string, filled *bool) Arrowhead {
	switch arrowheadType {
	case string(DiamondArrowhead):
		if filled != nil && *filled {
			return FilledDiamondArrowhead
		}
		return DiamondArrowhead
	case string(CircleArrowhead):
		if filled != nil && *filled {
			return FilledCircleArrowhead
		}
		return CircleArrowhead
	case string(NoArrowhead):
		return NoArrowhead
	case string(ArrowArrowhead):
		return ArrowArrowhead
	case string(TriangleArrowhead):
		if filled != nil && !(*filled) {
			return UnfilledTriangleArrowhead
		}
		return TriangleArrowhead
	case string(CrossArrowhead):
		return CrossArrowhead
	case string(BoxArrowhead):
		if filled != nil && *filled {
			return FilledBoxArrowhead
		}
		return BoxArrowhead
	case string(CfOne):
		return CfOne
	case string(CfMany):
		return CfMany
	case string(CfOneRequired):
		return CfOneRequired
	case string(CfManyRequired):
		return CfManyRequired
	default:
		if DefaultArrowhead == TriangleArrowhead &&
			filled != nil && !(*filled) {
			return UnfilledTriangleArrowhead
		}
		return DefaultArrowhead
	}
}

// InkDimensions measures the marker from the edge of the endpoint stroke.
// The 1.5 stroke marker offset cancels the wire's inset, leaving
// half the shape stroke. Open diamonds use a 0.6 stroke offset.
func (head Arrowhead) InkDimensions(stroke float64) (float64, float64) {
	w, h := head.Dimensions(stroke)
	if head == DiamondArrowhead {
		w += .9 * stroke
	}
	return w, h
}

// MarkerBounds projects a painted marker onto the final segment a → b.
// The border argument is the full stroke width of the endpoint shape.
func (head Arrowhead) MarkerBounds(a, b *geo.Point, stroke, border float64) (lo, hi geo.Point, ok bool) {
	w, h := head.InkDimensions(stroke)
	return projectedBounds(a, b, w, h, border/2)
}

// ProjectedBounds projects the arrowhead onto both axes using the direction
// of its final leg. Layout and native link regions use the same tip geometry.
func (head Arrowhead) ProjectedBounds(a, b *geo.Point, stroke float64) (lo, hi geo.Point, ok bool) {
	w, h := head.Dimensions(stroke)
	return projectedBounds(a, b, w, h, 0)
}

func projectedBounds(a, b *geo.Point, w, h, inset float64) (lo, hi geo.Point, ok bool) {
	if w == 0 && h == 0 {
		return lo, hi, false
	}
	length := math.Hypot(b.X-a.X, b.Y-a.Y)
	if length == 0 {
		return lo, hi, false
	}
	dx, dy := (b.X-a.X)/length, (b.Y-a.Y)/length
	tx, ty := b.X-dx*inset, b.Y-dy*inset
	x, y := tx-dx*w, ty-dy*w
	rx, ry := math.Abs(dy)*h/2, math.Abs(dx)*h/2
	lo = geo.Point{X: min(tx, x) - rx, Y: min(ty, y) - ry}
	hi = geo.Point{X: max(tx, x) + rx, Y: max(ty, y) + ry}
	return lo, hi, true
}

func (arrowhead Arrowhead) Dimensions(strokeWidth float64) (width, height float64) {
	var baseWidth, baseHeight float64
	var widthMultiplier, heightMultiplier float64
	switch arrowhead {
	case ArrowArrowhead:
		baseWidth = 4
		baseHeight = 4
		widthMultiplier = 4
		heightMultiplier = 4
	case TriangleArrowhead:
		baseWidth = 4
		baseHeight = 4
		widthMultiplier = 3
		heightMultiplier = 4
	case UnfilledTriangleArrowhead:
		baseWidth = 7
		baseHeight = 7
		widthMultiplier = 3
		heightMultiplier = 4
	case LineArrowhead:
		widthMultiplier = 5
		heightMultiplier = 8
	case FilledDiamondArrowhead:
		baseWidth = 11
		baseHeight = 7
		widthMultiplier = 5.5
		heightMultiplier = 3.5
	case DiamondArrowhead:
		baseWidth = 11
		baseHeight = 9
		widthMultiplier = 5.5
		heightMultiplier = 4.5
	case CrossArrowhead:
		baseWidth = 7
		baseHeight = 7
		widthMultiplier = 5
		heightMultiplier = 5
	case FilledCircleArrowhead, CircleArrowhead:
		baseWidth = 8
		baseHeight = 8
		widthMultiplier = 5
		heightMultiplier = 5
	case FilledBoxArrowhead, BoxArrowhead:
		baseWidth = 6
		baseHeight = 6
		widthMultiplier = 5
		heightMultiplier = 5
	case CfOne, CfMany, CfOneRequired, CfManyRequired:
		baseWidth = 9
		baseHeight = 9
		widthMultiplier = 4.5
		heightMultiplier = 4.5
	}

	clippedStrokeWidth := go2.Max(MIN_ARROWHEAD_STROKE_WIDTH, strokeWidth)
	// Round the products explicitly before adding the base dimensions.
	// A fused multiply-add can move a fractional lane across a pixel
	// boundary on native targets but not in WebAssembly.
	return baseWidth + float64(clippedStrokeWidth*widthMultiplier), baseHeight + float64(clippedStrokeWidth*heightMultiplier)
}

// CrowsFootCover is the shaft length hidden by a crow's foot, measured back
// from the rendered endpoint to the outer edge of its circle or required bar.
// Animated dashes stop there so they do not run through the arrowhead.
// The SVG marker anchors refX at 1.5 stroke widths inside the marker box.
// Optional crow's feet put the circle's outer rear edge at x = 2 - stroke/2
// in that box; required crow's feet put the bar's outer rear edge at
// offset - stroke/2. Other arrowheads cover none of the shaft this way.
func (arrowhead Arrowhead) CrowsFootCover(strokeWidth float64) float64 {
	if math.IsNaN(strokeWidth) || math.IsInf(strokeWidth, 0) || strokeWidth < 0 {
		return 0
	}
	var rear float64
	switch arrowhead {
	case CfOne, CfMany:
		rear = 2 - strokeWidth/2
	case CfOneRequired, CfManyRequired:
		rear = 3 + strokeWidth*1.8 - strokeWidth/2
	default:
		return 0
	}
	width, _ := arrowhead.Dimensions(strokeWidth)
	cover := width - 1.5*strokeWidth - rear
	if math.IsNaN(cover) || math.IsInf(cover, 0) || cover <= 0 {
		return 0
	}
	return cover
}

type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

func NewPoint(x, y int) Point {
	return Point{X: x, Y: y}
}

const (
	ShapeRectangle                 = "rectangle"
	ShapeSquare                    = "square"
	ShapePage                      = "page"
	ShapeParallelogram             = "parallelogram"
	ShapeDocument                  = "document"
	ShapeCylinder                  = "cylinder"
	ShapeQueue                     = "queue"
	ShapePackage                   = "package"
	ShapeStep                      = "step"
	ShapeCallout                   = "callout"
	ShapeStoredData                = "stored-data"
	ShapePerson                    = "person"
	ShapeC4Person                  = "c4-person"
	ShapeDiamond                   = "diamond"
	ShapePort                      = "port"
	ShapeOval                      = "oval"
	ShapeCircle                    = "circle"
	ShapeHexagon                   = "hexagon"
	ShapeCloud                     = "cloud"
	ShapeText                      = "text"
	ShapeCode                      = "code"
	ShapeClass                     = "class"
	ShapeSQLTable                  = "sql-table"
	ShapeImage                     = "image"
	ShapeSequenceDiagram           = "sequence_diagram"
	ShapeSequenceDiagramV2         = "sequence-diagram"
	ShapeSequenceDiagramActorGroup = "actor-group"
	ShapeSequenceDiagramActor      = "actor"
	ShapeSequenceDiagramEdgeGroup  = "edge-group"
	ShapeSequenceDiagramCheckpoint = "sequence-diagram-checkpoint"
	ShapeHierarchy                 = "hierarchy"
)

// AllShapes returns a fresh copy of the canonical D2 shape names.
func AllShapes() []string {
	out := make([]string, len(Shapes))
	copy(out, Shapes)
	return out
}

var Shapes = []string{
	ShapeRectangle,
	ShapeSquare,
	ShapePage,
	ShapeParallelogram,
	ShapeDocument,
	ShapeCylinder,
	ShapeQueue,
	ShapePackage,
	ShapeStep,
	ShapeCallout,
	ShapeStoredData,
	ShapePerson,
	ShapeC4Person,
	ShapeDiamond,
	ShapePort,
	ShapeOval,
	ShapeCircle,
	ShapeHexagon,
	ShapeCloud,
	ShapeText,
	ShapeCode,
	ShapeClass,
	ShapeSQLTable,
	ShapeImage,
	ShapeSequenceDiagram,
	ShapeSequenceDiagramV2,
	ShapeSequenceDiagramCheckpoint,
	ShapeSequenceDiagramEdgeGroup,
	ShapeSequenceDiagramActorGroup,
	ShapeSequenceDiagramActor,
	ShapeHierarchy,
}

// deprecatedShapeNames maps the underscore spellings of shapes to their
// hyphenated names. The legacy sequence_diagram is not an alias: it selects
// different rules from sequence-diagram.
var deprecatedShapeNames = map[string]string{
	"sql_table":   ShapeSQLTable,
	"stored_data": ShapeStoredData,
}

// CanonicalShape returns the name D2 uses for the shape spelled s, folding
// case and deprecated underscore spellings. Unknown names are only lowercased.
func CanonicalShape(s string) string {
	s = strings.ToLower(s)
	if canonical, ok := deprecatedShapeNames[s]; ok {
		return canonical
	}
	return s
}

// DeprecatedShapeName reports the hyphenated name of a deprecated underscore
// spelling of a shape, such as "sql-table" for "sql_table".
func DeprecatedShapeName(s string) (canonical string, ok bool) {
	canonical, ok = deprecatedShapeNames[strings.ToLower(s)]
	return canonical, ok
}

func IsShape(s string) bool {
	if s == "" {
		// Default shape is rectangle.
		return true
	}
	s = CanonicalShape(s)
	for _, s2 := range Shapes {
		if s == s2 {
			return true
		}
	}
	return false
}

type MText struct {
	Text        string `json:"text"`
	FontSize    int    `json:"fontSize"`
	IsBold      bool   `json:"isBold"`
	IsItalic    bool   `json:"isItalic"`
	IsUnderline bool   `json:"isUnderline"`
	Language    string `json:"language"`
	Shape       string `json:"shape"`

	Dimensions TextDimensions `json:"dimensions,omitempty"`
}

type TextDimensions struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func NewTextDimensions(w, h int) *TextDimensions {
	return &TextDimensions{Width: w, Height: h}
}

func (text MText) GetColor(isItalic bool) string {
	if isItalic {
		return color.N2
	}
	return color.N1
}

var DSL_SHAPE_TO_SHAPE_TYPE = map[string]string{
	"":                             shape.SQUARE_TYPE,
	ShapeRectangle:                 shape.SQUARE_TYPE,
	ShapeSquare:                    shape.REAL_SQUARE_TYPE,
	ShapePage:                      shape.PAGE_TYPE,
	ShapeParallelogram:             shape.PARALLELOGRAM_TYPE,
	ShapeDocument:                  shape.DOCUMENT_TYPE,
	ShapeCylinder:                  shape.CYLINDER_TYPE,
	ShapeQueue:                     shape.QUEUE_TYPE,
	ShapePackage:                   shape.PACKAGE_TYPE,
	ShapeStep:                      shape.STEP_TYPE,
	ShapeCallout:                   shape.CALLOUT_TYPE,
	ShapeStoredData:                shape.STORED_DATA_TYPE,
	ShapePerson:                    shape.PERSON_TYPE,
	ShapeC4Person:                  shape.C4_PERSON_TYPE,
	ShapeDiamond:                   shape.DIAMOND_TYPE,
	ShapePort:                      shape.SQUARE_TYPE,
	ShapeOval:                      shape.OVAL_TYPE,
	ShapeCircle:                    shape.CIRCLE_TYPE,
	ShapeHexagon:                   shape.HEXAGON_TYPE,
	ShapeCloud:                     shape.CLOUD_TYPE,
	ShapeText:                      shape.TEXT_TYPE,
	ShapeCode:                      shape.CODE_TYPE,
	ShapeClass:                     shape.CLASS_TYPE,
	ShapeSQLTable:                  shape.TABLE_TYPE,
	ShapeImage:                     shape.IMAGE_TYPE,
	ShapeSequenceDiagram:           shape.SQUARE_TYPE,
	ShapeSequenceDiagramV2:         shape.SQUARE_TYPE,
	ShapeSequenceDiagramCheckpoint: shape.SQUARE_TYPE,
	ShapeSequenceDiagramEdgeGroup:  shape.SQUARE_TYPE,
	ShapeSequenceDiagramActorGroup: shape.SQUARE_TYPE,
	ShapeSequenceDiagramActor:      shape.SQUARE_TYPE,
	ShapeHierarchy:                 shape.SQUARE_TYPE,
}

var SHAPE_TYPE_TO_DSL_SHAPE map[string]string

func init() {
	SHAPE_TYPE_TO_DSL_SHAPE = make(map[string]string, len(DSL_SHAPE_TO_SHAPE_TYPE))
	for k, v := range DSL_SHAPE_TO_SHAPE_TYPE {
		SHAPE_TYPE_TO_DSL_SHAPE[v] = k
	}
	// SQUARE_TYPE is defined twice in the map, make sure it doesn't get set to the empty string one
	SHAPE_TYPE_TO_DSL_SHAPE[shape.SQUARE_TYPE] = ShapeRectangle
}

// OuterLabelBox is the painted outline used to place outside and border labels.
func (s *Shape) OuterLabelBox(box *geo.Box) *geo.Box {
	var dx, dy int
	if s.ThreeDee {
		dx, dy = THREE_DEE_OFFSET, THREE_DEE_OFFSET
		if s.Type == ShapeHexagon {
			dy /= 2
		}
	} else if s.Multiple {
		dx, dy = MULTIPLE_OFFSET, MULTIPLE_OFFSET
	} else {
		return box
	}
	return geo.NewBox(geo.NewPoint(box.TopLeft.X, box.TopLeft.Y-float64(dy)), box.Width+float64(dx), box.Height+float64(dy))
}

// IconBounds returns the rendered icon rectangle for a shape with an icon.
func (s *Shape) IconBounds(outline shape.Shape) *geo.Box {
	if s.HasSequenceTitleIcon() {
		const size = SequenceTitleIconSize
		if s.Label == "" {
			pt := label.InsideTopCenter.GetPointOnBox(outline.GetBox(), label.PADDING, size, size)
			return geo.NewBox(pt, size, size)
		}
		pos := label.FromString(s.LabelPosition)
		pt := s.LabelTopLeft(pos, s.LabelBox(pos, outline))
		pt.X -= SequenceTitleIconWidth
		pt.Y += (float64(s.LabelHeight) - size) / 2
		return geo.NewBox(pt, size, size)
	}
	position := label.FromString(s.IconPosition)
	var box *geo.Box
	if position.IsOutside() {
		box = outline.GetBox()
	} else {
		box = outline.GetInnerBox()
	}
	size := float64(GetIconSize(box, s.IconPosition))
	return geo.NewBox(position.GetPointOnBox(box, label.PADDING, size, size), size, size)
}

func GetIconSize(box *geo.Box, position string) int {
	iconPosition := label.FromString(position)

	minDimension := int(math.Min(box.Width, box.Height))
	// A tightly sized shape can have no usable interior for an icon.
	if minDimension <= 0 {
		return 0
	}
	halfMinDimension := int(math.Ceil(0.5 * float64(minDimension)))

	var size int

	if iconPosition == label.InsideMiddleCenter {
		size = halfMinDimension
	} else {
		size = go2.Min(
			minDimension,
			go2.Max(DEFAULT_ICON_SIZE, halfMinDimension),
		)
	}

	size = go2.Min(size, MAX_ICON_SIZE)

	if !iconPosition.IsOutside() {
		size = go2.Min(size,
			go2.Min(
				go2.Max(int(box.Width)-2*label.PADDING, 0),
				go2.Max(int(box.Height)-2*label.PADDING, 0),
			),
		)
	}

	return size
}
