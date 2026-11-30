package d2animate

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"image"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/svg"
)

// A fragment identifies the source shape or edge as well as the destination board.
type layerLink struct {
	from, to      int
	shapeID, href string
	connection    bool
	legs          []frameLeg
	cameras       []string // One animation for each board visited by the click.
	duration      int
	inner         *d2target.Diagram
	id            string
}

func (l layerLink) hasCamera() bool {
	return len(l.legs) > 0 && l.duration > 0
}

func (l layerLink) hasLayerSequence(slots []layerSlot) bool {
	return (l.hasCamera() || l.inner != nil) && len(slots) > 0 && slots[l.to].count > 1
}

func layerLinks(nav *LayerNavigation, frames []Frame, zoomMS int) []layerLink {
	// A tween sample belongs to the next exact board on the timeline. Use its
	// currently drawn shape as the portal, and always arrive at an exact board.
	destinations := make(map[*d2target.Diagram]int)
	owners := make([]*d2target.Diagram, len(frames))
	var owner *d2target.Diagram
	for i := len(frames) - 1; i >= 0; i-- {
		if !frames[i].TweenSample {
			owner = frames[i].Diagram
			destinations[owner] = i
		}
		owners[i] = owner
	}
	var links []layerLink
	for i, frame := range frames {
		add := func(id, href string, shape *d2target.Shape) {
			if href == "" {
				return
			}
			board := nav.destination(href)
			to, ok := destinations[board]
			if !ok || board == nil {
				return
			}
			legs := indexRoute(nav.Route(owners[i], board), destinations, i, to)
			if shape != nil && len(legs) == 1 && legs[0].zoom.Inward {
				// Enter through the clicked shape, even when several shapes open this layer.
				if shape.Width > 0 && shape.Height > 0 {
					legs[0].zoom.Focus = shape
				} else {
					legs = nil
				}
			}
			var inner *d2target.Diagram
			if len(legs) > 0 {
				inner = nav.boards[owners[i]].layer
				if legs[len(legs)-1].zoom.Inward {
					inner = nav.boards[board].layer
				}
			}
			if zoomMS <= 0 {
				legs = nil
			}
			clickMS := NewLayerRouteTiming(len(legs), zoomMS).DurationMS()
			links = append(links, layerLink{from: i, to: to, shapeID: id, href: href, connection: shape == nil, duration: clickMS, legs: legs, inner: inner})
		}
		for j := range frame.Diagram.Shapes {
			shape := &frame.Diagram.Shapes[j]
			add(shape.ID, shape.Link, shape)
		}
		for j := range frame.Diagram.Connections {
			edge := &frame.Diagram.Connections[j]
			add(edge.ID, edge.Link, nil)
		}
	}
	return links
}

// Each board on a click route has at most two camera moves. An intermediate
// board holds at its ordinary scale before departing through the next portal.
// Reuse keyframes whenever both moves have the same geometry and timing.
func writeClickZooms(css *bytes.Buffer, links []layerLink, hash string, viewport image.Rectangle, offsets []image.Point, zoomMS int) {
	if zoomMS <= 0 {
		return
	}
	type camera struct {
		x, y, width, height int
		inward              bool
	}
	geometry := func(z LayerZoom) camera {
		return camera{z.Focus.Pos.X + z.offset.X, z.Focus.Pos.Y + z.offset.Y, z.Focus.Width, z.Focus.Height, z.Inward}
	}
	type track struct {
		arrival, departure camera
		outer, inner       image.Rectangle
		position, legs     int
		origin             int
		pullback           bool
	}
	keyframes := make(map[track]string)
	for i := range links {
		link := &links[i]
		if !link.hasCamera() {
			continue
		}
		legs := link.legs
		timing := NewLayerRouteTiming(len(legs), zoomMS)
		total := float64(timing.DurationMS())
		for j := range legs {
			leg := &legs[j]
			leg.zoom = placedZoom(leg.zoom, offsets, leg.from, leg.to)
		}
		pullback := newFramePullback(legs, nil)
		link.cameras = make([]string, len(legs)+1)
		for pos := range link.cameras {
			key := track{position: pos, legs: len(legs)}
			if pos > 0 && pos < len(legs) {
				// Consecutive clicks can traverse the same waypoint. Its animation
				// must restart even if the two portal geometries are identical.
				key.origin = link.from
			}
			if pos > 0 {
				key.arrival = geometry(legs[pos-1].zoom)
			}
			if pos < len(legs) {
				key.departure = geometry(legs[pos].zoom)
			}
			if pullback != nil {
				key.pullback = true
				key.outer, key.inner = pullback.portal(pos-2), pullback.portal(pos+1)
			}
			name, ok := keyframes[key]
			if !ok {
				name = "d2-click-" + hash + "-" + strconv.Itoa(len(keyframes))
				keyframes[key] = name
				css.WriteString("@keyframes " + name + "{")
				if pos > 1 {
					css.WriteString("0%{opacity:0;visibility:hidden}")
				}
				if pullback != nil {
					pullback.writeSamples(css, viewport, pos, 0, total, total, false)
				} else {
					if pos > 0 {
						z := legs[pos-1].zoom
						start, duration := timing.Leg(pos - 1)
						writeZoomSamples(css, z, viewport, !z.Inward, start, duration, total, false, false)
					}
					if pos < len(legs) {
						z := legs[pos].zoom
						start, duration := timing.Leg(pos)
						writeZoomSamples(css, z, viewport, z.Inward, start, duration, total, false, false)
					}
				}
				if pos+1 < len(legs) {
					css.WriteString("100%{opacity:0;visibility:hidden}")
				}
				css.WriteByte('}')
			}
			link.cameras[pos] = name
		}
	}
}

