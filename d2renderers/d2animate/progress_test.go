package d2animate

import (
	"encoding/xml"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
)

func TestSVGProgressFollowsPlayback(t *testing.T) {
	root := d2target.NewDiagram()
	off := false
	svgs := [][]byte{[]byte(`<g viewBox="0 0 20 20"></g>`)}
	for _, wrap := range []func() ([]byte, error){
		func() ([]byte, error) { return Wrap(root, svgs, d2svg.RenderOpts{}, 160) },
		func() ([]byte, error) { return WrapTimed(root, svgs, d2svg.RenderOpts{}, []int{160}) },
		func() ([]byte, error) {
			return WrapTimeline(root, nil, []Frame{{Diagram: root, DurationMS: 160}}, svgs, d2svg.RenderOpts{}, 0)
		},
	} {
		for _, enabled := range []bool{true, false} {
			root.Config = nil
			if !enabled {
				root.Config = &d2target.Config{AnimateProgress: &off}
			}
			out, err := wrap()
			if err != nil || strings.Contains(string(out), `class="d2-progress-`) != enabled {
				t.Fatalf("timed SVG expected progress %t, error %v", enabled, err)
			}
		}
	}
	root.Config = nil
	out, err := WrapTimed(root, nil, d2svg.RenderOpts{}, nil)
	if err != nil || strings.Contains(string(out), "d2-progress-") {
		t.Fatalf("empty playback unexpectedly drew a progress line, error %v", err)
	}
}

