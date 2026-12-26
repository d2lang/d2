package d2animate

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"image"
	stdcolor "image/color"
	"math"
	"strings"

	"github.com/d2lang/d2/internal/d2renderers/svgtheme"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/color"
)

// ProgressHeight is the maximum playback progress line height in output pixels.
const ProgressHeight = 6

// ProgressGap is the clear space between the artwork canvas and the line, in output pixels.
const ProgressGap = 8

// ProgressLineHeight is 1% of the shorter canvas side, rounded to whole pixels.
func ProgressLineHeight(width, height int) int {
	if width <= 0 || height <= 0 {
		return 0
	}
	return min(height, ProgressHeight, max(2, int(math.Round(float64(min(width, height))/100))))
}

func progressTheme(id *int64, overrides *d2target.ThemeOverrides) d2themes.Theme {
	theme := d2themescatalog.NeutralDefault
	if id != nil {
		if t := d2themescatalog.Find(*id); t.Name != "" {
			theme = t
		}
	}
	theme.ApplyOverrides(overrides)
	return theme
}

// A transparent SVG can be embedded over any page. Use the current theme's
// canvas as its reference, or white if the canvas itself has no opaque paint.
func progressCanvas(theme d2themes.Theme) stdcolor.RGBA {
	c, ok := color.ParseRGBA(theme.Colors.Neutrals.N7)
	if !ok || c.A != 255 {
		return stdcolor.RGBA{255, 255, 255, 255}
	}
	return stdcolor.RGBA(c)
}

func hexColor(c stdcolor.RGBA) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

func progressInk(theme d2themes.Theme, fill string, bg stdcolor.RGBA) string {
	if c, ok := color.ParseRGBA(d2themes.ResolveThemeColor(theme, fill)); ok {
		mix := func(c, b uint8, a uint32) uint8 {
			return uint8((uint32(c)*a + uint32(b)*(255-a) + 127) / 255)
		}
		a := uint32(c.A)
		bg.R, bg.G, bg.B = mix(c.R, bg.R, a), mix(c.G, bg.G, a), mix(c.B, bg.B, a)
	}
	return hexColor(color.InverseContrast(bg))
}

// ProgressColor returns the contrast-checked inverse of the theme's canvas.
func ProgressColor(themeID *int64, overrides *d2target.ThemeOverrides) string {
	return hexColor(color.InverseContrast(progressCanvas(progressTheme(themeID, overrides))))
}

// ResolveProgressColor selects explicit paint or the theme canvas's automatic ink.
func ResolveProgressColor(themeID *int64, overrides *d2target.ThemeOverrides, explicit string) (string, error) {
	if explicit == "" {
		return ProgressColor(themeID, overrides), nil
	}
	if err := d2target.ValidateAnimateProgressColor(explicit); err != nil {
		return "", err
	}
	return explicit, nil
}

// Step and tween frames already hold a solid footer until their next boundary.
// Animate just its fill on the existing progress clock, coalescing equal holds.
func stepInk(css *bytes.Buffer, totalMS int, frames []Frame, background string, light d2themes.Theme, dark *d2themes.Theme, links []layerLink) string {
	track := func(theme d2themes.Theme) []byte {
		var stops bytes.Buffer
		start, previous, lastFill := 0, "", ""
		canvas := progressCanvas(theme)
		for i, f := range frames {
			at := start
			start += f.DurationMS
			fill := f.Diagram.CanvasFill(background)
			if i > 0 && fill == lastFill {
				continue
			}
			lastFill = fill
			ink := progressInk(theme, footerFill(fill), canvas)
			if ink != previous {
				fmt.Fprintf(&stops, "%s{fill:%s}", f.start.percentage(at, totalMS), ink)
				previous = ink
			}
		}
		return stops.Bytes()
	}
	day := track(light)
	var night []byte
	if dark != nil {
		night = track(*dark)
	}
	// Render options can differ across inline exports of the same source.
	h := fnv.New32a()
	h.Write(day)
	h.Write(night)
	name := fmt.Sprintf("d2Ink-%x", h.Sum32())
	fmt.Fprintf(css, "@keyframes %s{%s}", name, day)
	if len(night) > 0 && !bytes.Equal(day, night) {
		fmt.Fprintf(css, "@media screen and (prefers-color-scheme:dark){@keyframes %s{%s}}", name, night)
	}
	for _, link := range links {
		// A link with no camera jumps directly to its board. The global
		// progress width stays paused while that board supplies the ink.
		fill := footerFill(frames[link.to].Diagram.Root.Fill)
		ink := progressInk(light, fill, progressCanvas(light))
		selector := "#" + link.id + ":target~g>." + name
		fmt.Fprintf(css, "%s{fill:%s!important}", selector, ink)
		if dark != nil {
			other := progressInk(*dark, fill, progressCanvas(*dark))
			if ink != other {
				fmt.Fprintf(css, "@media screen and (prefers-color-scheme:dark){%s{fill:%s!important}}", selector, other)
			}
		}
	}
	return name
}

