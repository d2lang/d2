package textmeasure

import (
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
	"github.com/yuin/goldmark/v2/util"
)

var linkSpansKey = parser.NewContextKey()

// markdownLinkParser matches markdownParser's CommonMark + GFM grammar while
// recording each ast.Link's exact source span as it is parsed.
var markdownLinkParser = parser.New(
	parser.WithDefaultParsers(false),
	parser.WithBlockParsers(
		util.Prioritized(parser.NewSetextHeadingParser(), 100),
		util.Prioritized(parser.NewThematicBreakParser(), 200),
		util.Prioritized(parser.NewListParser(), 300),
		util.Prioritized(parser.NewListItemParser(), 400),
		util.Prioritized(parser.NewCodeBlockParser(), 500),
		util.Prioritized(parser.NewATXHeadingParser(), 600),
		util.Prioritized(parser.NewFencedCodeBlockParser(), 700),
		util.Prioritized(parser.NewBlockquoteParser(), 800),
		util.Prioritized(parser.NewHTMLBlockParser(), 900),
		util.Prioritized(parser.NewParagraphParser(), 1000),
	),
	parser.WithInlineParsers(
		util.Prioritized(parser.NewCodeSpanParser(), 100),
		util.Prioritized[parser.InlineParser](linkSpanParser{parser.NewLinkParser()}, 200),
		util.Prioritized(parser.NewAutoLinkParser(), 300),
		util.Prioritized(parser.NewRawHTMLParser(), 400),
		util.Prioritized(parser.NewEmphasisParser(), 500),
	),
	parser.WithParagraphTransformers(
		util.Prioritized(parser.LinkReferenceParagraphTransformer, 100),
	),
	parser.WithExtensions(
		extension.NewStrikethroughParser(),
		extension.NewTableParser(),
	),
)

type markdownLinkSpan struct {
	start    int
	labelEnd int
	end      int
	segments []text.Segment
}

type linkSpanParser struct {
	parser.InlineParser
}

func (p linkSpanParser) CloseBlock(parent ast.Node, block text.Reader, pc parser.Context) {
	if cb, ok := p.InlineParser.(parser.CloseBlocker); ok {
		cb.CloseBlock(parent, block, pc)
	}
}

func (p linkSpanParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	line, segment := block.PeekLine()
	node := p.InlineParser.Parse(parent, block, pc)
	link, ok := node.(*ast.Link)
	if !ok {
		return node
	}
	spans, _ := pc.Get(linkSpansKey).(map[*ast.Link]markdownLinkSpan)
	if spans == nil {
		return node
	}
	var segments []text.Segment
	if bn, ok := parent.(ast.BlockNode); ok {
		segments = bn.Source()
	}
	var labelEnd int
	if len(line) > 0 && line[0] == ']' {
		labelEnd = segment.Start
	} else if t, ok := link.FirstChild().(*ast.Text); ok && link.ChildCount() == 1 && !t.Value.IsOwned() {
		labelEnd = t.Value.Index().Stop
	} else {
		return node
	}
	endLine, endSeg := block.Position()
	end := endSeg.Start
	if endLine > 0 && endLine < len(segments) && endSeg.Start == segments[endLine].Start {
		end = segments[endLine-1].Stop
	}
	start := link.Pos()
	if start < 0 || labelEnd <= start || end <= labelEnd || end > len(block.Source()) {
		return node
	}
	spans[link] = markdownLinkSpan{
		start:    start,
		labelEnd: labelEnd,
		end:      end,
		segments: segments,
	}
	return node
}

// EmphasizeMarkdownLinks parses Markdown and replaces each real Markdown link
// for which match(destination) returns true with strong emphasis over its
// label. Code spans, fenced/indented code blocks, images, and escaped brackets
// are left untouched, and match is called in document reading order.
func EmphasizeMarkdownLinks(markdown string, match func(destination string) bool) (string, bool) {
	if !strings.Contains(markdown, "[") {
		return markdown, false
	}

	source := []byte(markdown)
	spans := make(map[*ast.Link]markdownLinkSpan)
	pc := parser.NewContext()
	pc.Set(linkSpansKey, spans)
	doc := markdownLinkParser.Parse(source, parser.WithContext(pc))

	type linkEdit struct {
		span         markdownLinkSpan
		coreStart    int
		coreEnd      int
		singleStrong bool
		inEmphasis   bool
	}
	var edits []linkEdit
	emphasisDepth := 0
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		switch n.(type) {
		case *ast.Emphasis, *ast.Strong:
			if entering {
				emphasisDepth++
			} else {
				emphasisDepth--
			}
			return ast.WalkContinue, nil
		}
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.Image, *ast.CodeBlock, *ast.CodeSpan, *ast.HTMLBlock, *ast.RawHTML:
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			span, ok := spans[node]
			if !ok {
				return ast.WalkSkipChildren, nil
			}
			coreStart, coreEnd, ok := linkCoreBounds(markdown, span)
			if !ok {
				return ast.WalkSkipChildren, nil
			}
			dest := node.Destination.Value(source)
			if dest == "" || !match(dest) {
				return ast.WalkSkipChildren, nil
			}
			edits = append(edits, linkEdit{
				span:         span,
				coreStart:    coreStart,
				coreEnd:      coreEnd,
				singleStrong: linkIsSingleStrong(node, source),
				inEmphasis:   emphasisDepth > 0,
			})
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})

	if len(edits) == 0 {
		return markdown, false
	}

	var out strings.Builder
	out.Grow(len(markdown))
	cursor := 0
	lastEnd := -1
	lastRune := '\n'
	for _, edit := range edits {
		if edit.span.start < cursor {
			continue
		}
		out.WriteString(markdown[cursor:edit.span.start])

		lead := markdown[edit.span.start+1 : edit.coreStart]
		core := markdown[edit.coreStart:edit.coreEnd]
		trail := markdown[edit.coreEnd:edit.span.labelEnd]

		prevRune := '\n'
		switch {
		case lead != "":
			prevRune, _ = utf8.DecodeLastRuneInString(lead)
		case lastEnd == edit.span.start:
			prevRune = lastRune
		case edit.span.start > 0:
			prevRune, _ = utf8.DecodeLastRuneInString(markdown[:edit.span.start])
		}
		nextRune := '\n'
		switch {
		case trail != "":
			nextRune, _ = utf8.DecodeRuneInString(trail)
		case edit.span.end < len(markdown):
			nextRune, _ = utf8.DecodeRuneInString(markdown[edit.span.end:])
		}

		var replacement string
		switch {
		case edit.singleStrong && canUnwrapStrong(prevRune, nextRune, core, edit.inEmphasis):
			replacement = lead + core + trail
		case canWrapWithAsterisks(prevRune, nextRune, core, edit.inEmphasis):
			replacement = lead + "**" + core + "**" + trail
		default:
			if endsWithUnescapedBackslash(core) && len(trail) > 0 {
				_, size := utf8.DecodeRuneInString(trail)
				core = markdown[edit.coreStart : edit.coreEnd+size]
				trail = trail[size:]
			}
			replacement = lead + "<strong>" + core + "</strong>" + trail
		}

		out.WriteString(replacement)
		if replacement != "" {
			lastRune, _ = utf8.DecodeLastRuneInString(replacement)
		}
		lastEnd = edit.span.end
		cursor = edit.span.end
	}
	out.WriteString(markdown[cursor:])
	return out.String(), true
}

