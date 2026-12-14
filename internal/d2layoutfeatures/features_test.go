package d2layoutfeatures_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/d2layoutfeatures"
)

func TestFeatureSupport(t *testing.T) {
	for _, script := range []string{
		"a -> b",
		"a: {top: 10; left: 20}",
		"a\nb: {near: a}",
		"a: {near: top-center}",
		"a: {grid-columns: 1; width: 300; b}",
	} {
		graph, _, err := d2compiler.Compile("test.d2", strings.NewReader(script), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"tala", "TaLa"} {
			if err := d2layoutfeatures.Check(name, graph); err != nil {
				t.Errorf("%s rejected %q: %v", name, script, err)
			}
		}
	}
}

func TestRemovedLayouts(t *testing.T) {
	for name, want := range map[string]string{
		"dagre": d2layoutfeatures.RemovedDagreMessage,
		"DaGrE": d2layoutfeatures.RemovedDagreMessage,
		"elk":   d2layoutfeatures.RemovedELKMessage,
		"ElK":   d2layoutfeatures.RemovedELKMessage,
	} {
		err := d2layoutfeatures.Check(name, d2graph.NewGraph())
		if err == nil || err.Error() != want {
			t.Errorf("Check(%q) = %v, want %q", name, err, want)
		}
		if got := d2layoutfeatures.RemovedMessage(name); got != want {
			t.Errorf("RemovedMessage(%q) = %q, want %q", name, got, want)
		}
	}
	if got := d2layoutfeatures.RemovedMessage("tala"); got != "" {
		t.Errorf("RemovedMessage(tala) = %q", got)
	}
}

func TestUnknownLayout(t *testing.T) {
	for _, name := range []string{"", "custom", "d2plugin-tala", "../tala"} {
		if err := d2layoutfeatures.Check(name, d2graph.NewGraph()); err == nil {
			t.Errorf("Check(%q) accepted an unknown layout", name)
		}
	}
}
