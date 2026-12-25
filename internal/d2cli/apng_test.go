package d2cli

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"math"
	"slices"
	"strings"
	"testing"
)

type apngSummary struct {
	frames, plays uint32
	fcTL          int
	painted       int // frames that repaint more than the progress bar
	durationS     float64
	delays        []float64
}

func readAPNGSummary(t *testing.T, data []byte) apngSummary {
	t.Helper()
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("APNG default image: %v", err)
	}
	var s apngSummary
	b := data[8:]
	for len(b) >= 12 {
		n := binary.BigEndian.Uint32(b)
		body := b[8 : 8+n]
		switch string(b[4:8]) {
		case "acTL":
			s.frames, s.plays = binary.BigEndian.Uint32(body), binary.BigEndian.Uint32(body[4:])
		case "fcTL":
			s.fcTL++
			if binary.BigEndian.Uint32(body[8:]) > 10 {
				s.painted++
			}
			delay := float64(binary.BigEndian.Uint16(body[20:])) / float64(binary.BigEndian.Uint16(body[22:]))
			s.durationS += delay
			s.delays = append(s.delays, delay)
		}
		b = b[12+n:]
	}
	if int(s.frames) != s.fcTL {
		t.Fatalf("acTL declares %d frames, found %d", s.frames, s.fcTL)
	}
	return s
}

func TestAPNGExport(t *testing.T) {
	const steps = "a -> b\nsteps: {one: {b.style.fill: red}; two: {c -> a}}"
	for _, tt := range []struct {
		name     string
		source   string
		args     []string
		wantS    float64
		minFrame uint32
	}{
		{"still board holds one interval", "a -> b", nil, 1, 1},
		{"steps play once per interval", steps, []string{"--animate-interval=500"}, 1.5, 3},
		{"explicit duration", steps, []string{"--video-duration=4s"}, 4, 3},
		// At 3,000 ticks/s, the largest single fcTL delay is 21,845 ms.
		// The final 60 Hz sample straddles that boundary in all three cases.
		{"before hold split", "a -> b", []string{"--video-duration=21844ms"}, 21.844, 1},
		{"exact hold split", "a -> b", []string{"--video-duration=21845ms"}, 21.845, 1},
		{"after hold split", "a -> b", []string{"--video-duration=21846ms"}, 21.846, 2},
		{"sub-tick duration", "a -> b", []string{"--video-duration=1us"}, 1.0 / apngTickRate, 1},
		{"animated connection", "a -> b: {style.animated: true}", nil, 0.37, 2},
		// Automatic loops need not be whole numbers of 60fps samples.
		{"exact icon loop period", "a -> b: {icon.style.animated: 200ms}", nil, 0.2, 2},
		// The third board only shows in the last sample, which is 7ms long.
		{"short last board", "a\nsteps: {1: {b}; 2: {c}; 3: {d}}", []string{"--animate-interval=6"}, 0.024, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := append([]string{"--scale=.5", "--stdout-format=apng"}, tt.args...)
			data, err := imageCLI(t, t.TempDir(), tt.source, append(args, "-")...)
			if err != nil {
				t.Fatal(err)
			}
			s := readAPNGSummary(t, data)
			if s.plays != 0 {
				t.Errorf("plays %d, want infinite loop", s.plays)
			}
			if s.frames < tt.minFrame {
				t.Errorf("got %d frames, want at least %d", s.frames, tt.minFrame)
			}
			if tt.wantS > 0 && math.Abs(s.durationS-tt.wantS) > 1e-6 {
				t.Errorf("duration %gs, want %gs", s.durationS, tt.wantS)
			}
			// Browsers stretch a frame of 10ms or less to 100ms.
			if shortest := slices.Min(s.delays); strings.Contains(tt.source, "animated") && shortest <= .01 {
				t.Errorf("shortest frame %gs stalls the loop", shortest)
			}
		})
	}
}

func TestAPNGLayersZoomBackOut(t *testing.T) {
	data, err := imageCLI(t, t.TempDir(), "a: {link: layers.x}\nlayers: {x: {b}}\nvars.d2-config: {animate-duration: 300ms}",
		"--scale=.5", "--stdout-format=apng", "--animate-interval=500", "-")
	if err != nil {
		t.Fatal(err)
	}
	// The zoom into the layer alone repaints 12 frames.
	if s := readAPNGSummary(t, data); s.painted < 20 || math.Abs(s.durationS-1) > 1e-6 {
		t.Fatalf("%d painted frames in %gs, want at least 20 in 1s", s.painted, s.durationS)
	}
}

// The zoom back from the inner layer blurs each board at several times the size
// of the frame.
func TestAPNGNestedLayerZoomAtScale(t *testing.T) {
	data, err := imageCLI(t, t.TempDir(), `direction: right
a -> b -> c -> d -> e -> f
c: {link: layers.x}
layers: {
  x: {
    direction: right
    g -> h -> i
    h: {link: layers.y}
    layers: {y: {j}}
  }
}`, "--scale=2", "--stdout-format=apng", "--animate-interval=200", "--animate-duration=50", "-")
	if err != nil {
		t.Fatal(err)
	}
	if s := readAPNGSummary(t, data); s.painted < 5 {
		t.Fatalf("%d painted frames", s.painted)
	}
}

func TestAPNGRejectsVideoQuality(t *testing.T) {
	_, err := imageCLI(t, t.TempDir(), "a -> b", "--stdout-format=apng", "--video-quality=best", "-")
	if err == nil || !strings.Contains(err.Error(), "MP4 or WebM") {
		t.Fatalf("got %v", err)
	}
}
