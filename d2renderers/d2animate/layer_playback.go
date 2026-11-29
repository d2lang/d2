package d2animate

import (
	"bytes"
	"fmt"
	"image"
	"slices"
	"strconv"

	"github.com/d2lang/d2/d2target"
)

type frameLeg struct {
	from, to int
	zoom     LayerZoom
}

type framePullback struct {
	portals []image.Rectangle
	knots   []float64
}

func isFramePullback(legs []frameLeg) bool {
	if len(legs) < 2 {
		return false
	}
	for _, leg := range legs {
		if leg.zoom.Inward {
			return false
		}
	}
	return true
}

func newFramePullback(legs []frameLeg, offsets []image.Point) *framePullback {
	if !isFramePullback(legs) {
		return nil
	}
	p := &framePullback{portals: make([]image.Rectangle, len(legs)), knots: make([]float64, len(legs)+1)}
	p.knots[len(legs)] = 1
	for i, leg := range legs {
		p.portals[i] = placedZoom(leg.zoom, offsets, leg.from, leg.to).Portal()
		if i == 0 {
			continue
		}
		// Find the exact waypoint on the eased route clock. Sampling at each
		// boundary keeps even deep routes registered between camera tracks.
		lo, hi := p.knots[i-1], 1.0
		for range 40 {
			mid := (lo + hi) / 2
			leg, _ := PullbackPosition(len(legs), mid)
			if leg < i {
				lo = mid
			} else {
				hi = mid
			}
		}
		p.knots[i] = (lo + hi) / 2
	}
	return p
}

func (p *framePullback) portal(i int) image.Rectangle {
	if i < 0 || i >= len(p.portals) {
		return image.Rectangle{}
	}
	return p.portals[i]
}

func (p *framePullback) writeSamples(buf *bytes.Buffer, viewport image.Rectangle, position int, start, duration, total float64, playback bool) {
	// Each board is painted during its arrival and departure. Eight samples
	// per leg bound the CSS size without sampling boards outside those legs.
	const intervals = 8
	for leg := max(0, position-1); leg <= min(position, len(p.portals)-1); leg++ {
		first, last := p.knots[leg], p.knots[leg+1]
		for i := 0; i <= intervals; i++ {
			if position == leg && leg > 0 && i == 0 {
				continue // Its arrival already wrote the common waypoint pose.
			}
			progress := first + (last-first)*float64(i)/intervals
			local := float64(i) / intervals
			if i > 0 && i < intervals {
				_, local = PullbackPosition(len(p.portals), progress)
			}
			parent, child := PullbackPoses(viewport, p.portal(leg-1), p.portal(leg), p.portal(leg+1), local)
			pose := parent
			if position == leg {
				pose = child
			}
			at := percentage(100*(start+duration*progress)/total, 9)
			scale := poseNumber(pose.Scale)
			fmt.Fprintf(buf, "%s{transform:matrix(%s,0,0,%s,%s,%s);opacity:%s;filter:", at, scale, scale, poseNumber(pose.DX), poseNumber(pose.DY), poseNumber(pose.Opacity))
			if pose.Blur > 0 {
				// CSS applies the filter in the transformed group's coordinates.
				fmt.Fprintf(buf, "blur(%spx)", poseNumber(pose.Blur/pose.Scale))
			} else {
				buf.WriteString("none")
			}
			if i < intervals || position == leg+1 && position < len(p.portals) {
				buf.WriteString(";animation-timing-function:linear")
			}
			if playback {
				switch {
				case pose.Opacity == 0:
					buf.WriteString(";pointer-events:none;--d2-link-visibility:hidden")
				case position == 0 || position == len(p.portals):
					buf.WriteString(";pointer-events:inherit;--d2-link-visibility:initial")
				default:
					buf.WriteString(";pointer-events:none;--d2-link-visibility:initial")
				}
			} else if pose.Opacity == 0 {
				buf.WriteString(";visibility:hidden")
			} else {
				buf.WriteString(";visibility:inherit")
			}
			buf.WriteByte('}')
		}
	}
}

// A caller can export a subset or use a tween sample as the click origin.
// Only intermediate waypoints must be looked up among exact rendered frames.
func indexRoute(route []LayerLeg, exact map[*d2target.Diagram]int, from, to int) []frameLeg {
	if len(route) == 0 {
		return nil
	}
	legs := make([]frameLeg, 0, len(route))
	for i, leg := range route {
		next := to
		if i < len(route)-1 {
			var ok bool
			next, ok = exact[leg.To]
			if !ok {
				return nil
			}
		}
		legs = append(legs, frameLeg{from, next, leg.Zoom})
		from = next
	}
	return legs
}

