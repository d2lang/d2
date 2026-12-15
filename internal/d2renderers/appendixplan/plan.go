// Package appendixplan assigns the same shape footnotes to SVG and scene exports.
package appendixplan

import (
	"sort"

	"github.com/d2lang/d2/d2target"
)

type Numbers struct {
	Tooltip, Link int
}

type Row struct {
	Shape   int
	Tooltip bool
	Text    string
}

type Plan struct {
	// Markers are keyed by index into Diagram.Shapes. Each visible copy
	// needs a marker, but its number can refer to an existing row.
	Markers map[int]Numbers
	Rows    []Row
}

func New(shapes []d2target.Shape) Plan {
	var order, headers []int
	for i := range shapes {
		s := &shapes[i]
		if s.Tooltip == "" && s.Link == "" || s.SequenceRole != "" && s.Opacity == 0 {
			continue
		}
		order = append(order, i)
		if s.IsSequenceHeader() {
			headers = append(headers, i)
		}
	}
	if len(order) == 0 {
		return Plan{}
	}
	// Checkpoint copies and mirrors can precede an original actor in
	// Shapes. Order headers by the first visible row, then by lane.
	// Preserve the definition order of all other shapes.
	sort.SliceStable(headers, func(i, j int) bool {
		a, b := &shapes[headers[i]], &shapes[headers[j]]
		if y, z := a.Pos.Y+a.Height/2, b.Pos.Y+b.Height/2; y != z {
			return y < z
		}
		return a.Pos.X < b.Pos.X
	})
	type reference struct {
		actor, text, link string
		tooltip           bool
	}
	seen := make(map[reference]int)
	p := Plan{Markers: make(map[int]Numbers, len(order))}
	for _, i := range order {
		actor := ""
		if shapes[i].IsSequenceHeader() {
			i, headers = headers[0], headers[1:]
			actor = shapes[i].SequenceRepeatOf
			if shapes[i].SequenceRole == "actor" {
				actor = shapes[i].ID
			}
		}
		s := &shapes[i]
		number := func(text, link string, tooltip bool) int {
			// A positioned sequence tooltip is already visible on the
			// diagram. Neither renderer draws a reference badge for it.
			if text == "" || tooltip && s.SequenceRole != "" && s.TooltipPosition != "" {
				return 0
			}
			if actor != "" {
				key := reference{actor, text, link, tooltip}
				if n := seen[key]; n != 0 {
					return n
				}
				seen[key] = len(p.Rows) + 1
			}
			p.Rows = append(p.Rows, Row{i, tooltip, text})
			return len(p.Rows)
		}
		// Paired badges on a sequence header or span read left to right:
		// the link sits to the left of the tooltip. Preserve the usual
		// tooltip-first ordering everywhere else.
		if (s.IsSequenceHeader() || s.SequenceRole == "span") && s.TooltipPosition == "" {
			p.Markers[i] = Numbers{Link: number(s.AppendixLinkText(), s.Link, false), Tooltip: number(s.Tooltip, "", true)}
		} else {
			p.Markers[i] = Numbers{Tooltip: number(s.Tooltip, "", true), Link: number(s.AppendixLinkText(), s.Link, false)}
		}
	}
	return p
}
