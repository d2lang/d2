package d2layoutfeatures_test

import (
	"testing"

	"github.com/d2lang/d2/internal/d2layoutfeatures"
)

func TestRemovedLayouts(t *testing.T) {
	for name, want := range map[string]string{
		"dagre": d2layoutfeatures.RemovedDagreMessage,
		"DaGrE": d2layoutfeatures.RemovedDagreMessage,
		"elk":   d2layoutfeatures.RemovedELKMessage,
		"ElK":   d2layoutfeatures.RemovedELKMessage,
	} {
		if got := d2layoutfeatures.RemovedMessage(name); got != want {
			t.Errorf("RemovedMessage(%q) = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"tala", "TaLa", "", "custom", "elks", "d2plugin-tala", "../tala"} {
		if got := d2layoutfeatures.RemovedMessage(name); got != "" {
			t.Errorf("RemovedMessage(%q) = %q", name, got)
		}
	}
}