func TestSVGProgressClock(t *testing.T) {
	root := d2target.NewDiagram()
	on, off := true, false
	root.Config = &d2target.Config{AnimateProgress: &on}
	frames := [][]byte{[]byte(`<g viewBox="-14 -6 60 24"></g>`), []byte(`<g></g>`)}
	lightAccent, darkAccent := "#123456", "#abcdef"
	opts := d2svg.RenderOpts{
		Pad: new(int64), DarkThemeID: &d2themescatalog.DarkMauve.ID,
		ThemeOverrides: &d2target.ThemeOverrides{N7: &lightAccent}, DarkThemeOverrides: &d2target.ThemeOverrides{N7: &darkAccent},
	}
	wrap := func() string {
		t.Helper()
		out, err := WrapTimed(root, frames, opts, []int{250, 750})
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	hash, _ := root.HashID(nil)
	line := ".d2-progress-" + hash
	active := wrap()
	for _, want := range []string{
		"@keyframes d2Progress-" + hash + "{from{transform:scaleX(0)}to{transform:scaleX(1)}}",
		line + "{fill:var(--d2-progress-light)}", "@media screen and (prefers-color-scheme:dark){" + line + "{fill:var(--d2-progress-dark)}}",
		`style="--d2-progress-light:#edcba9;--d2-progress-dark:#543210;`,
		"@media(prefers-reduced-motion:reduce){" + line + "{visibility:hidden;animation:none!important}}",
		`x="0" y="32" width="60" height="2" transform="scale(0 1)" pointer-events="none" aria-hidden="true"`,
		`<path class="d2-progress-` + hash + `" d="M0 32h60v2H0z" opacity="0.24" aria-hidden="true" pointer-events="none" style="--d2-progress-light:#edcba9;--d2-progress-dark:#543210;"`,
		"1000ms linear infinite",
	} {
		if !strings.Contains(active, want) {
			t.Errorf("missing progress rule or geometry %q", want)
		}
	}
	if strings.Count(active, `<rect class="d2-progress-`) != 1 {
		t.Fatal("the tour should have one shared progress line")
	}
	// A second inline rendering of this diagram has the same selector. Its
	// single-theme paint must survive the first rendering's dark media rule.
	opts.DarkThemeID = nil
	if !strings.Contains(wrap(), `style="fill:#edcba9;animation:d2Progress-`) {
		t.Fatal("single-theme line is missing its own fill")
	}
	opts.AnimateProgress = &off
	if strings.Contains(wrap(), "d2Progress-") {
		t.Fatal("explicit false did not disable the source's progress line")
	}
}

func TestSVGProgressBoardGaps(t *testing.T) {
	root := d2target.NewDiagram()
	opts := d2svg.RenderOpts{Pad: new(int64), AnimateProgressColor: "purple"}
	for _, tc := range []struct {
		name      string
		width     int
		durations []int
		samples   []bool // nil exercises the public wrapper without board metadata
		want      string
	}{
		{"unequal board holds", 100, []int{100, 500, 400}, nil, "M0 50h8v18H0zM12 50h46v18H12zM62 50h38v18H62z"},
		{"board owns incoming tween", 100, []int{100, 50, 50, 400, 400}, []bool{false, true, true, false, false}, "M0 50h8v18H0zM12 50h46v18H12zM62 50h38v18H62z"},
		{"single board with tween", 100, []int{200, 300, 500}, []bool{true, true, false}, ""},
		{"single board", 100, []int{100}, nil, ""},
		{"no interior pixel", 1, []int{100, 100}, nil, ""},
		{"tiny dense tour retains a continuous track", 10, []int{1, 1, 198, 550, 249, 1}, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var frames []Frame
			var svgs [][]byte
			for i, ms := range tc.durations {
				svgs = append(svgs, fmt.Appendf(nil, `<g viewBox="0 0 %d 50"></g>`, tc.width))
				if tc.samples != nil {
					frames = append(frames, Frame{Diagram: root, DurationMS: ms, TweenSample: tc.samples[i]})
				}
			}
			var out []byte
			var err error
			if tc.samples == nil {
				out, err = WrapTimed(root, svgs, opts, tc.durations)
			} else {
				out, err = WrapTimeline(root, nil, frames, svgs, opts, 0)
			}
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				Segments []struct {
					D string `xml:"d,attr"`
				} `xml:"defs>clipPath>path"`
				Strip struct {
					Clip  string `xml:"clip-path,attr"`
					Track struct {
						Opacity string `xml:"opacity,attr"`
						Style   string `xml:"style,attr"`
					} `xml:"path"`
					Played struct {
						Style string `xml:"style,attr"`
					} `xml:"rect"`
				} `xml:"g"`
			}
			if err := xml.Unmarshal(out, &doc); err != nil {
				t.Fatal(err)
			}
			if doc.Strip.Track.Opacity != "0.24" || doc.Strip.Track.Style != "fill:#000000;" || !strings.HasPrefix(doc.Strip.Played.Style, "fill:purple;animation:") {
				t.Errorf("expected static inverse track and animated custom fill: %+v", doc.Strip)
			}
			if tc.want == "" && len(doc.Segments) == 0 && doc.Strip.Clip == "" {
				return
			}
			if len(doc.Segments) != 1 || doc.Segments[0].D != tc.want || doc.Strip.Clip == "" {
				t.Errorf("got board segments %+v, want %q", doc.Segments, tc.want)
			}
		})
	}
}

