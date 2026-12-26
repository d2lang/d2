//go:build js && wasm

package d2wasm

import (
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"syscall/js"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/util-go/go2"
)

func TestRemovedSyntaxCompileErrors(t *testing.T) {
	warnings := captureWASMWarnings(t)
	call := wrapWASMCall(NewD2API().Compile)
	defer call.Release()
	for _, tc := range []struct {
		source, code, location, hint string
	}{
		{"shape: sequence_diagram\na -> b", "removed-sequence-diagram", "main.d2:1:8", "layout: sequence"},
		{"shape: hierarchy", "removed-layout-shape", "main.d2:1:8", "layout: hierarchical"},
		{"grid-columns: 2\na; b", "removed-grid-key", "main.d2:1:1", "layout: grid"},
		{"shape: sql_table", "removed-shape-name", "main.d2:1:8", "sql-table"},
		{"t: {shape: sql-table; id: int {constraint: primary_key}}", "removed-constraint-name", "main.d2:1:44", "primary-key"},
		{"vars.d2-config.theme-id: 4", "removed-config-key", "main.d2:1:16", "theme"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			input := fmt.Sprintf(`{"fs":{"main.d2":%q},"inputPath":"main.d2"}`, tc.source)
			var response WASMResponse
			if err := json.Unmarshal([]byte(call.Invoke(input).String()), &response); err != nil {
				t.Fatal(err)
			}
			if response.Error == nil || response.Error.Code != 400 {
				t.Fatalf("expected compile error, got %+v", response)
			}
			var errors []d2ast.Error
			if err := json.Unmarshal([]byte(response.Error.Message), &errors); err != nil {
				t.Fatal(err)
			}
			if len(errors) != 1 || errors[0].Code != tc.code || errors[0].Range.String() != tc.location || !strings.Contains(errors[0].Message, tc.hint) {
				t.Fatalf("unexpected diagnostic: %s", response.Error.Message)
			}
		})
	}
	if len(*warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", *warnings)
	}
}

func TestCanonicalShapeAndConstraintCompileWithoutWarnings(t *testing.T) {
	warnings := captureWASMWarnings(t)
	call := wrapWASMCall(NewD2API().Compile)
	defer call.Release()
	input := `{"fs":{"main.d2":"t: {shape: sql-table; id: int {constraint: primary-key}}\nb.shape: stored-data"},"inputPath":"main.d2"}`
	var response struct {
		Error *WASMError
		Data  struct {
			Diagram d2target.Diagram
		}
	}
	if err := json.Unmarshal([]byte(call.Invoke(input).String()), &response); err != nil || response.Error != nil {
		t.Fatalf("compile: %v, %v", err, response.Error)
	}
	if len(*warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", *warnings)
	}
	byID := make(map[string]d2target.Shape)
	for _, s := range response.Data.Diagram.Shapes {
		byID[s.ID] = s
	}
	if byID["t"].Type != d2target.ShapeSQLTable || len(byID["t"].Columns) != 1 || len(byID["t"].Columns[0].Constraint) != 1 || byID["t"].Columns[0].Constraint[0] != d2target.SQLConstraintPrimaryKey {
		t.Fatalf("unexpected compiled sql-table shape: %+v", byID["t"])
	}
	if byID["b"].Type != d2target.ShapeStoredData {
		t.Fatalf("unexpected compiled stored-data shape: %+v", byID["b"])
	}
}

func TestCanonicalThemeConfigKeysCompileWithoutWarnings(t *testing.T) {
	warnings := captureWASMWarnings(t)
	call := wrapWASMCall(NewD2API().Compile)
	defer call.Release()
	input := `{"fs":{"main.d2":"vars: {d2-config: {theme: Terminal; dark-theme: 200}}\na -> b"},"inputPath":"main.d2"}`
	var response struct {
		Error *WASMError
		Data  struct {
			RenderOptions RenderOptions
		}
	}
	if err := json.Unmarshal([]byte(call.Invoke(input).String()), &response); err != nil || response.Error != nil {
		t.Fatalf("compile: %v, %v", err, response.Error)
	}
	if len(*warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", *warnings)
	}
	if response.Data.RenderOptions.ThemeID == nil || *response.Data.RenderOptions.ThemeID != 300 ||
		response.Data.RenderOptions.DarkThemeID == nil || *response.Data.RenderOptions.DarkThemeID != 200 {
		t.Fatalf("unexpected resolved theme IDs: %+v", response.Data.RenderOptions)
	}
}