// Each authored board owns its incoming tween and hold. A boundary follows
// the previous board's final, non-tween frame. WrapTimed has one board per SVG.
func progressSegments(hash string, footer image.Rectangle, totalMS int, durations []int, frames []Frame) (definition, clip string) {
	lineHeight := footer.Dy() - ProgressGap
	var path strings.Builder
	last := 0
	segment := func(end int) {
		// Only the left/right edges are cuts. Keep the clip's horizontal
		// edges outside the paint so fractional display scales antialias the
		// line just once.
		fmt.Fprintf(&path, "M%d %dh%dv%dH%dz", last, footer.Min.Y, end-last, footer.Dy()+ProgressGap, last)
	}
	elapsed := 0
	for i, ms := range durations[:len(durations)-1] {
		elapsed += ms
		if len(frames) > 0 && frames[i].TweenSample {
			continue
		}
		center := ProgressTickX(int64(elapsed), int64(totalMS), footer.Dx())
		left, right, ok := ProgressBoardGap(center, footer.Dx(), lineHeight, last)
		if ok {
			segment(left)
			last = right
		}
	}
	if last == 0 {
		return "", ""
	}
	segment(footer.Dx())
	// Different widths and timing overrides of the same inline diagram can
	// have different gaps. Share the clip only when its geometry matches.
	h := fnv.New32a()
	h.Write([]byte(path.String()))
	id := fmt.Sprintf("d2-segments-%s-%x", hash, h.Sum32())
	return `<defs><clipPath id="` + id + `"><path d="` + path.String() + `"/></clipPath></defs>`, ` clip-path="url(#` + id + `)"`
}

// Keep the full-width track fixed and transform only the elapsed rect. The
// parent clips both to the same board segments after the width transform.
func svgProgress(buf *bytes.Buffer, hash string, footer image.Rectangle, totalMS int, light, dark, inkClock, explicit string, links bool) (track, played string) {
	line := ".d2-progress-" + hash
	fmt.Fprintf(buf, "@keyframes d2Progress-%s{from{transform:scaleX(0)}to{transform:scaleX(1)}}%s{transform-box:fill-box;transform-origin:left}", hash, line)
	paint := "fill:" + light + ";"
	if dark != "" && light != dark {
		// Themes on independent inline renders of the same diagram can differ.
		paint = "--d2-progress-light:" + light + ";--d2-progress-dark:" + dark + ";"
		fmt.Fprintf(buf, "%s{fill:var(--d2-progress-light)}@media screen and (prefers-color-scheme:dark){%s{fill:var(--d2-progress-dark)}}", line, line)
	}
	if links {
		fmt.Fprintf(buf, ".d2-layer-link-%s:target~g>%s{animation-play-state:paused!important}", hash, line)
	}
	fmt.Fprintf(buf, "@media(prefers-reduced-motion:reduce){%s{visibility:hidden;animation:none!important}}", line)
	class := "d2-progress-" + hash
	var inkAnimation string
	if inkClock != "" {
		inkAnimation = fmt.Sprintf("%s %dms steps(1,end) infinite", inkClock, totalMS)
		if links {
			class += " " + inkClock
		}
	}
	trackPaint := paint
	if inkAnimation != "" {
		trackPaint += "animation:" + inkAnimation
	}
	y, height := footer.Min.Y+ProgressGap, footer.Dy()-ProgressGap
	track = fmt.Sprintf(`<path class="%s" d="M0 %dh%dv%dH0z" opacity="%g" aria-hidden="true" pointer-events="none" style="%s"/>`, class, y, footer.Dx(), height, ProgressTrackOpacity, trackPaint)
	clock := fmt.Sprintf("animation:d2Progress-%s %dms linear infinite", hash, totalMS)
	if explicit != "" {
		class, paint = "d2-progress-"+hash, "fill:"+explicit+";"
	} else if inkAnimation != "" {
		clock += "," + inkAnimation
	}
	played = fmt.Sprintf(`<rect class="%s" x="0" y="%d" width="%d" height="%d" transform="scale(0 1)" pointer-events="none" aria-hidden="true" style="%s%s"/>`, class, y, footer.Dx(), height, paint, clock)
	return track, played
}

// Gradients have no single footer color; the gap uses the theme canvas.
func footerFill(fill string) string {
	if fill == "" || fill == "none" || strings.EqualFold(fill, "transparent") {
		return ""
	}
	if !color.IsThemeColor(fill) {
		if _, ok := color.ParseRGBA(fill); !ok {
			return d2target.BG_COLOR
		}
	}
	return fill
}