func TestSVGProgressGapsUseCameraAndReadingTime(t *testing.T) {
	root, child := d2target.NewDiagram(), d2target.NewDiagram()
	root.Layers = []*d2target.Diagram{child}
	child.Name = "detail"
	root.Root.Fill, child.Root.Fill = "honeydew", "moccasin"
	root.Shapes = []d2target.Shape{{ID: "portal", Type: "rectangle", Link: "root.layers.detail", Width: 100, Height: 50}}
	child.Root.Annotation = &d2target.Annotation{Label: "Wait here."}
	frames, err := Timeline(root, 100)
	if err != nil {
		t.Fatal(err)
	}
	svgs := [][]byte{
		[]byte(`<g viewBox="0 0 100 50"><a href="root.layers.detail" xlink:href="root.layers.detail"><g class="cG9ydGFs"><rect/></g></a></g>`),
		[]byte(`<g viewBox="0 0 100 50"></g>`),
	}
	out, err := WrapTimeline(root, nil, frames, svgs, d2svg.RenderOpts{Pad: new(int64), AnimateProgressColor: "purple"}, 500)
	if err != nil {
		t.Fatal(err)
	}
	// The camera extends the opening slot from 100 to 500 ms. The second
	// board's caption extends its slot past both the interval and the camera.
	center := ProgressTickX(500, int64(500+child.ReadingMS()), 100)
	want := fmt.Sprintf(`d="M0 50h%dv18H0zM%d 50h%dv18H%dz"`, center-2, center+2, 98-center, center+2)
	if !strings.Contains(string(out), want) {
		t.Errorf("missing board gap in %s after camera move", want)
	}
	// During a camera crossfade the track still derives its inverse from the
	// composited matte, while an explicit played color bypasses that filter.
	var doc struct {
		Groups []struct {
			Filter string `xml:"filter,attr"`
			Clip   string `xml:"clip-path,attr"`
			Track  struct {
				Opacity string `xml:"opacity,attr"`
			} `xml:"path"`
			Played struct {
				Style string `xml:"style,attr"`
			} `xml:"rect"`
		} `xml:"g"`
	}
	if err := xml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	var trackClip, playedClip string
	for _, group := range doc.Groups {
		if group.Filter != "" && group.Track.Opacity == "0.24" && group.Played.Style == "" {
			trackClip = group.Clip
		}
		if group.Filter == "" && strings.HasPrefix(group.Played.Style, "fill:purple;animation:") {
			playedClip = group.Clip
		}
	}
	if trackClip == "" || playedClip != trackClip {
		t.Fatal("the filtered track and explicit played fill must share the same stationary gaps")
	}
}

func TestSVGProgressHeightAtExportSize(t *testing.T) {
	for _, tc := range []struct {
		width, height int
		scale         float64 // zero leaves the SVG responsive
		want          int     // pixels at the exported size
	}{
		{12, 1, 0, 1}, {622, 84, 0, 2}, {249, 680, 0, 2}, {250, 680, 0, 3},
		{850, 349, 0, 3}, {850, 350, 0, 4}, {500, 900, 0, 5}, {1920, 1080, 0, 6},
		{400, 300, 3, 6}, {1000, 600, 0.25, 2}, {501, 419, 0.833, 4},
	} {
		t.Run(fmt.Sprintf("%dx%d_at_%g", tc.width, tc.height, tc.scale), func(t *testing.T) {
			opts := d2svg.RenderOpts{Pad: new(int64)}
			if tc.scale != 0 {
				opts.Scale = &tc.scale
			}
			frame := fmt.Appendf(nil, `<g viewBox="0 0 %d %d"></g>`, tc.width, tc.height)
			out, err := Wrap(d2target.NewDiagram(), [][]byte{frame}, opts, 1000)
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				Width   int    `xml:"width,attr"`
				Height  int    `xml:"height,attr"`
				ViewBox string `xml:"viewBox,attr"`
				Art     struct {
					Width   int    `xml:"width,attr"`
					Height  int    `xml:"height,attr"`
					ViewBox string `xml:"viewBox,attr"`
				} `xml:"svg"`
				Line struct {
					Y      int `xml:"y,attr"`
					Width  int `xml:"width,attr"`
					Height int `xml:"height,attr"`
				} `xml:"g>rect"`
			}
			if err := xml.Unmarshal(out, &doc); err != nil {
				t.Fatal(err)
			}
			artW, artH := tc.width, tc.height
			if opts.Scale != nil {
				artW = int(math.Ceil(tc.scale * float64(artW)))
				artH = int(math.Ceil(tc.scale * float64(artH)))
				if doc.Width != artW || doc.Height != artH+8+tc.want {
					t.Errorf("scaled export has size %dx%d", doc.Width, doc.Height)
				}
			}
			if doc.Art.ViewBox != fmt.Sprintf("0 0 %d %d", tc.width, tc.height) || doc.Art.Width != artW || doc.Art.Height != artH {
				t.Errorf("artwork viewport changed: %+v", doc.Art)
			}
			if doc.ViewBox != fmt.Sprintf("0 0 %d %d", artW, artH+8+tc.want) || doc.Line.Width != artW || doc.Line.Y != artH+8 || doc.Line.Height != tc.want {
				t.Errorf("viewport %s, line %+v: want an 8px gap below the art followed by a %dpx line", doc.ViewBox, doc.Line, tc.want)
			}
		})
	}
}

