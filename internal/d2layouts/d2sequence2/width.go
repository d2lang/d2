package sequencediagram

import (
	"context"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/d2near"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
	"github.com/d2lang/d2/lib/textmeasure"
)

// FitOptions supplies the target canvas width, padding and the
// same measurement inputs used for the unbroken labels.
type FitOptions struct {
	Width, Pad                 int64
	MeasuredTexts              []*d2target.MText
	Ruler                      *textmeasure.Ruler
	FontFamily, MonoFontFamily *d2fonts.FontFamily
}

// LayoutToWidth measures candidate breaks with the ordinary sequence layout. This
// includes activation offsets, displaced notes, frames, and self-message loops
// without a second, approximate implementation of those geometry rules.
func LayoutToWidth(ctx context.Context, g *d2graph.Graph, opts FitOptions, constantNears []*d2graph.Graph) (err error) {
	defer func() {
		if err == nil {
			warnLostMessageWidths(ctx, g)
		}
	}()
	sequenceEdges, objects := g.Edges, g.Objects
	reset := beforeLayout(g)
	step := int(defaultLaneStep)
	var shared []laneConstraint
	layout := func() (int64, error) {
		if err := layoutStep(ctx, g, float64(step), &shared); err != nil {
			return 0, err
		}
		if err := d2near.Layout(ctx, g, constantNears); err != nil {
			return 0, err
		}
		d, err := d2exporter.Export(ctx, g, opts.FontFamily, opts.MonoFontFamily)
		if err != nil {
			return 0, err
		}
		return d2svg.CanvasWidth(d, opts.Pad)
	}
	natural, err := layout()
	if err != nil || natural <= opts.Width {
		return err
	}
	// Only a measured conflict in a narrower trial can fall back to
	// the already valid layout. In particular, a wrapped caption may
	// become taller than the interval between two pipelined deliveries.
	conflict := func(err error) bool {
		d, ok := err.(d2ast.Error)
		return ok && d.Code == clearanceError
	}
	defer func() {
		if conflict(err) {
			reset()
			_, err = layout()
		}
	}()
	// Relax only the preferred center distance before introducing any
	// line breaks. The lane solver still enforces the normal clearance
	// for actors, spans, and messages, even at a preferred step of zero.
	if g.Root.HorizontalGap == nil && g.Root.GridGap == nil {
		tryStep := func(n int) (int64, error) {
			reset()
			step = n
			return layout()
		}
		compact, err := tryStep(0)
		if err != nil || compact > natural {
			step = defaultLaneStep
			if err != nil {
				return err
			}
			reset()
			if _, err = layout(); err != nil {
				return err
			}
		} else {
			natural = compact
		}
		if natural <= opts.Width {
			best, err := widestFit(0, defaultLaneStep, opts.Width, tryStep)
			if err != nil {
				return err
			}
			_, err = tryStep(best)
			return err
		}
	}
	// Measure the original labels once. A trial may resize a note or add
	// synthetic objects, but must never use those as input to the next one.
	var labels []sequenceLines
	upper := 0
	add := func(text *d2target.MText, font *d2graph.Scalar, e *d2graph.Edge, note *d2graph.Object) {
		if text.Language != "" || text.Text == "" {
			return
		}
		m := sequenceLines{edge: e, note: note, text: *text, opts: &opts, lines: strings.Split(text.Text, "\n")}
		splittable := false
		for _, line := range m.lines {
			ends := breakpoints(line)
			splittable = splittable || len(ends) > 1
			m.words = append(m.words, ends)
		}
		if splittable {
			m.font = g.LabelFont(font, opts.FontFamily, opts.MonoFontFamily)
			upper = max(upper, text.Dimensions.Width)
			labels = append(labels, m)
		}
	}
	for _, e := range sequenceEdges {
		add(e.Text(), e.Style.Font, e, nil)
	}
	for _, o := range objects {
		// Only plain, auto-sized pages. The first page in a shared
		// note owns the label and determines the size of the whole row.
		if o.Shape.Value == d2target.ShapePage && o.IsSequenceDiagramNote() && !o.SequenceNoteContinuation &&
			o.WidthAttr == nil && o.HeightAttr == nil && o.Icon == nil && o.Attributes.LabelPosition == nil {
			add(o.Text(), o.Style.Font, nil, o)
		}
	}
	if len(labels) == 0 {
		return nil
	}
	// Premeasured callers can supply runs as well as entire messages. Only
	// missing fragments need the bundled ruler, and only if a reflow is needed.
	if opts.Ruler == nil {
		opts.Ruler, err = textmeasure.NewRuler()
		if err != nil {
			return err
		}
	}
	trial := func(limit int, finish bool) (int64, error) {
		reset()
		for i := range labels {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			labels[i].wrap(limit, finish)
		}
		return layout()
	}

	// The narrowest treatment keeps indivisible identifiers intact. Even
	// when the target is impossible, take advantage of the space those words
	// require instead of forcing all shorter messages to one word per line.
	minimum := 0
	floor, err := trial(0, false)
	if conflict(err) {
		// One word per line can be too tall for a pipeline. Search
		// toward the original text, keeping the narrowest valid canvas.
		floor, minimum, err = natural, upper, nil
		for low, high := 0, upper; low+1 < high; {
			mid := low + (high-low)/2
			w, trialErr := trial(mid, false)
			if conflict(trialErr) {
				low = mid
				continue
			}
			if trialErr != nil {
				return trialErr
			}
			if w < floor {
				floor, minimum = w, mid
			}
			if w <= opts.Width {
				break
			}
			high = mid
		}
	}
	if err != nil {
		return err
	}
	target := max(opts.Width, floor)
	if natural <= target {
		reset()
		_, err = layout()
		return err
	}
	lo, err := widestFit(minimum, upper, target, func(limit int) (int64, error) {
		return trial(limit, false)
	})
	if err != nil {
		return err
	}
	if _, err = trial(lo, false); err != nil {
		return err
	}
	// A message crossing several lanes can spend the space already reserved
	// between its endpoints without pushing those participants apart.
	for i := range labels {
		m := &labels[i]
		if o := m.note; o != nil {
			// A shared note can already be wider than its text because
			// the outer actors determine its bounds.
			padding, _ := notePadding(o)
			m.room = int(o.Width-padding) - d2graph.INNER_LABEL_PADDING
			continue
		}
		e := m.edge
		if e.WrappedLabel == "" || len(e.Route) != 2 {
			continue
		}
		run := e.Route[1].X - e.Route[0].X
		candidate := *e
		m.room = sort.Search(upper, func(w int) bool {
			candidate.LabelDimensions.Width = w + 1
			return messageLabelRun(&candidate, run < 0, 0, 0) > math.Abs(run)
		})
	}
	width, err := trial(lo, true)
	if conflict(err) || err == nil && width > target {
		// Changing a row's height can change which side an automatic
		// activation caption occupies. Keep the last known fit.
		_, err = trial(lo, false)
	}
	return err
}

