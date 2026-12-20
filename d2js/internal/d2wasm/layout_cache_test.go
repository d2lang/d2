//go:build js && wasm

package d2wasm

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestWorkerLayoutHistory(t *testing.T) {
	api := NewD2API()
	other := NewD2API()
	engine := "tala"
	request := func(source string, enabled bool) CompileRequest {
		return CompileRequest{
			FS:   map[string]string{"index": source},
			Opts: &CompileOptions{Layout: &engine, LayoutCache: enabled},
		}
	}
	run := func(api *D2API, source string, enabled bool) []byte {
		t.Helper()
		got, err := api.Compile(wasmJSONArgument(t, request(source, enabled)))
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	const (
		start  = "a -> b\na.style.fill: red"
		paint  = "a -> b\na.style.fill: blue"
		resize = "a: a much longer label\na -> b\na.style.fill: blue"
	)
	run(api, start, false)
	if api.layouts != nil {
		t.Fatal("default compile retained a layout cache")
	}
	run(api, start, true)
	first := api.layouts
	if first == nil {
		t.Fatal("no cache for editing")
	}
	run(other, start, true)
	if other.layouts == nil || other.layouts == first {
		t.Fatal("workers shared layout history")
	}
	for _, source := range []string{paint, resize, start} {
		cached := run(api, source, true)
		fresh := run(other, source, false)
		if !bytes.Equal(cached, fresh) {
			t.Fatalf("edit changed compile output for %q", source)
		}
		if api.layouts != first || other.layouts != nil {
			t.Fatal("unexpected layout history after edit")
		}
	}
	svg, err := api.RenderSVG(wasmJSONArgument(t, request(paint, true)))
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := other.RenderSVG(wasmJSONArgument(t, request(paint, false)))
	if err != nil {
		t.Fatal(err)
	}
	if svg != fresh || api.layouts != first {
		t.Fatal("renderSVG did not preserve the edited diagram and worker history")
	}
	run(api, paint, false)
	if api.layouts != nil {
		t.Fatal("history survived opt-out")
	}
	run(api, paint, true)
	if api.layouts == nil || api.layouts == first {
		t.Fatal("a new session should start with a fresh history")
	}
}