func TestSVGProgressColor(t *testing.T) {
	root := d2target.NewDiagram()
	on := true
	root.Config = &d2target.Config{AnimateProgress: &on, AnimateProgressColor: "rebeccapurple"}
	hash, _ := root.HashID(nil)
	line := ".d2-progress-" + hash
	defaultAccent, darkAccent := "#701234", "#abcdef"
	opts := d2svg.RenderOpts{
		DarkThemeID: &d2themescatalog.DarkMauve.ID, ThemeOverrides: &d2target.ThemeOverrides{B1: &defaultAccent},
		DarkThemeOverrides: &d2target.ThemeOverrides{N7: &darkAccent},
	}
	frames := [][]byte{[]byte(`<g></g>`)}
	for _, tc := range []struct{ override, want string }{{"", "rebeccapurple"}, {"#aBC", "#aBC"}} {
		opts.AnimateProgressColor = tc.override
		out, err := Wrap(root, frames, opts, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if css := string(out); !strings.Contains(css, `style="fill:`+tc.want+";animation:d2Progress-") || !strings.Contains(css, line+"{fill:") {
			t.Errorf("expected explicit elapsed fill %q and a theme-aware track", tc.want)
		}
	}
	for _, invalid := range []string{"currentColor", "transparent", "#1234", "#12345678", "url(#paint)", "red}*{opacity:0}"} {
		opts.AnimateProgressColor = invalid
		if out, err := Wrap(root, frames, opts, 1000); err == nil || out != nil {
			t.Errorf("invalid progress paint %q produced %d bytes and error %v", invalid, len(out), err)
		}
	}
}

func TestSVGProgressFooterKeepsBoardBackgrounds(t *testing.T) {
	root := d2target.NewDiagram()
	var frames []Frame
	var svgs [][]byte
	for _, fill := range []string{"#F0CFB0", "#A0C0E0", "transparent", "linear-gradient(to bottom, white, blue)"} {
		board := d2target.NewDiagram()
		board.Root.Fill = fill
		frames = append(frames, Frame{Diagram: board, DurationMS: 1000})
		svgs = append(svgs, []byte(`<g viewBox="0 0 96 50"></g>`))
	}
	opts := d2svg.RenderOpts{Pad: new(int64), DarkThemeID: &d2themescatalog.DarkMauve.ID}
	out, err := WrapTimeline(root, nil, frames, svgs, opts, 0)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Groups []struct {
			Matte []struct {
				Y     int    `xml:"y,attr"`
				Class string `xml:"class,attr"`
				Fill  string `xml:"fill,attr"`
				Style string `xml:"style,attr"`
			} `xml:"rect"`
		} `xml:"g"`
	}
	if err := xml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	matte := doc.Groups[0].Matte
	if len(matte) != 3 || matte[0].Fill != "#F0CFB0" || matte[1].Fill != "#A0C0E0" || !strings.Contains(matte[2].Class, "fill-N7") {
		t.Fatalf("expected two solid fills, no paint on transparent, themed canvas on gradient: %+v", matte)
	}
	for i, frame := range []int{0, 1, 3} {
		if matte[i].Y != 50 || !strings.Contains(matte[i].Style, fmt.Sprintf("-%d 4000ms steps(1,end) infinite", frame)) {
			t.Errorf("footer paint lost its position or clock: %+v", matte[i])
		}
	}
}

func TestSVGProgressFooterRejectsHeightOverflow(t *testing.T) {
	frame := fmt.Appendf(nil, `<g viewBox="0 0 1 %d"></g>`, math.MaxInt-5)
	out, err := Wrap(d2target.NewDiagram(), [][]byte{frame}, d2svg.RenderOpts{Pad: new(int64)}, 1000)
	if err == nil || !strings.Contains(err.Error(), "progress footer") || out != nil {
		t.Fatalf("oversized footer produced %d bytes, error %v", len(out), err)
	}
}