// The minimum already fits, and the natural layout at upper does not.
// Keep the largest measured fit even if changing an activation caption's
// side makes widths locally nonmonotonic.
func widestFit(lo, upper int, target int64, trial func(int) (int64, error)) (int, error) {
	for lo+1 < upper {
		mid := lo + (upper-lo)/2
		width, err := trial(mid)
		if err != nil {
			return 0, err
		}
		if width <= target {
			lo = mid
		} else {
			upper = mid
		}
	}
	return lo, nil
}

// A trial starts from measured geometry. Keep object identities and references
// intact, discarding synthetic lifelines, mirrors, checkpoint repetitions, and near objects.
func beforeLayout(g *d2graph.Graph) func() {
	original := *g
	objects := append(slices.Clip(g.Objects), g.Root)
	initial := make([]d2graph.Object, len(objects))
	for i, o := range objects {
		initial[i] = *o
		if o.Box != nil {
			initial[i].Box = geo.NewBox(nil, o.Width, o.Height)
		}
		if o == g.Root || o.IsSequenceDiagramActor() {
			initial[i].Children = maps.Clone(o.Children)
		}
	}
	edges := make([]d2graph.Edge, len(g.Edges))
	for i, e := range g.Edges {
		edges[i] = *e
	}
	return func() {
		*g = original
		for i, o := range objects {
			*o = initial[i]
			if o.Box != nil {
				o.Box = geo.NewBox(nil, o.Width, o.Height)
			}
			if o == g.Root || o.IsSequenceDiagramActor() {
				o.Children = maps.Clone(o.Children)
			}
		}
		for i, e := range g.Edges {
			*e = edges[i]
		}
	}
}

