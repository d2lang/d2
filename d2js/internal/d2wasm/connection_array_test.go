//go:build js && wasm

package d2wasm

import "testing"

func TestWorkerConnectionArrays(t *testing.T) {
	api := NewD2API()
	engine := "tala"
	// The worker returns the editable source alongside the expanded diagram.
	// Changing one item should also invalidate the right layout cache entry.
	for _, fruit := range []string{"Pear", "Plum", "Pear"} {
		source := "Fruit -> [Apple; " + fruit + "]\n"
		request := CompileRequest{FS: map[string]string{"index": source}, Opts: &CompileOptions{Layout: &engine, LayoutCache: true}}
		out, err := api.Compile(wasmJSONArgument(t, request))
		if err != nil {
			t.Fatal(err)
		}
		result := out.(CompileResponse)
		if got := result.FS[result.InputPath]; got != source {
			t.Fatalf("worker returned source %q, want %q", got, source)
		}
		edges := result.Diagram.Connections
		if len(edges) != 2 || edges[0].Dst != "Apple" || edges[1].Dst != fruit {
			t.Fatalf("wrong connections for %q", source)
		}
	}
}
