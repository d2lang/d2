package sequencediagram_test

import (
	"bytes"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/internal/d2layouts/d2sequence"
)

func TestBranchLocalWorkerLifetime(t *testing.T) {
	// Put the worker in the middle alternative to check both boundaries.
	g := compile(t, `layout.mirrored: true
Camera; Pipeline; Worker
Camera -> Pipeline: Send frame
decision: Inspect frame {
  shape: edge-group {branched: true}
  known: Known source {
    before: {shape: sequence-diagram-checkpoint}
    Pipeline -> Camera: Known
  }
  found: New source {
    Pipeline -> Worker.create: Start {height: 24}
    during: {shape: sequence-diagram-checkpoint}
    Pipeline -> Worker.scan: Measure flux
    Worker.scan -> Pipeline: Magnitude {style.stroke-dash: 3}
    Worker.delete <- Pipeline: Retire {height: 24}
  }
  none: Blank field {
    after: {shape: sequence-diagram-checkpoint}
    Pipeline -> Camera: No detection
  }
}`)
	finiteBounds(t, g)
	d, err := d2exporter.Export(t.Context(), g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	worker, end := obj(t, g, "Worker"), obj(t, g, "Worker.delete")
	repeat := obj(t, g, "Worker.during")
	if repeat.Center().Y != obj(t, g, "Pipeline.during").Center().Y || repeat.Center().X != worker.Center().X {
		t.Fatal("live worker is missing from its checkpoint row or lane")
	}
	dividers := make(map[string]float64)
	var above, below bool
	for _, c := range d.Connections {
		if c.SequenceRole == "divider" {
			dividers[c.Dst] = c.Route[0].Y
		}
		if c.SequenceRole != "lifeline" || c.Src != "Worker" {
			continue
		}
		top, bottom := c.Route[0].Y, c.Route[1].Y
		switch {
		case top == worker.TopLeft.Y+worker.Height && bottom <= repeat.TopLeft.Y:
			above = true
		case top >= repeat.TopLeft.Y+repeat.Height && bottom == end.TopLeft.Y:
			below = true
		default:
			t.Fatalf("worker guide escapes its lifetime or crosses its checkpoint: %v", c.Route)
		}
	}
	if !above || !below {
		t.Fatal("missing worker lifeline on one side of the checkpoint")
	}
	start, stop := dividers["decision.found"], dividers["decision.none"]
	if len(dividers) != 2 || start <= 0 || worker.TopLeft.Y <= start || end.TopLeft.Y+end.Height >= stop {
		t.Fatalf("worker header %v and cross %v must fit between dividers %v", worker.Box, end.Box, dividers)
	}
	svg, err := d2svg.Render(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Pipeline appears at the top, all three checkpoints and the mirror.
	// Worker appears only on creation and at the live checkpoint.
	for actor, want := range map[string]int{"Pipeline": 5, "Worker": 2} {
		if got := bytes.Count(svg, []byte(">"+actor+"</text>")); got != want {
			t.Errorf("rendered %d %s headers, want %d", got, actor, want)
		}
	}
}

func TestWorkerLifetimeEnclosingAlternatives(t *testing.T) {
	g := compile(t, `Pipeline -> Worker.create: Start
decision: Inspect frame {
  shape: edge-group {branched: true}
  found: New source {Pipeline -> Worker: Measure}
  none: Blank field {Pipeline -> Pipeline: Skip}
}
Pipeline -> Worker.delete: Retire`)
	finiteBounds(t, g)
	frame, worker := obj(t, g, "decision"), obj(t, g, "Worker")
	for _, e := range g.Edges {
		if e.Src == worker && d2sequence.IsLifelineEnd(e.Dst) &&
			e.Route[0].Y < frame.TopLeft.Y && e.Route[1].Y > frame.TopLeft.Y+frame.Height {
			return
		}
	}
	t.Fatal("an unconditional worker must stay visible across the entire frame")
}