// linkedSlotInkVaries reports whether any clicked multi-step layer sequence
// changes progress ink color across its own steps (so a single static target
// fill override in stepInk cannot maintain contrast across every step).
func linkedSlotInkVaries(frames []Frame, links []layerLink, slots []layerSlot, background string, light d2themes.Theme, dark *d2themes.Theme) bool {
	if len(slots) == 0 {
		return false
	}
	active := make(map[int]bool)
	for _, link := range links {
		if link.hasLayerSequence(slots) {
			active[slots[link.to].id] = true
		}
	}
	if len(active) == 0 {
		return false
	}
	varies := func(theme d2themes.Theme) bool {
		canvas := progressCanvas(theme)
		seen := make(map[int]string, len(active))
		for i, f := range frames {
			id := slots[i].id
			if !active[id] {
				continue
			}
			ink := progressInk(theme, footerFill(f.Diagram.CanvasFill(background)), canvas)
			if prev, ok := seen[id]; ok && prev != ink {
				return true
			}
			seen[id] = ink
		}
		return false
	}
	return varies(light) || (dark != nil && varies(*dark))
}

func svgFooter(css *bytes.Buffer, hash string, footer image.Rectangle, totalMS int, durations []int, opts d2svg.RenderOpts, root *d2target.Diagram, frames []Frame, links []layerLink, slots []layerSlot, camera, pullback bool) (string, bool, error) {
	explicit := opts.AnimateProgressColor
	if err := d2target.ValidateAnimateProgressColor(explicit); err != nil {
		return "", false, err
	}
	background := root.Config.ResolveBackground(opts.Background)
	fill := root.CanvasFill(background)
	if len(frames) > 0 {
		fill = frames[0].Diagram.CanvasFill(background)
	}
	uniform := true
	for _, frame := range frames {
		if frame.Diagram.CanvasFill(background) != fill {
			uniform = false
			break
		}
	}
	fill = footerFill(fill)
	light := progressTheme(opts.ThemeID, opts.ThemeOverrides)
	var single *d2themes.Theme
	var dark d2themes.Theme
	var night *d2themes.Theme
	if opts.DarkThemeID == nil {
		single = &light
	} else {
		dark = progressTheme(opts.DarkThemeID, opts.DarkThemeOverrides)
		night = &dark
	}
	filtered := !uniform && (camera || linkedSlotInkVaries(frames, links, slots, background, light, night))
	lightInk, darkInk, clock := "white", "", ""
	if !filtered {
		lightInk = progressInk(light, fill, progressCanvas(light))
		if night != nil {
			darkInk = progressInk(*night, fill, progressCanvas(*night))
		}
		if !uniform {
			clock = stepInk(css, totalMS, frames, background, light, night, links)
		}
	}
	segments, clip := progressSegments(hash, footer, totalMS, durations, frames)
	track, played := svgProgress(css, hash, footer, totalMS, lightInk, darkInk, clock, explicit, len(links) > 0)
	strip := func(content string) string { return "<g" + clip + ">" + content + "</g>" }
	matte := svgtheme.NewThemableElement("rect", single)
	matte.X, matte.Y = 0, float64(footer.Min.Y)
	matte.Width, matte.Height = float64(footer.Dx()), float64(footer.Dy())
	paint := func(fill string) string {
		if fill == "" {
			return ""
		}
		matte.Fill = fill
		return matte.Render()
	}
	var body bytes.Buffer
	linkedMatte := !uniform && len(links) > 0
	if uniform {
		body.WriteString(paint(fill))
	} else {
		if pullback {
			// Follow camera opacity without blurring the matte sampled by the
			// progress contrast filter.
			fmt.Fprintf(css, ".d2-footer-%[1]s .d2-frame-%[1]s,.d2-footer-%[1]s .d2-frame-%[1]s>g>g,.d2-footer-%[1]s [class^=d2-matte-]{filter:none!important}", hash)
		}
		if linkedMatte {
			fmt.Fprintf(css, ".d2-footer-%s g{transform:none!important;pointer-events:none!important}", hash)
		}
		for i, frame := range frames {
			if linkedMatte {
				if rect := paint(footerFill(frame.Diagram.CanvasFill(background))); rect != "" {
					writeLayerFrame(&body, hash, i, totalMS, slots, false, true)
					body.WriteString(rect)
					body.WriteString("</g></g></g>")
				}
			} else {
				matte.ClassName = fmt.Sprintf("d2-matte-%d", i)
				matte.Style = fmt.Sprintf("transform:none!important;animation:d2Transition-%s-%d %dms steps(1,end) infinite", hash, i, totalMS)
				body.WriteString(paint(footerFill(frame.Diagram.CanvasFill(background))))
			}
		}
	}
	group := `<g class="` + hash + ` d2-footer-` + hash
	matteGroup := group + `" aria-hidden="true" pointer-events="none">` + body.String() + "</g>"
	if filtered {
		canvas := hexColor(progressCanvas(light))
		night := canvas
		if single == nil {
			night = hexColor(progressCanvas(dark))
		}
		// Include the filter's user-space geometry and reference colors so two
		// inline exports of the same diagram can choose independent settings.
		id := fmt.Sprintf("d2-ink-%s-%d-%d-%d-%s%s", hash, footer.Dx(), footer.Min.Y, footer.Dy(), canvas[1:], night[1:])
		if night != canvas {
			fmt.Fprintf(css, "@media screen and (prefers-color-scheme:dark){#%s>feFlood{flood-color:%s}}", id, night)
		}
		// Keep the sample band separated from the width mask. If they touch,
		// antialiasing at fractional scales adds the sample's edge to
		// SourceAlpha, painting a full-width hairline ahead of the clock.
		maskY := footer.Min.Y + ProgressGap
		sampleY := footer.Min.Y - ProgressGap
		filter := fmt.Sprintf(progressFilter, id, sampleY, footer.Dx(), footer.Max.Y-sampleY, maskY-sampleY-1, canvas, maskY, footer.Max.Y-maskY)
		// Keep the ordinary matte outside the filter. WebKit can cull a
		// zero-width marker's filtered group at a navigation boundary.
		fmt.Fprintf(css, ".%[1]s rect:not([aria-hidden]){y:%[2]dpx;height:%[3]dpx}@media(prefers-reduced-motion:reduce){.%[1]s{display:none}}", id, sampleY, ProgressGap)
		// Apply the segment clip after the inverse filter to leave the actual
		// matte (including a transparent host) visible inside every gap.
		var custom string
		if explicit == "" {
			track += played
		} else {
			custom = strip(played)
		}
		return matteGroup + segments + filter + group + " " + id + `" aria-hidden="true" pointer-events="none" filter="url(#` + id + `)"` + clip + ">" + body.String() + track + "</g>" + custom, linkedMatte, nil
	}
	if body.Len() == 0 {
		matteGroup = ""
	}
	return matteGroup + segments + strip(track+played), linkedMatte, nil
}

