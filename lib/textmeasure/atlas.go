package textmeasure

import (
	"sort"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"github.com/d2lang/d2/internal/bundledfont"
	"github.com/d2lang/d2/lib/geo"
)

// glyph describes one glyph in an atlas.
type glyph struct {
	dot     *geo.Point
	frame   *rect
	advance float64
}

// atlas is a set of pre-drawn glyphs of a fixed set of runes. This allows for efficient text drawing.
type atlas struct {
	ascii      *[utf8.RuneSelf]glyph
	face       font.Face
	mapping    map[rune]glyph
	extra      map[rune]glyph // local to this ruler; mapping can be shared
	fixedOnly  bool
	ascent     float64
	descent    float64
	lineHeight float64
}

// newAtlas creates a new atlas containing glyphs of the union of the given sets of runes (plus
// unicode.ReplacementChar) from the given font face.
//
// Creating an atlas is rather expensive, do not create a new atlas each frame.
//
// Do not destroy or close the font.Face after creating the atlas. atlas still uses it.
func newAtlas(face font.Face, runeSets ...[]rune) *atlas {
	seen := make(map[rune]bool)
	runes := []rune{unicode.ReplacementChar}
	for _, set := range runeSets {
		for _, r := range set {
			if !seen[r] {
				runes = append(runes, r)
				seen[r] = true
			}
		}
	}

	fixedMapping, fixedBounds := makeSquareMapping(face, runes, fixed.I(2))

	bounds := &rect{
		tl: geo.NewPoint(
			i2f(fixedBounds.Min.X),
			i2f(fixedBounds.Min.Y),
		),
		br: geo.NewPoint(
			i2f(fixedBounds.Max.X),
			i2f(fixedBounds.Max.Y),
		),
	}

	mapping := make(map[rune]glyph)
	for r, fg := range fixedMapping {
		mapping[r] = glyph{
			dot: geo.NewPoint(
				i2f(fg.dot.X),
				bounds.br.Y-(i2f(fg.dot.Y)-bounds.tl.Y),
			),
			frame: rect{
				tl: geo.NewPoint(
					i2f(fg.frame.Min.X),
					bounds.br.Y-(i2f(fg.frame.Min.Y)-bounds.tl.Y),
				),
				br: geo.NewPoint(
					i2f(fg.frame.Max.X),
					bounds.br.Y-(i2f(fg.frame.Max.Y)-bounds.tl.Y),
				),
			}.norm(),
			advance: i2f(fg.advance),
		}
	}

	// A wrapping search measures many overlapping fragments. Keep a
	// direct lookup for the most frequent runes, sharing the same
	// immutable glyphs and preserving the replacement-glyph fallback.
	var ascii *[utf8.RuneSelf]glyph
	if _, ok := mapping[unicode.ReplacementChar]; ok {
		ascii = new([utf8.RuneSelf]glyph)
		for i := range ascii {
			ascii[i] = mapping[rune(i)]
		}
	}
	return &atlas{
		ascii:      ascii,
		face:       face,
		mapping:    mapping,
		ascent:     i2f(face.Metrics().Ascent),
		descent:    i2f(face.Metrics().Descent),
		lineHeight: i2f(face.Metrics().Height),
	}
}

// atlasMetrics is everything in an atlas except its face: the glyph mapping
// and line metrics. They depend only on the font file, the size and defaultRunes, and
// nothing changes them after newAtlas, so every Ruler can share one copy.
type atlasMetrics struct {
	ascii                       *[utf8.RuneSelf]glyph
	mapping                     map[rune]glyph
	ascent, descent, lineHeight float64
}

// atlasKey identifies a bundled font file by its backing array, the size its
// face was created at, and the rune set that was measured. defaultRunes is exported,
// so a caller that replaces or extends it must not be served older atlases.
type atlasKey struct {
	src   *byte
	size  int
	runes *rune
	count int
}

// Measuring every glyph of defaultRunes costs far more than measuring a diagram's
// labels, and each Ruler would otherwise repeat it for every face and size it
// meets. Only D2's bundled fonts are shared: they live for the whole process,
// whereas a caller's font may be registered afresh for every diagram and must
// not be kept alive here. An atlas is about 44 KB and a diagram uses a
// handful of sizes, so the table stops retaining new ones at about 11 MB;
// a Ruler measures the sizes beyond that itself.
const maxSharedAtlases = 256

var (
	sharedAtlases     sync.Map // atlasKey to *atlasMetrics
	sharedAtlasesSize atomic.Int32
)