type shapeAnchor struct {
	open, class string // Exact D2 anchor markup and the enclosed shape's class.
}

type edgeAnchor struct {
	open  string
	route int
}

type linkSpan struct {
	start, end, route int
}

// Visit group wrappers, skipping rich text, icon SVGs and other embedded trees
// as opaque XML. Match shape anchors around their group and edge anchors inside it.
func findLayerLinks(frame []byte, targets map[shapeAnchor]int, connectionTargets map[string]edgeAnchor) []linkSpan {
	var matches []linkSpan
	var anchorStart, anchorEnd, anchorDepth int
	depth := 0
	var edge edgeAnchor
	edgeDepth := 0
	d := xml.NewDecoder(bytes.NewReader(frame))
	for {
		start := int(d.InputOffset())
		token, err := d.Token()
		if err == io.EOF {
			return matches
		}
		if err != nil {
			return nil
		}
		switch el := token.(type) {
		case xml.StartElement:
			isSVG := el.Name.Space == "" || el.Name.Space == "http://www.w3.org/2000/svg"
			switch {
			case isSVG && el.Name.Local == "a" && anchorDepth == 0:
				anchorStart, anchorEnd, anchorDepth = start, int(d.InputOffset()), depth+1
				if edgeDepth != 0 {
					// The SVG renderer wraps the connection label in an anchor
					// inside its edge group (the inverse of a shape anchor).
					if string(frame[anchorStart:anchorEnd]) == edge.open {
						matches = append(matches, linkSpan{anchorStart, anchorEnd, edge.route})
						if err := d.Skip(); err != nil {
							return nil
						}
						anchorDepth = 0
						continue
					}
				}
			case isSVG && el.Name.Local == "g" && anchorDepth > 0 && depth == anchorDepth:
				if anchorEnd > 0 {
					class, _, _ := strings.Cut(attrValue(el, "class"), " ")
					if route, ok := targets[shapeAnchor{string(frame[anchorStart:anchorEnd]), class}]; ok {
						matches = append(matches, linkSpan{anchorStart, anchorEnd, route})
					}
					anchorEnd = 0
				}
				if err := d.Skip(); err != nil {
					return nil
				}
				continue
			case isSVG && el.Name.Local == "g", isSVG && depth == 0 && el.Name.Local == "svg":
				// Keep the connection group across the motion label's opacity wrapper.
				class, _, _ := strings.Cut(attrValue(el, "class"), " ")
				if target, ok := connectionTargets[class]; ok {
					edge, edgeDepth = target, depth+1
				}
			default:
				if err := d.Skip(); err != nil {
					return nil
				}
				continue
			}
			depth++
		case xml.EndElement:
			if depth == edgeDepth {
				edgeDepth = 0
			}
			if depth == anchorDepth {
				anchorDepth = 0
			}
			depth--
		}
	}
}

// Only create click routes for anchors present in the rendered fragment.
// layerLinks emits sources in frame order, so each frame needs one lookup.
func bindLayerLinks(frames [][]byte, links []layerLink, hash string) ([][]byte, []layerLink) {
	var updated [][]byte
	for i := 0; i < len(links); {
		frame := links[i].from
		targets := make(map[shapeAnchor]int)
		var connectionTargets map[string]edgeAnchor
		for ; i < len(links) && links[i].from == frame; i++ {
			link := &links[i]
			class := base64.URLEncoding.EncodeToString([]byte(svg.EscapeText(link.shapeID)))
			open := svg.OpenElement("a", svg.HrefAttributes(link.href)...)
			if link.connection {
				if connectionTargets == nil {
					connectionTargets = make(map[string]edgeAnchor)
				}
				connectionTargets[class] = edgeAnchor{open, i}
			} else {
				targets[shapeAnchor{open, class}] = i
			}
		}
		spans := findLayerLinks(frames[frame], targets, connectionTargets)
		if len(spans) == 0 {
			continue
		}
		if updated == nil {
			updated = append([][]byte(nil), frames...)
		}
		var out bytes.Buffer
		pos := 0
		for _, span := range spans {
			link := &links[span.route]
			link.id = "d2-layer-link-" + hash + "-" + strconv.Itoa(span.route)
			out.Write(frames[frame][pos:span.start])
			out.WriteString(svg.OpenElement("a", svg.HrefAttributes("#"+link.id)...))
			pos = span.end
		}
		out.Write(frames[frame][pos:])
		updated[frame] = out.Bytes()
	}
	if updated == nil {
		return frames, nil
	}
	bound := links[:0]
	for _, link := range links {
		if link.id != "" {
			bound = append(bound, link)
		}
	}
	return updated, bound
}