func TestValidateReturnsDiagnosticsAsData(t *testing.T) {
	call := wrapWASMCall(Validate)
	defer call.Release()
	input := `{"fs":{"main.d2":"api: @shared\n🚀; api.grid-gap: 5","shared.d2":"label: API"},"inputPath":"main.d2"}`
	var response struct {
		Error *WASMError
		Data  struct {
			Valid       bool
			Diagnostics []struct {
				Severity, Code, File string
				Line, Column         int
			}
		}
	}
	if err := json.Unmarshal([]byte(call.Invoke(input).String()), &response); err != nil {
		t.Fatal(err)
	}
	if response.Error != nil || !response.Data.Valid || len(response.Data.Diagnostics) != 1 {
		t.Fatalf("unexpected validation response: %+v", response)
	}
	d := response.Data.Diagnostics[0]
	if d.Severity != "warning" || d.Code != "grid-gap-without-grid" || d.File != "main.d2" || d.Line != 2 || d.Column != 5 {
		t.Fatalf("unexpected warning or UTF-16 position: %+v", d)
	}
	assertWASMError(t, call.Invoke(`{"fs":{}}`).String(), "missing 'index' file in input fs", 400)
	assertWASMError(t, call.Invoke(`{"fs":{"index":"a"},"options":{"layout":"missing"}}`).String(), "layout option 'missing' not recognized", 400)
}

func TestRenderRejectsMalformedDiagramBeforeBoardTraversal(t *testing.T) {
	request := RenderRequest{
		Diagram: &d2target.Diagram{Layers: []*d2target.Diagram{nil}},
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	call := wrapWASMCall(Render)
	defer call.Release()
	got := call.Invoke(string(encoded)).String()
	var response WASMResponse
	if err := json.Unmarshal([]byte(got), &response); err != nil {
		t.Fatalf("invalid response %q: %v", got, err)
	}
	if response.Error == nil || response.Error.Code != 400 || !strings.Contains(response.Error.Message, "root.layers[0] is nil") {
		t.Fatalf("error = %#v, want invalid-diagram response", response.Error)
	}
}

func TestRenderAnimationDefaultsMissingPadding(t *testing.T) {
	animateInterval := int64(1_000)
	diagram := d2target.NewDiagram()
	diagram.IsFolderOnly = true
	request := RenderRequest{
		Diagram: diagram,
		Opts:    &RenderOptions{AnimateInterval: &animateInterval},
	}
	response := invokeRenderRequest(t, request)
	if response.Error != nil {
		t.Fatalf("Render() error = %#v", response.Error)
	}
	if response.Data == nil {
		t.Fatal("Render() returned no animated SVG")
	}
}

func TestCodeFontColorRoundTrip(t *testing.T) {
	const source = "example: |go\n  var x = 1\n| {style.font-color: red}"
	result, err := NewD2API().Compile(wasmJSONArgument(t, CompileRequest{FS: map[string]string{"index": source}}))
	if err != nil {
		t.Fatal(err)
	}
	diagram := result.(CompileResponse).Diagram
	if !diagram.Shapes[0].CodeFontColor {
		t.Fatal("compiled code label lost its explicit font color")
	}
	rendered, err := Render(wasmJSONArgument(t, RenderRequest{Diagram: &diagram}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rendered.([]byte)), `class="text-mono" x="0" y="1em" fill="red"`) {
		t.Fatal("round-tripped code label lost the red paint")
	}
}

func TestRenderEmbeddedAnimatedSVGPoster(t *testing.T) {
	const icon = `<svg xmlns="http://www.w3.org/2000/svg"><rect width="8" height="8"><animate attributeName="opacity" values="1;0;1" dur="1s"/></rect></svg>`
	uri := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(icon))
	source := "badge: {shape: image; icon: " + strconv.Quote(uri) + "}"
	compiled, err := NewD2API().Compile(wasmJSONArgument(t, CompileRequest{FS: map[string]string{"index": source}}))
	if err != nil {
		t.Fatal(err)
	}
	result := compiled.(CompileResponse)
	rendered, err := Render(wasmJSONArgument(t, RenderRequest{Diagram: &result.Diagram, Opts: &result.RenderOptions}))
	if err != nil {
		t.Fatal(err)
	}
	svg := string(rendered.([]byte))
	if !strings.Contains(svg, uri) || !strings.Contains(svg, `<g data-d2-moving=""`) || !strings.Contains(svg, `<g data-d2-still=""`) {
		t.Fatal("D2.js render lost the original icon or its reduced-motion poster")
	}
}