// sharedAtlas returns an atlas of defaultRunes for face, which is parsed at size.
func (f *parsedFont) sharedAtlas(face font.Face, size int) *atlas {
	// Read the set once, so that the key names the runes that are measured.
	runes := defaultRunes
	if !bundledfont.Is(f.src) || len(runes) == 0 {
		return newAtlas(face, runes)
	}
	key := atlasKey{src: &f.src[0], size: size, runes: &runes[0], count: len(runes)}
	if cached, ok := sharedAtlases.Load(key); ok {
		m := cached.(*atlasMetrics)
		return &atlas{face: face, ascii: m.ascii, mapping: m.mapping, ascent: m.ascent, descent: m.descent, lineHeight: m.lineHeight}
	}
	a := newAtlas(face, runes)
	if sharedAtlasesSize.Load() < maxSharedAtlases {
		m := &atlasMetrics{ascii: a.ascii, mapping: a.mapping, ascent: a.ascent, descent: a.descent, lineHeight: a.lineHeight}
		if _, loaded := sharedAtlases.LoadOrStore(key, m); !loaded {
			sharedAtlasesSize.Add(1)
		}
	}
	return a
}

func (a *atlas) contains(r rune) bool {
	if a.ascii != nil {
		if uint32(r) < utf8.RuneSelf {
			return a.ascii[r].frame != nil
		}
		if r == unicode.ReplacementChar {
			return true
		}
	}
	if _, ok := a.mapping[r]; ok {
		return true
	}
	_, ok := a.extra[r]
	return ok
}

// glyph returns the description of r within the atlas.
func (a *atlas) glyph(r rune) glyph {
	if a.ascii != nil && uint32(r) < utf8.RuneSelf {
		return a.ascii[r]
	}
	if g, ok := a.mapping[r]; ok {
		return g
	}
	return a.extra[r]
}

// fixedSet keeps the historical Markdown box independent of characters
// measured for ordinary labels, including ones already cached on this ruler.
func (a *atlas) fixedSet() atlas {
	fixed := *a
	fixed.extra = nil
	fixed.fixedOnly = true
	return fixed
}

// loadGlyph measures a character outside the precomputed set. Keep the shared
// atlas immutable and cache only glyphs actually present in the requested
// face. GlyphBounds alone also succeeds for glyph zero (the missing glyph).
func (a *atlas) loadGlyph(r rune) bool {
	if r < utf8.RuneSelf || a.fixedOnly {
		return false
	}
	face, ok := a.face.(*metricPreservingFace)
	if !ok {
		return false
	}
	index, err := face.font.GlyphIndex(&face.buffer, r)
	if err != nil || index == 0 {
		return false
	}
	b, advance, err := face.font.GlyphBounds(&face.buffer, index, face.scale, font.HintingNone)
	if err != nil {
		return false
	}
	// Match the outward rounding and flipped Y axis of the packed atlas.
	// This glyph has its own frame, so its origin can stay at zero.
	if a.extra == nil {
		a.extra = make(map[rune]glyph)
	}
	a.extra[r] = glyph{
		dot: geo.NewPoint(0, 0),
		frame: &rect{
			tl: geo.NewPoint(float64(b.Min.X.Floor()), -float64(b.Max.Y.Ceil())),
			br: geo.NewPoint(float64(b.Max.X.Ceil()), -float64(b.Min.Y.Floor())),
		},
		advance: i2f(advance),
	}
	return true
}

// Kern returns the kerning distance between runes r0 and r1. Positive distance means that the
// glyphs should be further apart.
func (a *atlas) Kern(r0, r1 rune) float64 {
	return i2f(a.face.Kern(r0, r1))
}

// Ascent returns the distance from the top of the line to the baseline.
func (a *atlas) Ascent() float64 {
	return a.ascent
}

// Descent returns the distance from the baseline to the bottom of the line.
func (a *atlas) Descent() float64 {
	return a.descent
}

// DrawRune returns parameters necessary for drawing a rune glyph.
//
// Rect is a rectangle where the glyph should be positioned. frame is the glyph frame inside the
// atlas's Picture. NewDot is the new position of the dot.
func (a *atlas) DrawRune(prevR, r rune, dot *geo.Point) (rect2, frame, bounds *rect, newDot *geo.Point) {
	position, measured, frame := a.measureRune(prevR, r, dot)
	if frame == nil {
		return newRect(), newRect(), newRect(), dot
	}
	rect2 = position.rect()
	bounds = rect2
	if position.w()*position.h() != 0 {
		bounds = measured.rect()
	}
	return rect2, frame, bounds, dot
}

