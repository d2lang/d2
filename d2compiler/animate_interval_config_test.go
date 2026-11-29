package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2compiler"
)

func TestAnimateIntervalConfig(t *testing.T) {
	for _, test := range []struct {
		value string
		want  int64
	}{
		{"0", 0},
		{"800", 800},
		{"800ms", 800},
		{"2s", 2000},
		{"1.25s", 1250},
		{"${hold}", 250},
	} {
		t.Run(test.value, func(t *testing.T) {
			src := "vars: {hold: 250ms; d2-config: {animate-interval: " + test.value + "}}"
			_, config, err := d2compiler.Compile("interval.d2", strings.NewReader(src), nil)
			if err != nil {
				t.Fatal(err)
			}
			if config == nil || config.AnimateInterval == nil || *config.AnimateInterval != test.want {
				t.Fatalf("config = %+v, want animate interval %d ms", config, test.want)
			}
		})
	}

	for _, value := range []string{"-1", "-1s", "1.5", "1.5ms", "10us", "0.0000000001s", "-0.0000000001s", "later", "99999999999999999999", "4s {extra: true}", "[4s]"} {
		t.Run("invalid/"+value, func(t *testing.T) {
			src := "vars: {d2-config: {animate-interval: " + value + "}}"
			_, _, err := d2compiler.Compile("interval.d2", strings.NewReader(src), nil)
			if err == nil || !strings.Contains(err.Error(), "animate-interval") {
				t.Fatalf("error = %v, want animate-interval diagnostic", err)
			}
		})
	}
}

func TestAnimateProgressConfig(t *testing.T) {
	const source = `vars: {show: true; d2-config: {animate-progress: ${show}}}
a
steps: {next: {b}}`
	_, config, err := d2compiler.Compile("progress.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !config.ResolveAnimateProgress(nil, false) {
		t.Fatal("progress should be enabled by the source")
	}

	for _, tc := range []struct {
		source, diagnostic string
	}{
		{"vars.d2-config.animate-progress: sometimes", "expected a boolean"},
		{"vars.d2-config.animate-progress: true {extra: 1}", "expected a boolean"},
		{"vars.d2-config.animate-progress: [true]", "needs a value"},
		{"layers: {sub: {vars.d2-config.animate-progress: true}}", "root vars.d2-config"},
		{source + "\nsteps.next.vars.d2-config.animate-progress: false", "root vars.d2-config"},
	} {
		_, _, err := d2compiler.Compile("invalid.d2", strings.NewReader(tc.source), nil)
		if err == nil || !strings.Contains(err.Error(), tc.diagnostic) || !strings.Contains(err.Error(), "animate-progress") {
			t.Errorf("%s: expected %q diagnostic for animate-progress, got %v", tc.source, tc.diagnostic, err)
		}
	}
}

func TestAnimateProgressColorConfig(t *testing.T) {
	const source = `vars: {accent: "#c60"; d2-config.animate-progress-color: ${accent}}
a
steps: {next: {b}}`
	_, config, err := d2compiler.Compile("color.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	if config.ResolveAnimateProgress(nil, false) || config.ResolveAnimateProgressColor("") != "#c60" || config.ResolveAnimateProgressColor("Red") != "Red" {
		t.Fatalf("unexpected progress settings: %+v", config)
	}

	for _, paint := range []string{
		`""`, "transparent", "currentColor", `"#1234"`, `"#123456ff"`, "unknown", "B1",
		`"rgb(0, 0, 0)"`, `"linear-gradient(red, blue)"`, "red {extra: true}", "[red]",
	} {
		_, _, err := d2compiler.Compile("invalid.d2", strings.NewReader("vars.d2-config.animate-progress-color: "+paint), nil)
		if err == nil || !strings.Contains(err.Error(), "animate-progress-color") {
			t.Errorf("color %s: expected an animate-progress-color diagnostic, got %v", paint, err)
		}
	}
	_, _, err = d2compiler.Compile("local.d2", strings.NewReader("layers: {child: {vars.d2-config.animate-progress-color: blue}}"), nil)
	if err == nil || !strings.Contains(err.Error(), "root vars.d2-config") {
		t.Fatalf("expected a root-config diagnostic, got %v", err)
	}
}

func TestPlaybackConfigBoardImports(t *testing.T) {
	const child = `vars: {d2-config: {animate-interval: 900ms; animate-duration: 32ms; animate-progress: true; animate-progress-color: red}}
marker
steps.next: {marker.label: later}`
	fs := fstest.MapFS{
		"child.d2":   {Data: []byte(child)},
		"library.d2": {Data: []byte("layers.first: @child")},
		"bad.d2":     {Data: []byte(child + "\nsteps.next.vars.d2-config.animate-interval: 12ms")},
		"invalid.d2": {Data: []byte("vars.d2-config.animate-interval: nope")},
	}
	opts := &d2compiler.CompileOptions{FS: fs}
	for _, kind := range []string{"layers", "steps", "scenarios"} {
		for _, parent := range []string{"", "900ms", "400ms"} {
			src := kind + ".imported: @child"
			if parent != "" {
				src += "\nvars.d2-config.animate-interval: " + parent
			}
			g, config, err := d2compiler.Compile("entry.d2", strings.NewReader(src), opts)
			if err != nil {
				t.Fatalf("%s parent %q: %v", kind, parent, err)
			}
			b := g.GetBoard("imported")
			if b == nil || len(b.Objects) != 1 || b.Objects[0].ID != "marker" || len(b.Steps) != 1 {
				t.Fatalf("%s parent %q: lost imported content", kind, parent)
			}
			if parent == "" {
				if config != nil && config.AnimateInterval != nil {
					t.Fatalf("child changed entry playback: %+v", config)
				}
			} else {
				want := int64(400)
				if parent == "900ms" {
					want = 900
				}
				if config == nil || config.AnimateInterval == nil || *config.AnimateInterval != want {
					t.Fatalf("wrong parent interval: %+v", config)
				}
			}
			if config != nil && (config.AnimateProgress != nil || config.AnimateProgressColor != "" || config.AnimateDuration != nil) {
				t.Fatalf("imported settings leaked into entry diagram: %+v", config)
			}
		}
	}
	for _, src := range []string{"layers.one: @library\nlayers.two: @library", "layers.one: @child\nlayers.two: @child", "layers.host: @child.steps.next", "layers.host: {...@child}", "layers.one: @child.steps.next\nlayers.two: @child.steps.next"} {
		if _, _, err := d2compiler.Compile("cached.d2", strings.NewReader(src), opts); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ source, message string }{
		{"layers.one: @bad", "root vars.d2-config"},
		{"layers.one: @child\nlayers.one.vars.d2-config.animate-interval: 100ms", "root vars.d2-config"},
		{"layers.one: @invalid", "whole milliseconds"},
		{"layers.one: @child\nlayers.two.vars.d2-config: @child.vars.d2-config", "root vars.d2-config"},
	} {
		if _, _, err := d2compiler.Compile("invalid-entry.d2", strings.NewReader(tc.source), opts); err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("%s: want %q, got %v", tc.source, tc.message, err)
		}
	}
}
