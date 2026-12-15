package d2cli

import (
	"bytes"
	"regexp"
	"strconv"
	"testing"
)

func TestSequenceWidth(t *testing.T) {
	const src = "shape: sequence-diagram {numbered: true}\nClient -> API: Request an export of the last ninety days of purchases on this account"
	measure := func(env []string, args ...string) int {
		t.Helper()
		svg, err := imageCLIWithEnv(t, t.TempDir(), src, env, append(args, "--stdout-format=svg", "-")...)
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`viewBox="0 0 ([0-9]+) `).FindSubmatch(svg)
		if m == nil || !bytes.Contains(svg, []byte("purchases")) {
			t.Fatalf("missing text or viewBox: %s", svg)
		}
		w, err := strconv.Atoi(string(m[1]))
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	natural, wrapped := measure(nil), measure(nil, "--sequence-width=360")
	if natural <= 360 || wrapped > 360 {
		t.Fatalf("natural %d, wrapped %d at 360px", natural, wrapped)
	}
	if got := measure([]string{"D2_SEQUENCE_WIDTH=360"}); got != wrapped {
		t.Fatalf("environment width %d, want %d", got, wrapped)
	}
	if got := measure([]string{"D2_SEQUENCE_WIDTH=360"}, "--sequence-width=1200"); got != natural {
		t.Fatalf("flag width %d, want %d", got, natural)
	}
	for _, v := range []string{"-12", "0"} {
		if _, err := imageCLI(t, t.TempDir(), src, "--sequence-width="+v, "-"); err == nil {
			t.Fatalf("accepted width %s", v)
		}
	}
}

func TestSequenceWidthIncludesBordersAndLegend(t *testing.T) {
	const src = `shape: sequence-diagram
A -> B: this is going to be a long line to wrap across the diagram and overflow.`
	for _, tc := range []struct {
		style string
		width int
	}{
		{"style.stroke-width: 12", 340},
		{"vars.d2-legend: {a: API client}", 500},
	} {
		input := tc.style + "\n" + src
		svg, err := imageCLI(t, t.TempDir(), input, "--sequence-width="+strconv.Itoa(tc.width), "--stdout-format=svg", "-")
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`viewBox="0 0 ([0-9]+) `).FindSubmatch(svg)
		if m == nil {
			t.Fatal("missing SVG width")
		}
		w, err := strconv.Atoi(string(m[1]))
		if err != nil || w > tc.width {
			t.Fatalf("%s rendered at %d, want <= %d", tc.style, w, tc.width)
		}
	}
}

func TestSingleSequenceBoard(t *testing.T) {
	const src = `shape: sequence-diagram
Client -> API: Request an export of every transaction in the last ninety days
API -> Client: Export ready`
	width := func(input string, args ...string) string {
		t.Helper()
		svg, err := imageCLI(t, t.TempDir(), input, append(args, "--stdout-format=svg", "-")...)
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`viewBox="0 0 ([0-9]+) `).FindSubmatch(svg)
		if m == nil || !bytes.Contains(svg, []byte("transaction")) {
			t.Fatal("missing SVG width or message")
		}
		return string(m[1])
	}
	for _, tc := range []struct{ input, target string }{
		{src + "\nscenarios: {other: {API -> Client: Done}}", ""},
		{src + "\nscenarios: {late: {API -> Client: Done}}", "scenarios.late"},
		{src + "\nsteps: {late: {API -> Client: Done}}", "late"},
		{"layers: {log: {\n" + src + "\n}}", "layers.log"},
		{"layers: {log: {\n" + src + "\nsteps: {\"late.us\": {API -> Client: Done}}}}", `log.steps."late.us"`},
	} {
		t.Run("target="+tc.target, func(t *testing.T) {
			for _, flags := range [][]string{nil, {"--sequence-width=360"}, {"--sequence-width=360", "--pad=0"}} {
				want := width(src, flags...)
				got := width(tc.input, append([]string{"--target=" + tc.target}, flags...)...)
				if got != want {
					t.Errorf("flags %q: target width %s, standalone %s", flags, got, want)
				}
			}
		})
	}
}
