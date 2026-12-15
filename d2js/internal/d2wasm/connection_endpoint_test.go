//go:build js && wasm

package d2wasm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWorkerConnectionEndpoints(t *testing.T) {
	api := NewD2API()
	engine := "tala"
	// Edit the referenced index in a worker, then undo. The host identity
	// and the junction must survive both JSON export and layout replay.
	for _, idx := range []string{"0", "1", "0"} {
		source := "a -> b\na -> b\nc -> d\n(a -> b)[" + idx + "] -> (c -> d)[0]"
		request := CompileRequest{FS: map[string]string{"index": source}, Opts: &CompileOptions{Layout: &engine, LayoutCache: true}}
		out, err := api.Compile(wasmJSONArgument(t, request))
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		var result CompileResponse
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		d := result.Diagram
		if len(d.Shapes) != 4 || len(d.Connections) != 4 {
			t.Fatal("host was split or a placeholder escaped")
		}
		branch := d.Connections[3]
		if !branch.SrcIsConnection || !branch.DstIsConnection || branch.Src != "(a -> b)["+idx+"]" || branch.Dst != "(c -> d)[0]" {
			t.Fatalf("lost connection endpoint on %s", branch.ID)
		}
		svg, err := api.RenderSVG(wasmJSONArgument(t, request))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(svg.(string), "connection-junction") {
			t.Fatal("missing junction")
		}
	}
}