type sequenceLines struct {
	text      d2target.MText
	note      *d2graph.Object
	edge      *d2graph.Edge
	lines     []string
	words     [][]int
	opts      *FitOptions
	font      *d2fonts.FontFamily
	room      int
	runWidths map[[3]int]int
}

// Use Unicode line boundaries for CJK, but keep URLs, paths, hyphenated
// identifiers, non-breaking spaces, and grapheme clusters intact.
func breakpoints(line string) []int {
	var ends []int
	const identifierPunctuation = "/\\-_@"
	checkTokens := strings.ContainsAny(line, identifierPunctuation)
	var tokenEnd, opaqueEnd int
	// Scan graphemes and line boundaries independently. The combined
	// iterator also links in the Unicode word and sentence tables.
	graphemeState, lineState, lineEnd := -1, -1, 0
	for end := 0; end < len(line); {
		start := end
		cluster, _, _, state := uniseg.FirstGraphemeClusterInString(line[start:], graphemeState)
		graphemeState = state
		end += len(cluster)
		for lineEnd < end {
			segment, _, _, state := uniseg.FirstLineSegmentInString(line[lineEnd:], lineState)
			lineState = state
			lineEnd += len(segment)
		}
		// Unicode permits breaks between CJK characters even inside a URL.
		// Check each token once, keeping adjacent prose free to wrap.
		if checkTokens && start >= tokenEnd {
			tokenEnd = len(line)
			if sep := strings.IndexAny(line[start:], " \t\u3000、。！？「」"); sep >= 0 {
				tokenEnd = start + sep
			}
			if strings.ContainsAny(line[start:tokenEnd], identifierPunctuation) {
				opaqueEnd = tokenEnd
			}
		}
		if end < opaqueEnd || end == len(line) || end != lineEnd {
			continue
		}
		last, _ := utf8.DecodeLastRuneInString(line[:end])
		next, _ := utf8.DecodeRuneInString(line[end:])
		if last == ' ' || last == '\t' || cjk(last) || cjk(next) {
			ends = append(ends, end)
		}
	}
	return append(ends, len(line))
}