// Key by the outgoing frame, including the wrap to the first frame. A step's
// own tween already animates its entrance and keeps its original clock.
func playbackZooms(nav *LayerNavigation, frames []Frame) map[int][]frameLeg {
	exact := make(map[*d2target.Diagram]int)
	for i, frame := range frames {
		if !frame.TweenSample {
			exact[frame.Diagram] = i
		}
	}
	routes := make(map[int][]frameLeg)
	for i, from := range frames {
		j := (i + 1) % len(frames)
		to := frames[j]
		if from.TweenSample || to.TweenSample || len(to.Diagram.TweenFrames) > 0 {
			continue
		}
		route := nav.Route(from.Diagram, to.Diagram)
		if legs := indexRoute(route, exact, i, j); len(legs) > 0 {
			routes[i] = legs
		}
	}
	return routes
}

func writePlaybackZooms(buf *bytes.Buffer, hash string, durations []int, totalMS, zoomMS int, viewport image.Rectangle, offsets []image.Point, routes map[int][]frameLeg) {
	// Collect each board's visits in playback order. A board can appear in
	// its authored slot and briefly between branches elsewhere in the tour.
	type event struct {
		at, duration float64
		zoom         LayerZoom
		pullback     *framePullback
		position     int
		parent       bool
		visible      bool
	}
	events := make(map[int][]event)
	for _, legs := range routes {
		for _, leg := range legs {
			events[leg.from], events[leg.to] = nil, nil
		}
	}
	start := 0
	for i, duration := range durations {
		if _, ok := events[i]; ok {
			events[i] = append(events[i], event{at: float64(start), visible: true})
		}
		end := start + duration
		legs := routes[i]
		timing := NewLayerRouteTiming(len(legs), zoomMS)
		travelStart := float64(end - timing.DurationMS())
		if pullback := newFramePullback(legs, offsets); pullback != nil {
			duration := float64(timing.DurationMS())
			events[i] = append(events[i], event{at: travelStart, duration: duration, pullback: pullback})
			for j, leg := range legs {
				events[leg.to] = append(events[leg.to], event{at: travelStart, duration: duration, pullback: pullback, position: j + 1})
			}
		} else {
			for j, leg := range legs {
				legStart, length := timing.Leg(j)
				at := travelStart + legStart
				zoom := placedZoom(leg.zoom, offsets, leg.from, leg.to)
				events[leg.from] = append(events[leg.from], event{at: at, duration: length, zoom: zoom, parent: zoom.Inward})
				events[leg.to] = append(events[leg.to], event{at: at, duration: length, zoom: zoom, parent: !zoom.Inward})
			}
		}
		if _, ok := events[i]; ok && len(legs) == 0 && end < totalMS {
			events[i] = append(events[i], event{at: float64(end)})
		}
		start = end
	}

	// The ordinary step-end keyframes remain in effect for reduced motion.
	buf.WriteString("@media (prefers-reduced-motion:no-preference){")
	const hidden = "{opacity:0;pointer-events:none;--d2-link-visibility:hidden}"
	const visible = "{opacity:1;transform:none;pointer-events:inherit;--d2-link-visibility:initial}"
	lastVisible := len(durations) - 1
	if len(routes[lastVisible]) > 0 {
		lastVisible = 0
	}
	for i := range durations {
		track, ok := events[i]
		if !ok {
			continue
		}
		hiddenState, visibleState := hidden, visible
		hasPullback := slices.ContainsFunc(track, func(e event) bool { return e.pullback != nil })
		if hasPullback {
			hiddenState = hidden[:len(hidden)-1] + ";filter:none}"
			visibleState = visible[:len(visible)-1] + ";filter:none}"
		}
		fmt.Fprintf(buf, "@keyframes d2Transition-%s-%d{0%%%s", hash, i, hiddenState)
		for _, e := range track {
			if e.pullback != nil {
				e.pullback.writeSamples(buf, viewport, e.position, e.at, e.duration, float64(totalMS), true)
				continue
			}
			if e.zoom.Focus != nil {
				writeZoomSamples(buf, e.zoom, viewport, e.parent, e.at, e.duration, float64(totalMS), true, hasPullback)
				continue
			}
			state := hiddenState
			if e.visible {
				state = visibleState
			}
			buf.WriteString(percentage(100*e.at/float64(totalMS), 9) + state)
		}
		// Explicit endpoints prevent CSS from interpolating the last hidden
		// board back to its unanimated (visible) style as the clock wraps.
		ending := hiddenState
		if i == lastVisible {
			ending = visibleState
		}
		buf.WriteString("100%" + ending + "}")
	}
	buf.WriteString("}")
	// Firefox refreshes media-dependent keyframes on a live preference change
	// when a timing property changes too. jump-end is equivalent to end and
	// keeps every board on the same clock, including ordinary steps.
	fmt.Fprintf(buf, "@media (prefers-reduced-motion:reduce){.d2-frame-%s{animation-timing-function:steps(1,jump-end)!important}}", hash)
}