// Use the composed matte as the input to the ink calculation. Work is restricted
// to the footer and one sample band; the last rows hold only the track and elapsed masks.
// Blend the matte with the reference canvas in sRGB before computing its ink.
const progressFilter = `<defs><filter id="%[1]s" filterUnits="userSpaceOnUse" color-interpolation-filters="sRGB" x="0" y="%[2]d" width="%[3]d" height="%[4]d">` +
	`<feOffset in="SourceGraphic" dy="%[5]d" result="matte"/><feFlood flood-color="%[6]s"/><feComposite in="matte" operator="over" result="bg"/>` +
	`<feComponentTransfer in="bg" result="inv"><feFuncR type="linear" slope="-1" intercept="1"/><feFuncG type="linear" slope="-1" intercept="1"/><feFuncB type="linear" slope="-1" intercept="1"/></feComponentTransfer>` +
	// Use a 3.1:1 guard on the composited strip: browsers can quantize
	// linear-RGB channels to 8 bits during a fade. This margin protects
	// 3:1 output contrast. L-3.1I or I-3.1L must be >= .105. Scaling by
	// 255 and thresholding alpha keeps the decision binary.
	`<feColorMatrix in="bg" type="luminanceToAlpha" color-interpolation-filters="linearRGB" result="L"/>` +
	`<feColorMatrix in="inv" type="luminanceToAlpha" color-interpolation-filters="linearRGB" result="I"/>` +
	`<feComposite in="L" in2="I" operator="arithmetic" k2="255" k3="-790.5" k4="-26.775" result="a"/>` +
	`<feComposite in="I" in2="L" operator="arithmetic" k2="255" k3="-790.5" k4="-26.775"/><feComposite in2="a" operator="over"/>` +
	`<feComponentTransfer><feFuncA type="discrete" tableValues="0 1"/></feComponentTransfer><feComposite in="inv" operator="in" result="good"/>` +
	// When the inverse fails, use white below sqrt(.05*1.05)-.05 (~.17913)
	// and black above it. The discrete transfer thresholds alpha at .5.
	`<feComponentTransfer in="L"><feFuncA type="linear" slope="-1" intercept=".67913"/></feComponentTransfer>` +
	`<feComponentTransfer><feFuncA type="discrete" tableValues="0 1"/></feComponentTransfer>` +
	`<feColorMatrix values="0 0 0 1 0 0 0 0 1 0 0 0 0 1 0 0 0 0 0 1"/><feComposite in="good" operator="over"/>` +
	`<feComposite in2="SourceAlpha" operator="in" y="%[7]d" height="%[8]d"/></filter></defs>`
