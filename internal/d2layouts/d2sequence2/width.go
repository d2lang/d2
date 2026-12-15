package sequencediagram

import (
	"context"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/d2near"
	"github.com/d2lang/d2/internal/sequencewrap"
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
	var normal widthTrial
	selected := &normal
	defer func() {
		if err == nil {
			selected.diagram.warnConstraints(ctx)
		}
	}()
	reset := beforeLayout(g)
	if err := normal.fit(ctx, g, opts, constantNears, reset); err != nil {
		return err
	}
	if !normal.hasLoop {
		return nil
	}
	wraps := addedLines(g)
	if normal.width <= opts.Width && wraps == 0 {
		return nil
	}

	// Try the same fitting algorithm with the final lane's loops facing
	// inward. Compare finished canvases, including any extra lane spacing
	// caused by the new bends. A tie keeps the usual reading direction.
	reset()
	inside := widthTrial{inward: true}
	err = inside.fit(ctx, g, opts, constantNears, reset)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil && (normal.width > opts.Width && inside.width < normal.width ||
		inside.width <= opts.Width && addedLines(g) < wraps) && inside.diagram.loopsClear() {
		selected = &inside
		return nil
	}
	return normal.restore()
}

type widthTrial struct {
	restore         func() error
	shared          []laneConstraint
	diagram         *diagram
	width           int64
	hasLoop, inward bool
	relaxGuards     bool
}

func addedLines(g *d2graph.Graph) int {
	count := 0
	for _, e := range g.Edges {
		if e.WrappedLabel != "" {
			count += strings.Count(e.WrappedLabel, "\n") - strings.Count(e.Label.Value, "\n")
		}
	}
	for _, o := range g.Objects {
		if o.WrappedLabel != "" {
			count += strings.Count(o.WrappedLabel, "\n") - strings.Count(o.Label.Value, "\n")
		}
	}
	return count
}

func (fit *widthTrial) fit(ctx context.Context, g *d2graph.Graph, opts FitOptions, constantNears []*d2graph.Graph, reset func()) error {
	if err := fit.fitOnce(ctx, g, opts, constantNears, reset); err != nil {
		return err
	}
	if fit.width <= opts.Width || !fit.diagram.expandedGuards {
		return nil
	}
	// Even wrapping other labels could not make room for a guard. Allow
	// its backdrop to mask an activation only if this saves actual width.
	reset()
	compact := widthTrial{inward: fit.inward, relaxGuards: true}
	if err := compact.fitOnce(ctx, g, opts, constantNears, reset); err == nil && compact.width < fit.width {
		*fit = compact
		return nil
	}
	return fit.restore()
}