func writeZoomSamples(buf *bytes.Buffer, zoom LayerZoom, viewport image.Rectangle, parent bool, start, duration, total float64, playback, clearFilter bool) {
	// The camera moves along a line within each phase: the parent pans, then
	// the two boards scale and crossfade. Let the browser interpolate just
	// these three transforms rather than writing a copy per display frame.
	split := layerPanPhase
	firstEase, lastEase := "cubic-bezier(.333333,.666667,.666667,1)", layerInExpo
	if !zoom.Inward {
		split = 1 - layerPanPhase
		firstEase, lastEase = layerOutExpo, "cubic-bezier(.333333,0,.666667,.333333)"
		if !parent {
			split = layerShrinkPhase
		}
	}
	poseAt := func(t float64) LayerPose {
		p, c := zoom.Poses(viewport, t)
		if parent {
			return p
		}
		return c
	}
	at := func(t float64) string {
		return percentage(100*(start+duration*t)/total, 9)
	}

	for _, k := range []struct {
		t    float64
		ease string
	}{{0, firstEase}, {split, lastEase}, {1, ""}} {
		p := poseAt(k.t)
		scale := poseNumber(p.Scale)
		fmt.Fprintf(buf, "%s{transform:matrix(%s,0,0,%s,%s,%s);opacity:%s", at(k.t), scale, scale, poseNumber(p.DX), poseNumber(p.DY), poseNumber(p.Opacity))
		if clearFilter {
			buf.WriteString(";filter:none")
		}
		if k.ease != "" {
			buf.WriteString(";animation-timing-function:" + k.ease)
		}
		buf.WriteString("}")
	}

	// Link visibility also controls the linked shape's paint. Switch the
	// discrete interaction properties independently from the opacity curve.
	const steps = 30
	previous := false
	for i := 0; i <= steps; i++ {
		t := float64(i) / steps
		visible := poseAt(t).Opacity > 0
		next := i < steps && poseAt(float64(i+1)/steps).Opacity > 0
		if i == 0 || i == steps || visible != previous || visible != next {
			buf.WriteString(at(t))
			if playback {
				if visible {
					buf.WriteString("{pointer-events:inherit;--d2-link-visibility:initial}")
				} else {
					buf.WriteString("{pointer-events:none;--d2-link-visibility:hidden}")
				}
			} else if visible {
				// The local step clock may hide this board after arrival.
				buf.WriteString("{visibility:inherit}")
			} else {
				buf.WriteString("{visibility:hidden}")
			}
		}
		previous = visible
	}
}

func poseNumber(n float64) string {
	return strconv.FormatFloat(n, 'g', 8, 64)
}

var layerInExpo = layerExpoEasing(true)
var layerOutExpo = layerExpoEasing(false)

func layerExpoEasing(inward bool) string {
	// CSS linear() accepts evenly spaced stops. These are the same Expo
	// samples used by the GIF at its nominal 30fps for the 600ms zoom phase.
	var curve bytes.Buffer
	curve.WriteString("linear(")
	const stops = 18
	for i := 0; i <= stops; i++ {
		t := float64(i) / stops
		v := studioExpo(t)
		if !inward {
			v = 1 - studioExpo(1-t)
		}
		if i != 0 {
			curve.WriteByte(',')
		}
		curve.WriteString(strconv.FormatFloat(v, 'g', 5, 64))
	}
	curve.WriteByte(')')
	return curve.String()
}