func TestSourceAnimateInterval(t *testing.T) {
	const source = "vars: {d2-config: {animate-interval: 800ms}}\nroot\nsteps: {next: {second}}"
	for _, tc := range []struct {
		name string
		opts *CompileOptions
		want int64
	}{
		{"source", nil, 800},
		{"override", &CompileOptions{RenderOptions: RenderOptions{AnimateInterval: go2.Pointer(int64(250))}}, 250},
		{"disable", &CompileOptions{RenderOptions: RenderOptions{AnimateInterval: go2.Pointer(int64(0))}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			compiled, err := NewD2API().Compile(wasmJSONArgument(t, CompileRequest{FS: map[string]string{"index": source}, Opts: tc.opts}))
			if err != nil {
				t.Fatal(err)
			}
			result := compiled.(CompileResponse)
			if interval := result.RenderOptions.AnimateInterval; interval == nil || *interval != tc.want {
				t.Fatalf("compile returned interval %v, want %d", interval, tc.want)
			}

			opts := result.RenderOptions
			if tc.opts == nil {
				// Render can also read the source setting from the diagram alone.
				opts.AnimateInterval = nil
			}
			if tc.want > 0 {
				opts.Target = go2.Pointer("*")
			}
			out, err := Render(wasmJSONArgument(t, RenderRequest{Diagram: &result.Diagram, Opts: &opts}))
			if err != nil {
				t.Fatal(err)
			}
			svg := string(out.([]byte))
			if got := strings.Contains(svg, `class="d2-progress-`); got != (tc.want > 0) {
				t.Fatalf("progress present = %t with %dms effective interval", got, tc.want)
			}
			if tc.want == 0 {
				if strings.Contains(svg, "d2Transition-") {
					t.Fatal("expected static SVG with an explicit zero interval")
				}
			} else if !strings.Contains(svg, fmt.Sprintf(" %dms steps(1,end) infinite", 2*tc.want)) || !strings.Contains(svg, ">second</text>") {
				t.Fatalf("expected two animated boards displayed for %dms each", tc.want)
			}
		})
	}
}

func TestNegativeAnimateInterval(t *testing.T) {
	opts := RenderOptions{AnimateInterval: go2.Pointer(int64(-1))}
	compile := wasmJSONArgument(t, CompileRequest{FS: map[string]string{"index": "a"}, Opts: &CompileOptions{RenderOptions: opts}})
	for _, run := range []func([]js.Value) (interface{}, error){NewD2API().Compile, NewD2API().RenderSVG} {
		_, err := run(compile)
		if e, ok := err.(*WASMError); !ok || e.Code != 400 || !strings.Contains(e.Message, "animateInterval") {
			t.Fatalf("negative interval: %v", err)
		}
	}
	response := invokeRenderRequest(t, RenderRequest{Diagram: d2target.NewDiagram(), Opts: &opts})
	if response.Error == nil || response.Error.Code != 400 || !strings.Contains(response.Error.Message, "animateInterval") {
		t.Fatalf("negative interval at render: %#v", response.Error)
	}
}

