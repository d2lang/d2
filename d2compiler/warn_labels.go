package d2compiler

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/lib/textmeasure"
)

// Validate against the built-in SVG renderer after board links are resolved.
// A dropped link cannot override an edge label's color.
func (c *compiler) warnLabels(g *d2graph.Graph, _ *d2ir.Map) {
	for _, obj := range g.Objects {
		if c.stopped() {
			return
		}
		if obj.Tooltip == nil || obj.TooltipPosition != nil || obj.Tooltip.Value == "" || c.usedSettings[obj.Tooltip.MapKey] {
			continue
		}
		block, ok := c.directLiteralSetting(obj.Tooltip).(*d2ast.BlockString)
		if !ok || block.ImplicitTag || (block.Tag != "md" && block.Tag != "markdown") {
			continue
		}
		if difference := hoverTooltipDifference(block.Value); difference != "" {
			c.warnAt("markdown-in-hover-tooltip", block.Range, difference+" Use plain text for hover, or set tooltip.near for a formatted, always-visible callout.")
		}
	}
	for _, edge := range g.Edges {
		if c.stopped() {
			return
		}
		if edge.Language != "" || edge.Label.Value == "" {
			continue
		}
		if edge.Link != nil && edge.Link.Value != "" && c.directLiteralSetting(edge.Style.FontColor) != nil && !c.usedSettings[edge.Style.FontColor.MapKey] {
			ink := edge.Style.FontColor.Value
			rgba, ok := color.ParseRGBA(ink)
			if !ok || rgba.R != 0 || rgba.G != 0 || rgba.B != 255 || rgba.A != 255 {
				msg := fmt.Sprintf("The clickable SVG label uses the link color instead of its explicit font color %q.", ink)
				if len(edge.Label.Value) <= 100 && simpleMarkdownLabel.MatchString(edge.Label.Value) {
					msg += fmt.Sprintf(" Use |md %s | to keep the link and the requested color.", edge.Label.Value)
				} else {
					msg += " A Markdown label can keep both the link and the requested color."
				}
				c.warnAt("linked-edge-font-color", edge.Style.FontColor.MapKey.Range, msg)
			}
		}
		if !c.directTrueSetting(edge.Style.Bold) || !c.directTrueSetting(edge.Style.Italic) {
			continue
		}
		first, last := edge.Style.Bold.MapKey.Range, edge.Style.Italic.MapKey.Range
		if last.Before(first) {
			first, last = last, first
		}
		msg := fmt.Sprintf("The plain SVG label uses bold and drops the italic slant. The other setting is at %s.", first)
		if len(edge.Label.Value) <= 100 && simpleMarkdownLabel.MatchString(edge.Label.Value) {
			msg += fmt.Sprintf(" Use |md ***%s*** | for both styles.", edge.Label.Value)
		} else {
			msg += " Use bold and italic Markdown emphasis to display both styles."
		}
		c.warnAt("plain-label-bold-italic", last, msg)
	}
}

// Suggest a full Markdown spelling only when it will reproduce a short, single-line
// plain label without interpreting any of its characters as inline or block markup.
var simpleMarkdownLabel = regexp.MustCompile(`^[\p{L}\p{N}]+( [\p{L}\p{N}]+)*$`)

func (c *compiler) directTrueSetting(setting *d2graph.Scalar) bool {
	if c.directLiteralSetting(setting) == nil {
		return false
	}
	value, _ := strconv.ParseBool(setting.Value)
	return value
}

func (c *compiler) directLiteralSetting(setting *d2graph.Scalar) d2ast.Scalar {
	if setting == nil || !c.directKey(setting.MapKey) {
		return nil
	}
	k := setting.MapKey
	value := k.Primary.Unbox()
	if value == nil {
		value = k.Value.ScalarBox().Unbox()
	}
	if value == nil || value.ScalarString() != setting.Value {
		return nil
	}
	return literalValue(value)
}

// ScalarString returns only the first literal segment of an interpolated
// string. Comparing it as a complete value can report a spurious conflict.
func literalValue(value d2ast.Scalar) d2ast.Scalar {
	switch s := value.(type) {
	case *d2ast.Null, *d2ast.Suspension:
		return nil
	case *d2ast.UnquotedString:
		if len(s.Value) != 1 || s.Value[0].String == nil {
			return nil
		}
	case *d2ast.DoubleQuotedString:
		if len(s.Value) != 1 || s.Value[0].String == nil {
			return nil
		}
	}
	return value
}

// Compare the hover behavior to the same Markdown interpretation used for the
// positioned tooltip. Punctuation in plain text (e.g. foo_bar) stays quiet.
func hoverTooltipDifference(source string) string {
	rendered, err := textmeasure.RenderMarkdown(source)
	if err != nil {
		return ""
	}
	tokens := html.NewTokenizer(strings.NewReader(rendered))
	inParagraph := false
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return ""
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := tokens.TagName()
			switch string(name) {
			case "p":
				inParagraph = true
			case "em", "strong":
				count := 1
				if string(name) == "strong" {
					count = 2
				}
				if tokens.Next() == html.TextToken {
					word := string(tokens.Text())
					if len(word) > 0 && len(word) <= 60 && !strings.ContainsRune(word, '\n') {
						for _, marker := range []string{"*", "_"} {
							delim := strings.Repeat(marker, count)
							literal := delim + word + delim
							if strings.Contains(source, literal) {
								return fmt.Sprintf("The SVG hover tooltip displays the emphasis markers in %q literally.", literal)
							}
						}
					}
				}
				return "The SVG hover tooltip displays the Markdown emphasis markers literally."
			case "code", "pre", "a", "img", "h1", "h2", "h3", "h4", "h5", "h6", "ul", "ol", "blockquote", "del", "table":
				return "The SVG hover tooltip displays the Markdown markup literally."
			}
		case html.EndTagToken:
			name, _ := tokens.TagName()
			if string(name) == "p" {
				inParagraph = false
			}
		case html.TextToken:
			if inParagraph {
				before, after, found := strings.Cut(strings.TrimSpace(string(tokens.Text())), "\n")
				if found {
					left, right := strings.Fields(before), strings.Fields(after)
					if len(left) > 0 && len(right) > 0 && len(left[len(left)-1])+len(right[0]) <= 80 {
						return fmt.Sprintf("The SVG hover tooltip preserves the line break between %q and %q.", left[len(left)-1], right[0])
					}
					return "The SVG hover tooltip preserves the line break within this Markdown paragraph."
				}
			}
		}
	}
}
