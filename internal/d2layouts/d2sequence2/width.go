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

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/d2near"
	"github.com/d2lang/d2/lib/geo"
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
func LayoutToWidth(ctx context.Context, g *d2graph.Graph, opts FitOptions, constantNears []*d2graph.Graph) error {
	sequenceEdges := g.Edges
	reset := beforeLayout(g)
	step := int(defaultLaneStep)
	layout := func() (int64, error) {
		if err := layoutStep(ctx, g, float64(step)); err != nil {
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
	// Relax only the preferred center distance before introducing any
	// line breaks. The lane solver still enforces the normal clearance
	// for actors, spans, and messages, even at a preferred step of zero.
	if g.Root.HorizontalGap == nil && g.Root.GridGap == nil {
		tryStep := func(n int) (int64, error) {
			reset()
			step = n
			return layout()
		}
		natural, err = tryStep(0)
		if err != nil {
			return err
		}
		if natural <= opts.Width {
			best, err := widestFit(defaultLaneStep, opts.Width, tryStep)
			if err != nil {
				return err
			}
			_, err = tryStep(best)
			return err
		}
	}
	var messages []messageLines
	upper := 0
	for _, e := range sequenceEdges {
		if e.Language != "" || e.Label.Value == "" {
			continue
		}
		lines := strings.Split(e.Label.Value, "\n")
		var words [][]int
		splittable := false
		for _, line := range lines {
			breaks := breakpoints(line)
			splittable = splittable || len(breaks) > 1
			words = append(words, breaks)
		}
		if !splittable {
			continue
		}
		upper = max(upper, e.LabelDimensions.Width)
		messages = append(messages, messageLines{
			edge: e, lines: lines, words: words, opts: &opts,
			font: g.LabelFont(e.Style.Font, opts.FontFamily, opts.MonoFontFamily),
		})
	}
	if len(messages) == 0 {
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
		for i := range messages {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			messages[i].wrap(limit, finish)
		}
		return layout()
	}

	// The narrowest treatment keeps indivisible identifiers intact. Even
	// when the target is impossible, take advantage of the space those words
	// require instead of forcing all shorter messages to one word per line.
	floor, err := trial(0, false)
	if err != nil {
		return err
	}
	target := max(opts.Width, floor)
	if natural <= target {
		reset()
		_, err = layout()
		return err
	}
	lo, err := widestFit(upper, target, func(limit int) (int64, error) {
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
	for i := range messages {
		e := messages[i].edge
		if e.WrappedLabel == "" || len(e.Route) != 2 {
			continue
		}
		run := e.Route[1].X - e.Route[0].X
		candidate := *e
		messages[i].room = sort.Search(upper, func(w int) bool {
			candidate.LabelDimensions.Width = w + 1
			return messageLabelRun(&candidate, run < 0, 0, 0) > math.Abs(run)
		})
	}
	width, err := trial(lo, true)
	if err == nil && width > target {
		// Changing a row's height can change which side an automatic
		// activation caption occupies. Keep the last known fit.
		_, err = trial(lo, false)
	}
	return err
}

// The minimum already fits, and the natural layout at upper does not.
// Keep the largest measured fit even if changing an activation caption's
// side makes widths locally nonmonotonic.
func widestFit(upper int, target int64, trial func(int) (int64, error)) (int, error) {
	lo := 0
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

type messageLines struct {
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

func (m *messageLines) measure(s string, first bool) d2target.TextDimensions {
	t := m.edge.Text()
	t.Text = s
	if first && !d2target.IsSequenceBadge(m.edge.SequenceNumberStyle) {
		t.Text = d2target.NumberedCaption(m.edge.SequenceNumber, s)
	}
	return *d2graph.GetTextDimensions(m.opts.MeasuredTexts, m.opts.Ruler, t, m.font)
}

func (m *messageLines) wrap(limit int, finish bool) {
	e := m.edge
	if finish {
		limit = max(limit, m.room)
	}
	if e.LabelDimensions.Width <= limit {
		return
	}
	// A badge has its own column alongside every line. Inline numbers
	// consume text width only on the first line of the message.
	limit -= e.SequenceNumberWidth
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
	if s := strings.Join(result, "\n"); s != e.Label.Value {
		e.WrappedLabel = s
		e.LabelDimensions = m.measure(s, true)
		if e.SequenceNumberWidth > 0 {
			_, height := d2target.SequenceBadgeSize(e.SequenceNumber, e.Text().FontSize, true)
			e.LabelDimensions.Width += e.SequenceNumberWidth
			e.LabelDimensions.Height = max(e.LabelDimensions.Height, height)
		}
	}
}

// Prefer the fewest lines, then the least variation in line width. At a
// fixed line count the sum of squared widths penalizes short final lines.
func (m *messageLines) balance(i, limit int) []string {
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

func (m *messageLines) runWidth(i, start, end int) int {
	s := strings.TrimRight(m.lines[i][start:end], " \t")
	return m.measure(s, i == 0 && start == 0).Width
}

func (m *messageLines) splitLine(i, limit int) []string {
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