func TestSourceScaleAndAppendix(t *testing.T) {
	const source = "vars: {d2-config: {scale: 0.5; force-appendix: true}}\nservice.tooltip: Receives requests"
	for _, tc := range []struct {
		name     string
		opts     *CompileOptions
		scale    float64
		appendix bool
	}{
		{"source", nil, 0.5, true},
		{"explicit options", &CompileOptions{RenderOptions: RenderOptions{Scale: go2.Pointer(2.0), ForceAppendix: go2.Pointer(false)}}, 2, false},
		{"responsive SVG", &CompileOptions{RenderOptions: RenderOptions{Scale: go2.Pointer(-1.0)}}, -1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := CompileRequest{FS: map[string]string{"index": source}, Opts: tc.opts}
			compiled, err := NewD2API().Compile(wasmJSONArgument(t, request))
			if err != nil {
				t.Fatal(err)
			}
			result := compiled.(CompileResponse)
			opts := &result.RenderOptions
			if opts.Scale == nil || *opts.Scale != tc.scale || opts.ForceAppendix == nil || *opts.ForceAppendix != tc.appendix {
				t.Fatalf("unexpected compiled render options: %+v", opts)
			}
			if tc.opts == nil {
				opts = nil // Use just the source config in the serialized diagram.
			}
			rendered, err := Render(wasmJSONArgument(t, RenderRequest{Diagram: &result.Diagram, Opts: opts}))
			if err != nil {
				t.Fatal(err)
			}
			direct, err := NewD2API().RenderSVG(wasmJSONArgument(t, request))
			if err != nil {
				t.Fatal(err)
			}
			for _, svg := range []string{string(rendered.([]byte)), direct.(string)} {
				if strings.Contains(svg, `class="appendix"`) != tc.appendix {
					t.Fatalf("expected appendix = %v", tc.appendix)
				}
				var root struct {
					Width   string `xml:"width,attr"`
					ViewBox string `xml:"viewBox,attr"`
				}
				if err := xml.Unmarshal([]byte(svg), &root); err != nil {
					t.Fatal(err)
				}
				var expectedWidth string
				if tc.scale > 0 {
					var width, height int
					if _, err := fmt.Sscanf(root.ViewBox, "0 0 %d %d", &width, &height); err != nil {
						t.Fatal(err)
					}
					expectedWidth = strconv.Itoa(int(math.Ceil(float64(width) * tc.scale)))
				}
				if root.Width != expectedWidth {
					t.Fatalf("SVG width = %q, want %q for viewBox %q at scale %g", root.Width, expectedWidth, root.ViewBox, tc.scale)
				}
			}
		})
	}
}