func TestProgressInkFromFooter(t *testing.T) {
	theme := d2themescatalog.DarkMauve
	for _, tc := range []struct{ fill, want string }{
		{"N7", "#e1e1d1"}, {"#808080", "#000000"}, {"#F2C36B", "#0d3c94"},
		{"transparent", "#e1e1d1"}, {"none", "#e1e1d1"}, {"linear-gradient(to right, red, blue)", "#e1e1d1"},
		{"rgba(255,255,255,0.8)", "#2d2d2a"},
	} {
		if got := progressInk(theme, footerFill(tc.fill), progressCanvas(theme)); got != tc.want {
			t.Errorf("footer %s: want %s, got %s", tc.fill, tc.want, got)
		}
	}
	for _, paint := range []string{"transparent", "currentColor", "#11000044", "bogus"} {
		if got := ProgressColor(&theme.ID, &d2target.ThemeOverrides{N7: &paint}); got != "#000000" {
			t.Errorf("unspecified canvas %s: %s", paint, got)
		}
	}
	if color, err := ResolveProgressColor(nil, nil, "url(#x)"); err == nil || color != "" {
		t.Errorf("invalid color returned %q and %v", color, err)
	}
}

func TestProgressInkStepBoundaries(t *testing.T) {
	root := d2target.NewDiagram()
	var frames []Frame
	var svgs [][]byte
	for i, fill := range []string{"honeydew", "honeydew", "#808080", "moccasin"} {
		d := d2target.NewDiagram()
		d.Root.Fill = fill
		frames = append(frames, Frame{Diagram: d, DurationMS: (i + 1) * 100})
		svgs = append(svgs, []byte(`<g viewBox="0 0 100 50"></g>`))
	}
	// At 60 fps a uniform sample can land between integer milliseconds.
	frames[2].start = frameStart{fraction: 500 * time.Microsecond, uniform: true}
	opts := d2svg.RenderOpts{Pad: new(int64)}
	out, err := WrapTimeline(root, nil, frames, svgs, opts, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "0%{fill:#0f000f}30.05%{fill:#000000}60%{fill:#001b4a}") || strings.Contains(string(out), "<filter") {
		t.Fatal("expected discrete, coalesced fills on the actual playback boundaries")
	}
	var doc struct {
		Line struct {
			Style string `xml:"style,attr"`
		} `xml:"g>rect"`
		Track struct {
			Style string `xml:"style,attr"`
		} `xml:"g>path"`
	}
	if err := xml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	_, inkClock, _ := strings.Cut(doc.Line.Style, ",")
	if !strings.HasPrefix(inkClock, "d2Ink-") || doc.Track.Style != "fill:#0f000f;animation:"+inkClock {
		t.Errorf("track must follow only the line's paint clock, got %q and %q", doc.Track.Style, doc.Line.Style)
	}
	opts.AnimateProgressColor = "rebeccapurple"
	out, err = WrapTimeline(root, nil, frames, svgs, opts, 0)
	if err != nil || !strings.Contains(string(out), `style="fill:rebeccapurple;animation:`) || !strings.Contains(string(out), "d2Ink-") || strings.Contains(string(out), "<filter") {
		t.Fatalf("explicit fill should retain the adaptive step track, error %v", err)
	}
}

func TestTransparentProgressFooter(t *testing.T) {
	root := d2target.NewDiagram()
	root.Config = &d2target.Config{Background: "transparent"}
	frames := []Frame{{Diagram: d2target.NewDiagram(), DurationMS: 1000}}
	out, err := WrapTimeline(root, nil, frames, [][]byte{[]byte(`<g viewBox="0 0 96 50"></g>`)}, d2svg.RenderOpts{Pad: new(int64)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	// With empty artwork the elapsed line is the only rectangle.
	if strings.Count(string(out), "<rect ") != 1 || !strings.Contains(string(out), `<rect class="d2-progress-`) {
		t.Fatal("expected a progress line without a canvas behind it")
	}
}