// Fragment targets select a layer. Its private sequence starts at the linked
// destination once the camera arrives. Clearing the fragment resumes the
// global tour where the visitor left it.
func writeLayerNavigation(buf *bytes.Buffer, hash string, links []layerLink, slots []layerSlot, frameSibling string, linkedMatte bool) {
	marker := "d2-layer-link-" + hash
	framePrefix := "#d2-frame-" + hash + "-"
	if linkedMatte {
		framePrefix = ".d2-frame-" + hash + "-"
	}
	allFrames := "." + marker + ":target~" + frameSibling + ".d2-frame-" + hash
	hide := "d2-hide-" + hash
	buf.WriteString(`<style type="text/css"><![CDATA[`)
	writeCSS(buf, allFrames, "{animation-play-state:paused!important;opacity:0!important;transform:none!important;clip-path:none!important;pointer-events:none!important;--d2-link-visibility:hidden!important}")
	// Override the local step clock while the two clicked boards are in
	// motion. The overrides stop at arrival and the local clock takes over.
	const visible = "opacity:1;pointer-events:inherit;--d2-link-visibility:initial"
	const hidden = "opacity:0;pointer-events:none;--d2-link-visibility:hidden"
	if slices.ContainsFunc(links, func(link layerLink) bool { return link.hasCamera() }) {
		writeCSS(buf, "@keyframes ", hide, "{from,to{", hidden, "}}")
	}

	for _, link := range links {
		id := link.id
		selected := "#" + id + ":target~" + frameSibling
		frameSelector := selected + framePrefix
		from := frameSelector + strconv.Itoa(link.from)
		to := frameSelector + strconv.Itoa(link.to)
		if !link.hasCamera() {
			if link.hasLayerSequence(slots) {
				slot := slots[link.to]
				group := selected + ".d2-layer-" + hash + "-" + strconv.Itoa(slot.id)
				writeCSS(buf, group, "{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}")
				writeCSS(buf, group, ">g{animation:var(--d2-slot) ", strconv.Itoa(-slot.startMS), "ms infinite;animation-play-state:var(--d2-step-play,running)}")
				continue
			}
			// Intra-layer links, single-frame zero-duration links and boards without
			// a drawable portal jump to the authored endpoint. Clearing the fragment
			// resumes playback.
			writeCSS(buf, to, "{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}")
			continue
		}
		// CSS keeps an animation's elapsed time when its name survives a
		// fragment change. Give each visit a fresh hold for its visible boards.
		hold := "d2-hold-" + id
		writeCSS(buf, "@keyframes ", hold, "{from,to{opacity:1;pointer-events:none;--d2-link-visibility:initial}}")
		group := selected + ".d2-layer-" + hash + "-" + strconv.Itoa(slots[link.to].id)
		duration := "var(--d2-click-time," + strconv.Itoa(link.duration) + "ms)"
		writeCSS(buf, from, ",", group, "{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}")
		// Source shows only while the click camera is running.
		writeCSS(buf, from, ">g{", hidden, ";animation:", hold, " ", duration, " step-end}")
		if slot := slots[link.to]; slot.count > 1 {
			writeCSS(buf, group, ">g{animation:var(--d2-slot) calc(", duration, " - ", strconv.Itoa(slot.startMS), "ms) infinite,var(--d2-intro,", hide, ") ", duration, " step-end;animation-play-state:var(--d2-step-play,running),running}")
			writeCSS(buf, to, ">g{--d2-intro:", hold, "}")
		} else {
			writeCSS(buf, to, ">g{", visible, ";animation:", hold, " ", duration, " step-end}")
		}
		for pos, camera := range link.cameras {
			frame := from
			if pos > 0 {
				frame = frameSelector + strconv.Itoa(link.legs[pos-1].to)
			}
			if pos > 0 && pos < len(link.legs) {
				// Paint this ancestor only during transit, without starting its step clock.
				writeCSS(buf, frame, "{opacity:1!important;--d2-link-visibility:initial!important}", frame, ">g{", hidden, ";animation:", hold, " ", duration, " step-end}")
			}
			fill := " both"
			if pos == len(link.cameras)-1 {
				// The destination arrives at its ordinary opacity and pose. Release the
				// transform so the browser renders settled artwork on its native pixel grid.
				fill = ""
			}
			writeCSS(buf, frame, ">g>g{animation:", camera, " ", duration, " linear", fill, "}")
		}
	}
	writeCSS(buf, "@media(prefers-reduced-motion:reduce){", allFrames, "{--d2-click-time:0s;--d2-step-play:paused}}")
	buf.WriteString(`]]></style>`)
}

func writeLayerTargets(buf *bytes.Buffer, hash string, links []layerLink) {
	marker := "d2-layer-link-" + hash
	for _, link := range links {
		writeCSS(buf, `<g id="`, link.id, `" class="`, marker, `"/>`)
	}
}

// Append CSS literals and selectors directly to the output in order.
func writeCSS(buf *bytes.Buffer, parts ...string) {
	for _, part := range parts {
		buf.WriteString(part)
	}
}