func TestRenderAnimatedAppendix(t *testing.T) {
	animateInterval := int64(1_000)
	forceAppendix := true
	target := "*"
	compiled, err := NewD2API().Compile(wasmJSONArgument(t, CompileRequest{
		FS: map[string]string{"index": "home\nscenarios: {detail: {back.link: _}}"},
		Opts: &CompileOptions{RenderOptions: RenderOptions{
			AnimateInterval: &animateInterval,
			ForceAppendix:   &forceAppendix,
			Target:          &target,
		}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	result := compiled.(CompileResponse)
	out, err := Render(wasmJSONArgument(t, RenderRequest{Diagram: &result.Diagram, Opts: &result.RenderOptions}))
	if err != nil {
		t.Fatal(err)
	}
	svg := string(out.([]byte))
	if strings.Count(svg, `class="appendix"`) != 1 || !strings.Contains(svg, ">root</text>") {
		t.Fatal("expected one appendix containing the parent-board link")
	}
}

func TestRenderAnimateDurationAfterCompile(t *testing.T) {
	source := `vars: {charge: 100%}
bar: "${charge}" {style.fill: "linear-gradient(to right, green ${charge}, transparent ${charge})"}
steps: {drain: {vars: {charge: 0%}}}`
	compiled, err := NewD2API().Compile(wasmJSONArgument(t, CompileRequest{
		FS: map[string]string{"index": source}, Opts: &CompileOptions{AnimateDuration: go2.Pointer(int64(160))},
	}))
	if err != nil {
		t.Fatal(err)
	}
	diagram := compiled.(CompileResponse).Diagram
	interval := int64(800)
	target := "*"
	out, err := Render(wasmJSONArgument(t, RenderRequest{
		Diagram: &diagram, Opts: &RenderOptions{AnimateInterval: &interval, Target: &target},
	}))
	if err != nil {
		t.Fatal(err)
	}
	svg := string(out.([]byte))
	if !strings.Contains(svg, ">50%</text>") || !strings.Contains(svg, `offset="50%"`) {
		t.Fatal("animated render is missing the intermediate label or gradient stop")
	}
	target = "steps.drain"
	out, err = Render(wasmJSONArgument(t, RenderRequest{
		Diagram: &diagram, Opts: &RenderOptions{Target: &target, AnimateInterval: &interval},
	}))
	if err != nil {
		t.Fatal(err)
	}
	svg = string(out.([]byte))
	if !strings.Contains(svg, ">0%</text>") || strings.Contains(svg, ">50%</text>") {
		t.Fatal("static render should show the authored destination")
	}
}

func TestRenderScenarioSubtreeAndEndpoint(t *testing.T) {
	source := `vars: {charge: 100%; d2-config: {animate-interval: 200ms; animate-duration: 32ms}}
bar: "${charge}"
scenarios: {empty: {vars.charge: 0%}; half: {vars.charge: 50%}}`
	compiled, err := NewD2API().Compile(wasmJSONArgument(t, CompileRequest{FS: map[string]string{"index": source}}))
	if err != nil {
		t.Fatal(err)
	}
	diagram := compiled.(CompileResponse).Diagram
	for _, tc := range []struct {
		target   string
		animated bool
	}{{"scenarios.half.*", true}, {"scenarios.half", false}} {
		out, err := Render(wasmJSONArgument(t, RenderRequest{Diagram: &diagram, Opts: &RenderOptions{Target: &tc.target}}))
		if err != nil {
			t.Fatal(err)
		}
		svg := string(out.([]byte))
		if !strings.Contains(svg, ">50%</text>") || strings.Contains(svg, ">25%</text>") != tc.animated || strings.Contains(svg, ">100%</text>") {
			t.Errorf("target %s rendered the wrong scenario transition", tc.target)
		}
	}
}

func TestRenderSketchAnimationAfterCompile(t *testing.T) {
	const source = `vars: {d2-config: {animate-duration: 50ms; animate-interval: 200ms}}
replica: Replica {style.fill: white}
layers: {
  restore: {
    replica: Replica {style.fill: "#2D936C"}
    steps: {synced: {replica.style.fill: transparent}}
  }
  unrelated: {audit: Unrelated board}
}`
	for _, tc := range []struct {
		name          string
		compileSketch *bool
	}{
		{"sketch at render", nil},
		{"sketch at compile", go2.Pointer(true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			compiled, err := NewD2API().Compile(wasmJSONArgument(t, CompileRequest{
				FS:   map[string]string{"index": source},
				Opts: &CompileOptions{RenderOptions: RenderOptions{Sketch: tc.compileSketch}},
			}))
			if err != nil {
				t.Fatal(err)
			}
			diagram := compiled.(CompileResponse).Diagram
			for _, view := range []struct {
				target   string
				sketch   bool
				patterns int
			}{
				// Two partial pencil samples for root -> restore and two for restore -> synced.
				{"layers.restore.*", true, 4},
				{"layers.restore.*", false, 0},
				{"layers.restore.steps.synced", true, 0},
			} {
				out, err := Render(wasmJSONArgument(t, RenderRequest{
					Diagram: &diagram,
					Opts:    &RenderOptions{Target: &view.target, Sketch: &view.sketch},
				}))
				if err != nil {
					t.Fatal(err)
				}
				svg := string(out.([]byte))
				if got := strings.Count(svg, `<pattern id="pencil-`); got != view.patterns {
					t.Errorf("target %s, sketch %v: %d pencil patterns, want %d", view.target, view.sketch, got, view.patterns)
				}
				if strings.Contains(svg, ">Unrelated board</text>") {
					t.Errorf("target %s includes unrelated layer", view.target)
				}
			}
		})
	}
}

func TestRenderSVGAnimateDuration(t *testing.T) {
	const source = `vars: {d2-config: {animate-duration: 100ms; animate-interval: 100ms}; charge: 100%}
bar: "${charge}"
steps: {empty: {vars: {charge: 0%}}}`
	for _, tc := range []struct {
		name     string
		duration *int64
		timing   string
		midpoint bool
	}{
		{"source", nil, "200ms steps(1,end) infinite", true},
		{"longer override", go2.Pointer(int64(160)), "260ms steps(1,end) infinite", true},
		{"zero override", go2.Pointer(int64(0)), "200ms steps(1,end) infinite", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := NewD2API().RenderSVG(wasmJSONArgument(t, CompileRequest{
				FS: map[string]string{"index": source}, Opts: &CompileOptions{
					RenderOptions: RenderOptions{Target: go2.Pointer("*")}, AnimateDuration: tc.duration,
				},
			}))
			if err != nil {
				t.Fatal(err)
			}
			svg := out.(string)
			if !strings.Contains(svg, tc.timing) || strings.Contains(svg, ">50%</text>") != tc.midpoint {
				t.Errorf("expected timing %q, midpoint = %v", tc.timing, tc.midpoint)
			}
		})
	}
}

func invokeRenderRequest(t *testing.T, request RenderRequest) WASMResponse {
	t.Helper()
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	call := wrapWASMCall(Render)
	defer call.Release()
	got := call.Invoke(string(encoded)).String()
	var response WASMResponse
	if err := json.Unmarshal([]byte(got), &response); err != nil {
		t.Fatalf("invalid response %q: %v", got, err)
	}
	return response
}

func TestDeprecatedRawWASMCallsWarnOnceAndRemainCallable(t *testing.T) {
	t.Run("getObjOrder", func(t *testing.T) {
		getObjOrderDeprecationOnce = sync.Once{}
		warnings := captureWASMWarnings(t)
		call := wrapWASMCall(GetObjOrder)
		defer call.Release()

		got := call.Invoke("a: {\n  b\n}\nc").String()
		var response struct {
			Data struct {
				Order []string `json:"order"`
			} `json:"data"`
			Error *WASMError `json:"error"`
		}
		if err := json.Unmarshal([]byte(got), &response); err != nil {
			t.Fatalf("invalid response %q: %v", got, err)
		}
		if response.Error != nil {
			t.Fatalf("unexpected error: %v", response.Error)
		}
		wantOrder := []string{"a", "c", "a.b"}
		if len(response.Data.Order) != len(wantOrder) {
			t.Fatalf("order = %v, want %v", response.Data.Order, wantOrder)
		}
		for i := range wantOrder {
			if response.Data.Order[i] != wantOrder[i] {
				t.Fatalf("order = %v, want %v", response.Data.Order, wantOrder)
			}
		}

		got = call.Invoke().String()
		assertWASMError(t, got, "missing dsl argument", 400)
		assertSingleWASMWarning(t, *warnings, getObjOrderDeprecation)
	})

}

func TestDeprecatedRawWASMWarningCannotChangeResponse(t *testing.T) {
	console := js.Global().Get("console")
	if console.Type() != js.TypeObject {
		t.Fatal("JavaScript console is unavailable")
	}
	originalWarn := console.Get("warn")
	warn := js.Global().Call("eval", `(function () { throw new Error("consumer console.warn failed"); })`)
	console.Set("warn", warn)
	t.Cleanup(func() {
		console.Set("warn", originalWarn)
	})

	var once sync.Once
	call := wrapWASMCall(func(args []js.Value) (interface{}, error) {
		warnDeprecatedWASMCall(&once, "deprecated")
		return "unchanged", nil
	})
	defer call.Release()

	got := call.Invoke().String()
	if got != `{"data":"unchanged"}` {
		t.Fatalf("response = %s, want legacy response unchanged", got)
	}
}

func TestRenderRejectsDangerousLegendShapeLinks(t *testing.T) {
	call := wrapWASMCall(Render)
	defer call.Release()

	for _, tc := range []struct {
		name    string
		request string
		object  string
	}{
		{
			name:    "shape",
			request: `{"diagram":{"legend":{"shapes":[{"id":"unsafe-shape","type":"rectangle","label":"Shape","opacity":1,"strokeWidth":2,"fill":"B6","stroke":"B1","link":"javascript:alert(1)"}]}},"options":{}}`,
			object:  `legend shape "unsafe-shape"`,
		},
		{
			name:    "image shape",
			request: `{"diagram":{"legend":{"shapes":[{"id":"unsafe-image","type":"image","label":"Image","opacity":1,"icon":{"Scheme":"https","Host":"example.com","Path":"/image.png"},"link":"data:text/html,<script>alert(1)</script>"}]}},"options":{}}`,
			object:  `legend shape "unsafe-image"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := call.Invoke(tc.request).String()
			var got WASMResponse
			if err := json.Unmarshal([]byte(response), &got); err != nil {
				t.Fatalf("invalid response %q: %v", response, err)
			}
			if got.Error == nil || got.Error.Code != 500 || !strings.Contains(got.Error.Message, tc.object+" uses an unsafe link URL scheme") {
				t.Fatalf("error = %#v, want code 500 containing unsafe-link error for %s", got.Error, tc.object)
			}
		})
	}
}

func captureWASMWarnings(t *testing.T) *[]string {
	t.Helper()
	console := js.Global().Get("console")
	if console.Type() != js.TypeObject {
		t.Fatal("JavaScript console is unavailable")
	}
	originalWarn := console.Get("warn")
	warnings := make([]string, 0, 1)
	warn := js.FuncOf(func(this js.Value, args []js.Value) any {
		if len(args) > 0 {
			warnings = append(warnings, args[0].String())
		}
		return nil
	})
	console.Set("warn", warn)
	t.Cleanup(func() {
		console.Set("warn", originalWarn)
		warn.Release()
	})
	return &warnings
}

func assertWASMError(t *testing.T, response, wantMessage string, wantCode int) {
	t.Helper()
	var got WASMResponse
	if err := json.Unmarshal([]byte(response), &got); err != nil {
		t.Fatalf("invalid response %q: %v", response, err)
	}
	if got.Error == nil {
		t.Fatalf("missing error in response: %s", response)
	}
	if got.Error.Message != wantMessage || got.Error.Code != wantCode {
		t.Fatalf("error = %#v, want message %q and code %d", got.Error, wantMessage, wantCode)
	}
}

func assertSingleWASMWarning(t *testing.T, warnings []string, want string) {
	t.Helper()
	if len(warnings) != 1 {
		t.Fatalf("warnings = %q, want exactly one warning", warnings)
	}
	if warnings[0] != want {
		t.Fatalf("warning = %q, want %q", warnings[0], want)
	}
}

func wasmJSONArgument(t *testing.T, value any) []js.Value {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return []js.Value{js.ValueOf(string(encoded))}
}

func TestLayerZoomInSelectedSubtree(t *testing.T) {
	const source = `vars: {d2-config: {animate-interval: 2s; animate-duration: 1s}}
layers: {
  "west.coast": {
    api.link: layers.api
    layers.api: {auth}
  }
}`
	compiled, err := NewD2API().Compile(wasmJSONArgument(t, CompileRequest{FS: map[string]string{"index": source}}))
	if err != nil {
		t.Fatal(err)
	}
	diagram := compiled.(CompileResponse).Diagram
	target := `"west.coast".*`
	out, err := Render(wasmJSONArgument(t, RenderRequest{Diagram: &diagram, Opts: &RenderOptions{Target: &target}}))
	if err != nil {
		t.Fatal(err)
	}
	svg := string(out.([]byte))
	if !strings.Contains(svg, `href="#d2-layer-link-`) {
		t.Fatal("selected subtree is missing its clickable layer link")
	}
	if !strings.Contains(svg, "@keyframes d2Transition-") || !strings.Contains(svg, "4000ms") {
		t.Fatal("selected subtree should cycle through both two-second boards")
	}
}

func TestAccessibleSVGMetadata(t *testing.T) {
	const source = `vars: {d2-config: {title: "Order Flow"; description: "Routes orders to Postgres."}}
api -> db`
	compiled, err := NewD2API().Compile(wasmJSONArgument(t, CompileRequest{FS: map[string]string{"index": source}}))
	if err != nil {
		t.Fatal(err)
	}
	resp := compiled.(CompileResponse)
	if resp.RenderOptions.Title != "Order Flow" || resp.RenderOptions.Description != "Routes orders to Postgres." {
		t.Fatalf("unexpected renderOptions: %+v", resp.RenderOptions)
	}
	out, err := Render(wasmJSONArgument(t, RenderRequest{Diagram: &resp.Diagram}))
	if err != nil {
		t.Fatal(err)
	}
	svg := string(out.([]byte))
	if !strings.Contains(svg, `role="img"`) || !strings.Contains(svg, ">Order Flow</title>") || !strings.Contains(svg, ">Routes orders to Postgres.</desc>") {
		t.Fatalf("rendered SVG missing source accessible metadata:\n%s", svg)
	}

	outOverride, err := Render(wasmJSONArgument(t, RenderRequest{
		Diagram: &resp.Diagram,
		Opts:    &RenderOptions{Title: "Custom Title"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	svgOverride := string(outOverride.([]byte))
	if !strings.Contains(svgOverride, ">Custom Title</title>") || !strings.Contains(svgOverride, ">Routes orders to Postgres.</desc>") {
		t.Fatalf("render override did not preserve description or apply title:\n%s", svgOverride)
	}
}

// Scaling this valid track by 1000 for decimal truncation used to
// overflow TinyGo's 32-bit int and collapse both ends of the last segment.
func TestGridBeyondInt32Thousandths(t *testing.T) {
	const src = `layout: grid {widths: 50000 1 1}
API; Replica; Search
Replica -> Search`
	engine := "tala"
	_, err := NewD2API().RenderSVG(wasmJSONArgument(t, CompileRequest{FS: map[string]string{"index": src}, Opts: &CompileOptions{Layout: &engine}}))
	if err != nil {
		t.Fatal(err)
	}
}

func TestRenderUsesSourceConfigOnEveryBoard(t *testing.T) {
	const source = `vars.d2-config: {theme: 200; sketch: true; pad: 20; center: true}
a -> b
layers: {x: {c -> d}}`
	compiled, err := NewD2API().Compile(wasmJSONArgument(t, CompileRequest{FS: map[string]string{"index": source}}))
	if err != nil {
		t.Fatal(err)
	}
	result := compiled.(CompileResponse)
	render := func(opts RenderOptions, target string) string {
		t.Helper()
		opts.Target = &target
		if target == "*" {
			opts.AnimateInterval = go2.Pointer(int64(1000))
		}
		out, err := Render(wasmJSONArgument(t, RenderRequest{Diagram: &result.Diagram, Opts: &opts}))
		if err != nil {
			t.Fatal(err)
		}
		return string(out.([]byte))
	}
	for _, target := range []string{"", "layers.x", "*"} {
		if render(RenderOptions{}, target) != render(result.RenderOptions, target) {
			t.Errorf("target %q does not follow the source's config", target)
		}
		svg := render(RenderOptions{ThemeID: go2.Pointer(int64(0)), Sketch: go2.Pointer(false)}, target)
		if strings.Contains(svg, "sketch-overlay") || strings.Contains(svg, "#1E1E2E") {
			t.Errorf("target %q ignores explicit options", target)
		}
	}
}
