package d2talalayout_test

import (
	"os"
	"strings"
	"testing"
)

const nestedScoreSource = `clouds: {
  aws: AWS {
    load_balancer -> api
    api -> db
  }
  gcloud: Google Cloud {
    auth -> db
  }

  gcloud -> aws
}

users -> clouds.aws.load_balancer
users -> clouds.gcloud.auth

ci.deploys -> clouds
`

// With no direction declared, "forward" is only an assumed top-to-bottom
// reading order. A nested layering that turned more arrows that way was
// accepted even when it scored worse: here it sent users -> load_balancer on a
// three-corner detour around the other cloud.
func TestNestedHierarchyDoesNotTradeScoreForAssumedDirection(t *testing.T) {
	diagram := compileDefaultMode(t, nestedScoreSource)
	if bends := routeBends(diagram); bends > 1 {
		t.Fatalf("got %d bends, want at most 1", bends)
	}
}

// A declared direction still takes the layering.
func TestNestedHierarchyFollowsDeclaredDirection(t *testing.T) {
	diagram := compileDefaultMode(t, "direction: down\n"+nestedScoreSource)
	for _, connection := range diagram.Connections {
		first, last := connection.Route[0], connection.Route[len(connection.Route)-1]
		if last.Y <= first.Y {
			t.Fatalf("%s -> %s does not point down: %v to %v", connection.Src, connection.Dst, *first, *last)
		}
	}
}

// layout: hierarchical asks for layers that run one way, down when no direction is
// written, so it declares a direction too and takes the layering.
func TestNestedHierarchyFollowsHierarchyKeyword(t *testing.T) {
	diagram := compileDefaultMode(t, "layout: hierarchical\n"+nestedScoreSource)
	for _, connection := range diagram.Connections {
		first, last := connection.Route[0], connection.Route[len(connection.Route)-1]
		if last.Y <= first.Y {
			t.Fatalf("%s -> %s does not point down: %v to %v", connection.Src, connection.Dst, *first, *last)
		}
	}
}

// A one-pixel change in one worker used to put entire pools in series.
// Check both the chosen ranks and which way the local arrows arrive.
func TestNestedWorkerPools(t *testing.T) {
	src, err := os.ReadFile("../../docs/examples/worker-pools.d2")
	if err != nil {
		t.Fatal(err)
	}
	_, plain, ok := strings.Cut(string(src), "\n\n") // Drop the theme and sketch settings.
	if !ok {
		t.Fatal("expected a configuration block before the worker pools")
	}
	for _, source := range []string{string(src), plain + "\nimages.w1.width: 88", plain + "\nimages.w1.width: 89"} {
		diagram := compileDefaultMode(t, source)
		branches := 0
		for _, c := range diagram.Connections {
			a, b := shapeByID(t, diagram, c.Src), shapeByID(t, diagram, c.Dst)
			if a.Pos.X+a.Width > b.Pos.X {
				t.Errorf("not in successive ranks: %s -> %s", c.Src, c.Dst)
			}
			if strings.HasSuffix(c.Src, ".jobs") {
				branches++
				p, q := c.Route[len(c.Route)-2], c.Route[len(c.Route)-1]
				if p.X >= q.X || p.Y != q.Y || q.X != float64(b.Pos.X) {
					t.Errorf("%s -> %s approaches from %v to %v", c.Src, c.Dst, p, q)
				}
			}
		}
		if branches != 6 {
			t.Fatalf("found %d branches from the queues, want 6", branches)
		}
	}
}