func (fit *widthTrial) fitOnce(ctx context.Context, g *d2graph.Graph, opts FitOptions, constantNears []*d2graph.Graph, reset func()) (err error) {
	sequenceEdges, objects := g.Edges, g.Objects
	step := int(defaultLaneStep)
	var canvas d2target.Diagram
	layout := func() (int64, error) {
		if err := layoutStep(ctx, g, float64(step), fit); err != nil {
			return 0, err
		}
		if err := d2near.Layout(ctx, g, constantNears); err != nil {
			return 0, err
		}
		if err := d2exporter.ExportInto(ctx, &canvas, g, opts.FontFamily, opts.MonoFontFamily); err != nil {
			return 0, err
		}
		width, err := d2svg.CanvasWidth(&canvas, opts.Pad)
		fit.width = width
		return width, err
	}
	natural, err := layout()
	// Replaying the winning parameters takes one pass and does not
	// require copying a complete graph with its synthetic objects.
	unwrapped := func() error {
		reset()
		_, err := layout()
		return err
	}
	fit.restore = unwrapped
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
			fit.restore = unwrapped
			err = unwrapped()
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
	// Adjacent messages often share phrases. Keep measurements local to
	// this fit so edits, different fonts and premeasured callers never mix.
	metrics := make(map[runStyle]map[string]d2target.TextDimensions)
	remaining := 32768 // Limit cached fragments across all sizes and styles.
	upper := 0
	add := func(text *d2target.MText, font *d2graph.Scalar, e *d2graph.Edge, note *d2graph.Object) {
		if text.Language != "" || text.Text == "" {
			return
		}
		m := sequenceLines{edge: e, note: note, text: *text, opts: &opts, lines: strings.Split(text.Text, "\n")}
		splittable := false
		for _, line := range m.lines {
			ends := sequencewrap.Breakpoints(line)
			splittable = splittable || len(ends) > 1
			m.words = append(m.words, sequenceLine{ends: ends})
		}
		if splittable {
			m.font = g.LabelFont(font, opts.FontFamily, opts.MonoFontFamily)
			style := runStyle{size: text.FontSize, bold: text.IsBold, italic: text.IsItalic}
			if m.font != nil {
				style.font = *m.font
			}
			if metrics[style] == nil {
				metrics[style] = make(map[string]d2target.TextDimensions)
			}
			m.metrics, m.remaining = metrics[style], &remaining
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
	// Many adjacent limits select identical line breaks. Only reroute
	// when the measured input changes, and never reuse a failed trial.
	valid := false
	trial := func(limit int, finish bool) (int64, error) {
		changed := !valid
		for i := range labels {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			m := &labels[i]
			wrapped := m.wrap(limit, finish)
			changed = changed || wrapped != m.wrapped
			m.wrapped = wrapped
		}
		if !changed {
			return fit.width, nil
		}
		reset()
		for i := range labels {
			labels[i].apply()
		}
		width, err := layout()
		valid = err == nil
		return width, err
	}

	fit.restore = func() error {
		reset()
		for i := range labels {
			labels[i].apply()
		}
		_, err := layout()
		return err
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
		fit.restore = unwrapped
		return unwrapped()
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

type runStyle struct {
	font         d2fonts.FontFamily
	size         int
	bold, italic bool
}

type sequenceLine struct {
	ends         []int
	measurements sequencewrap.Measurements
}

type sequenceLines struct {
	text      d2target.MText
	note      *d2graph.Object
	edge      *d2graph.Edge
	lines     []string
	words     []sequenceLine
	opts      *FitOptions
	font      *d2fonts.FontFamily
	room      int
	wrapped   string
	metrics   map[string]d2target.TextDimensions
	remaining *int
	lo, hi    int
}

func notePadding(o *d2graph.Object) (float64, float64) {
	x, y := shape.NewPage(o.Box).GetDefaultPadding()
	extraX, extraY := o.LabelDecorationPadding(shape.PAGE_TYPE)
	return x + extraX, y + extraY
}

func (m *sequenceLines) measure(s string, first bool) d2target.TextDimensions {
	if e := m.edge; e != nil && first && !d2target.IsSequenceBadge(e.SequenceNumberStyle) {
		s = d2target.SequenceCaption(e.SequenceOrdinal(), s)
	}
	if dims, ok := m.metrics[s]; ok {
		return dims
	}
	t := m.text
	t.Text = s
	dims := *d2graph.GetTextDimensions(m.opts.MeasuredTexts, m.opts.Ruler, &t, m.font)
	if *m.remaining > 0 && len(s) <= 512 {
		(*m.remaining)--
		m.metrics[s] = dims
	}
	return dims
}

func (m *sequenceLines) wrap(limit int, finish bool) string {
	if finish {
		limit = max(limit, m.room)
	}
	if m.text.Dimensions.Width <= limit {
		m.lo, m.hi = 0, 0
		return ""
	}
	// A badge occupies its own column alongside every line. Inline
	// numbers consume text width only on the first line.
	if m.edge != nil {
		limit -= m.edge.SequenceNumberWidth
	}
	// Split compares a run to the limit before considering a break.
	// If no comparison can change, even a different limit must choose
	// the same lines. This also covers the greedy long-paragraph path.
	if limit >= m.lo && limit < m.hi {
		return m.wrapped
	}
	m.lo, m.hi = math.MinInt, math.MaxInt
	var result []string
	for i, line := range m.lines {
		words := &m.words[i]
		parts, lo, hi := words.measurements.Split(line, words.ends, limit, func(start, end int) int {
			s := strings.TrimRight(line[start:end], " \t")
			return m.measure(s, i == 0 && start == 0).Width
		})
		m.lo, m.hi = max(m.lo, lo), min(m.hi, hi)
		result = append(result, parts...)
	}
	s := strings.Join(result, "\n")
	if s == m.text.Text {
		return ""
	}
	return s
}

func (m *sequenceLines) apply() {
	s := m.wrapped
	if s == "" {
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
