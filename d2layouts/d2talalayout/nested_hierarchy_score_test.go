package d2talalayout_test

import "testing"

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

// shape: hierarchy asks for layers that run one way, down when no direction is
// written, so it declares a direction too and takes the layering. It ranks only
// the scope it is written on, so here every container has it too.
func TestNestedHierarchyFollowsHierarchyKeyword(t *testing.T) {
	diagram := compileDefaultMode(t, "shape: hierarchy\n***: {&leaf: false; shape: hierarchy}\n"+nestedScoreSource)
	for _, connection := range diagram.Connections {
		first, last := connection.Route[0], connection.Route[len(connection.Route)-1]
		if last.Y <= first.Y {
			t.Fatalf("%s -> %s does not point down: %v to %v", connection.Src, connection.Dst, *first, *last)
		}
	}
}
