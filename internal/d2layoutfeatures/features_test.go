package d2layoutfeatures_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/d2layoutfeatures"
)

func TestFeatureSupport(t *testing.T) {
	tests := []struct {
		name   string
		script string
		elkOK  bool
	}{
		{"ordinary edges", "a -> b", true},
		{"locked positions", "a: {top: 10; left: 20}", false},
		{"container dimensions", "a: {width: 300; b}", true},
		{"sequence actor and span dimensions", "s: {shape: sequence-diagram; api: {width: 150; work: {height: 60; inner}}; api.work.inner -> client; api.again: {shape: actor}}", true},
		{"ordinary container enclosing a sequence", "box: {width: 300; s: {shape: sequence-diagram; api -> client}}", true},
		{"object near", "a\nb: {near: a}", false},
		{"constant near", "a: {near: top-center}", true},
		{"descendant edges", "a.b\na -> a.b", true},
		{"container loop", "a.b\na -> a", true},
		{"grid dimensions", "a: {grid-columns: 1; width: 300; b}", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			graph, _, err := d2compiler.Compile("test.d2", strings.NewReader(test.script), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"elk", "ElK", "tala", "TaLa"} {
				canonicalName := strings.ToLower(name)
				wantOK := canonicalName == "tala" || (canonicalName == "elk" && test.elkOK)
				err := d2layoutfeatures.Check(name, graph)
				if (err == nil) != wantOK {
					t.Errorf("%s feature support = %v, want success %v", name, err, wantOK)
				}
				if err != nil && (!strings.Contains(err.Error(), `layout engine "`+canonicalName+`"`) || !strings.HasSuffix(err.Error(), "Use TALA instead (--layout=tala).")) {
					t.Errorf("feature error does not name the engine and the one to use: %v", err)
				}
			}
		})
	}
}

func TestUnknownLayout(t *testing.T) {
	for _, name := range []string{"", "dagre", "custom", "d2plugin-tala", "../tala"} {
		if err := d2layoutfeatures.Check(name, d2graph.NewGraph()); err == nil {
			t.Errorf("Check(%q) accepted an unknown layout", name)
		}
	}
}