// runeRect keeps temporary glyph bounds on the stack. Ruler needs the same
// arithmetic as DrawRune, but does not need a heap rectangle for each glyph.
type runeRect struct{ tl, br geo.Point }

func (r runeRect) w() float64  { return r.br.X - r.tl.X }
func (r runeRect) h() float64  { return r.br.Y - r.tl.Y }
func (r runeRect) rect() *rect { return &rect{tl: r.tl.Copy(), br: r.br.Copy()} }

func (a *atlas) measureRune(prevR, r rune, dot *geo.Point) (position, bounds runeRect, frame *rect) {
	if !a.contains(r) && !a.loadGlyph(r) {
		r = unicode.ReplacementChar
	}
	if !a.contains(unicode.ReplacementChar) {
		return runeRect{}, runeRect{}, nil
	}
	if !a.contains(prevR) && !a.loadGlyph(prevR) {
		prevR = unicode.ReplacementChar
	}
	if prevR >= 0 {
		dot.X += a.Kern(prevR, r)
	}
	glyph := a.glyph(r)
	// Preserve the packed operation order even for fractional or large dots.
	x, y := dot.X-glyph.dot.X, dot.Y-glyph.dot.Y
	position = runeRect{
		tl: geo.Point{X: glyph.frame.tl.X + x, Y: glyph.frame.tl.Y + y},
		br: geo.Point{X: glyph.frame.br.X + x, Y: glyph.frame.br.Y + y},
	}
	bounds = position
	if bounds.w()*bounds.h() != 0 {
		bounds.tl.Y = dot.Y - a.Descent()
		bounds.br.Y = dot.Y + a.Ascent()
	}
	dot.X += glyph.advance
	return position, bounds, glyph.frame
}

type fixedGlyph struct {
	dot     fixed.Point26_6
	frame   fixed.Rectangle26_6
	advance fixed.Int26_6
}

// makeSquareMapping finds an optimal glyph arrangement of the given runes, so that their common
// bounding box is as square as possible.
func makeSquareMapping(face font.Face, runes []rune, padding fixed.Int26_6) (map[rune]fixedGlyph, fixed.Rectangle26_6) {
	if _, ok := face.(*metricPreservingFace); ok {
		return makeMetricsSquareMapping(face, runes, padding)
	}
	width := sort.Search(int(fixed.I(1024*1024)), func(i int) bool {
		width := fixed.Int26_6(i)
		_, bounds := makeMapping(face, runes, padding, width)
		return bounds.Max.X-bounds.Min.X >= bounds.Max.Y-bounds.Min.Y
	})
	return makeMapping(face, runes, padding, fixed.Int26_6(width))
}

// makeMapping arranges glyphs of the given runes into rows in such a way, that no glyph is located
// fully to the right of the specified width. Specifically, it places glyphs in a row one by one and
// once it reaches the specified width, it starts a new row.
func makeMapping(face font.Face, runes []rune, padding, width fixed.Int26_6) (map[rune]fixedGlyph, fixed.Rectangle26_6) {
	mapping := make(map[rune]fixedGlyph)
	bounds := fixed.Rectangle26_6{}

	dot := fixed.P(0, 0)

	for _, r := range runes {
		b, advance, ok := face.GlyphBounds(r)
		if !ok {
			continue
		}

		// this is important for drawing, artifacts arise otherwise
		frame := fixed.Rectangle26_6{
			Min: fixed.P(b.Min.X.Floor(), b.Min.Y.Floor()),
			Max: fixed.P(b.Max.X.Ceil(), b.Max.Y.Ceil()),
		}

		dot.X -= frame.Min.X
		frame = frame.Add(dot)

		mapping[r] = fixedGlyph{
			dot:     dot,
			frame:   frame,
			advance: advance,
		}
		bounds = bounds.Union(frame)

		dot.X = frame.Max.X

		// padding + align to integer
		dot.X += padding
		dot.X = fixed.I(dot.X.Ceil())

		// width exceeded, new row
		if frame.Max.X >= width {
			dot.X = 0
			dot.Y += face.Metrics().Ascent + face.Metrics().Descent

			// padding + align to integer
			dot.Y += padding
			dot.Y = fixed.I(dot.Y.Ceil())
		}
	}

	return mapping, bounds
}

func i2f(i fixed.Int26_6) float64 {
	return float64(i) / (1 << 6)
}