func linkCoreBounds(source string, span markdownLinkSpan) (int, int, bool) {
	labelStart, labelEnd := span.start+1, span.labelEnd
	if labelStart >= labelEnd {
		return 0, 0, false
	}
	coreStart, coreEnd := -1, -1
	scan := func(segStart, segStop int) {
		lo := max(labelStart, segStart)
		hi := min(labelEnd, segStop)
		for i := lo; i < hi; {
			r, size := utf8.DecodeRuneInString(source[i:hi])
			if !util.IsSpaceRune(r) {
				if coreStart < 0 {
					coreStart = i
				}
				coreEnd = i + size
			}
			i += size
		}
	}
	if len(span.segments) == 0 {
		scan(labelStart, labelEnd)
	} else {
		for _, seg := range span.segments {
			if seg.Stop <= labelStart {
				continue
			}
			if seg.Start >= labelEnd {
				break
			}
			scan(seg.Start, seg.Stop)
		}
	}
	if coreStart < 0 {
		return 0, 0, false
	}
	return coreStart, coreEnd, true
}

func linkIsSingleStrong(link *ast.Link, source []byte) bool {
	var strong *ast.Strong
	for child := link.FirstChild(); child != nil; child = child.NextSibling() {
		if t, ok := child.(*ast.Text); ok && strings.TrimFunc(t.Value.Str(source), util.IsSpaceRune) == "" {
			continue
		}
		if s, ok := child.(*ast.Strong); ok && strong == nil {
			strong = s
			continue
		}
		return false
	}
	return strong != nil
}

func canUnwrapStrong(prevRune, nextRune rune, core string, inEmphasis bool) bool {
	var delim byte
	switch {
	case len(core) > 4 && strings.HasPrefix(core, "**") && !strings.HasPrefix(core, "***") &&
		strings.HasSuffix(core, "**") && !strings.HasSuffix(core, "***"):
		delim = '*'
	case len(core) > 4 && strings.HasPrefix(core, "__") && !strings.HasPrefix(core, "___") &&
		strings.HasSuffix(core, "__") && !strings.HasSuffix(core, "___"):
		delim = '_'
	default:
		return false
	}
	if prevRune == rune(delim) || prevRune == '\\' || nextRune == rune(delim) {
		return false
	}
	inner := core[2 : len(core)-2]
	first, _ := utf8.DecodeRuneInString(inner)
	last, _ := utf8.DecodeLastRuneInString(inner)
	openLeft := parser.IsLeftFlankingDelimiterRun(prevRune, first)
	openRight := parser.IsRightFlankingDelimiterRun(prevRune, first)
	closeLeft := parser.IsLeftFlankingDelimiterRun(last, nextRune)
	closeRight := parser.IsRightFlankingDelimiterRun(last, nextRune)
	if !openLeft || !closeRight {
		return false
	}
	if delim == '_' {
		if (openRight && !util.IsPunctRune(prevRune)) || (closeLeft && !util.IsPunctRune(nextRune)) {
			return false
		}
	}
	if inEmphasis && (openRight || closeLeft) {
		return false
	}
	return true
}

func canWrapWithAsterisks(prevRune, nextRune rune, core string, inEmphasis bool) bool {
	if strings.ContainsRune(core, '*') || endsWithUnescapedBackslash(core) {
		return false
	}
	if prevRune == '*' || prevRune == '\\' || nextRune == '*' {
		return false
	}
	first, _ := utf8.DecodeRuneInString(core)
	last, _ := utf8.DecodeLastRuneInString(core)
	if !parser.IsLeftFlankingDelimiterRun(prevRune, first) || !parser.IsRightFlankingDelimiterRun(last, nextRune) {
		return false
	}
	if inEmphasis && (parser.IsRightFlankingDelimiterRun(prevRune, first) || parser.IsLeftFlankingDelimiterRun(last, nextRune)) {
		return false
	}
	return true
}

func endsWithUnescapedBackslash(s string) bool {
	n := 0
	for i := len(s) - 1; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}