func cjk(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

func notePadding(o *d2graph.Object) (float64, float64) {
	x, y := shape.NewPage(o.Box).GetDefaultPadding()
	extraX, extraY := o.LabelDecorationPadding(shape.PAGE_TYPE)
	return x + extraX, y + extraY
}

func (m *sequenceLines) measure(s string, first bool) d2target.TextDimensions {
	t := m.text
	t.Text = s
	if e := m.edge; e != nil && first && !d2target.IsSequenceBadge(e.SequenceNumberStyle) {
		t.Text = d2target.SequenceCaption(e.SequenceOrdinal(), s)
	}
	return *d2graph.GetTextDimensions(m.opts.MeasuredTexts, m.opts.Ruler, &t, m.font)
}

func (m *sequenceLines) wrap(limit int, finish bool) {
	if finish {
		limit = max(limit, m.room)
	}
	if m.text.Dimensions.Width <= limit {
		return
	}
	// A badge occupies its own column alongside every line. Inline
	// numbers consume text width only on the first line.
	if m.edge != nil {
		limit -= m.edge.SequenceNumberWidth
	}
	var result []string
	for i := range m.lines {
		// Balance short captions. Keep longer paragraphs on the bounded
		// greedy path so a large input cannot cause quadratic measurement.
		const maxBalancedWords = 32
		if len(m.words[i]) == 1 {
			result = append(result, m.lines[i])
		} else if len(m.words[i]) <= maxBalancedWords {
			result = append(result, m.balance(i, limit)...)
		} else {
			result = append(result, m.splitLine(i, limit)...)
		}
	}
	s := strings.Join(result, "\n")
	if s == m.text.Text {
		return
	}
	dims := m.measure(s, true)
	if o := m.note; o != nil {
		o.WrappedLabel, o.LabelDimensions = s, dims
		x, y := notePadding(o)
		o.SizeToContent(float64(dims.Width+d2graph.INNER_LABEL_PADDING), float64(dims.Height+d2graph.INNER_LABEL_PADDING), x, y)
		return
	}
	e := m.edge
	e.WrappedLabel, e.LabelDimensions = s, dims
	if e.SequenceNumberWidth > 0 {
		_, height := d2target.SequenceBadgeTextSize(e.SequenceOrdinal(), m.text.FontSize, true)
		e.LabelDimensions.Width += e.SequenceNumberWidth
		e.LabelDimensions.Height = max(e.LabelDimensions.Height, height)
	}
}

// Prefer the fewest lines, then the least variation in line width. At a
// fixed line count the sum of squared widths penalizes short final lines.
func (m *sequenceLines) balance(i, limit int) []string {
	line, ends := m.lines[i], m.words[i]
	type cost struct {
		rows, next int
		squares    float64
	}
	if m.runWidths == nil {
		m.runWidths = make(map[[3]int]int)
	}
	best := make([]cost, len(ends)+1)
	for j := len(ends) - 1; j >= 0; j-- {
		start := 0
		if j > 0 {
			start = ends[j-1]
		}
		for k := j; k < len(ends); k++ {
			key := [3]int{i, j, k}
			w, ok := m.runWidths[key]
			if !ok {
				w = m.runWidth(i, start, ends[k])
				m.runWidths[key] = w
			}
			if w > limit && k > j {
				break
			}
			tail := best[k+1]
			next := cost{tail.rows + 1, k + 1, tail.squares + float64(w)*float64(w)}
			if k == j || next.rows < best[j].rows || next.rows == best[j].rows && next.squares < best[j].squares {
				best[j] = next
			}
		}
	}
	var result []string
	for j, start := 0, 0; j < len(ends); {
		j = best[j].next
		end := ends[j-1]
		result = append(result, strings.TrimRight(line[start:end], " \t"))
		start = end
	}
	return result
}

func (m *sequenceLines) runWidth(i, start, end int) int {
	s := strings.TrimRight(m.lines[i][start:end], " \t")
	return m.measure(s, i == 0 && start == 0).Width
}

func (m *sequenceLines) splitLine(i, limit int) []string {
	line, ends := m.lines[i], m.words[i]
	var result []string
	start := 0
	for len(ends) > 0 {
		// Exponential search limits the amount of text remeasured when
		// paragraphs are long but the available width is very small.
		fits := func(n int) bool { return m.runWidth(i, start, ends[n-1]) <= limit }
		n := 1
		for n*2 <= len(ends) && fits(n*2) {
			n *= 2
		}
		n += sort.Search(min(n, len(ends)-n), func(j int) bool { return !fits(n + j + 1) })
		end := ends[n-1]
		s := line[start:end]
		if end < len(line) {
			s = strings.TrimRight(s, " \t")
		}
		result = append(result, s)
		start = end
		ends = ends[n:]
	}
	return result
}
