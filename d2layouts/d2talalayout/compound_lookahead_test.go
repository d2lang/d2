package d2talalayout_test

import "testing"

// The rigid-container trial was compared with the ordinary drawing as placed,
// before the nested refinement that only a winning trial received. Here the
// trial as placed loses, and the ordinary drawing that won runs the three
// containers left to right with their own chains turned three different ways.
// Finished first, the trial stacks the containers and every arrow runs
// straight down.
func TestLosingRigidContainerTrialIsFinishedBeforeItIsDropped(t *testing.T) {
	const source = `intake: {
  Scan parcel -> Sort by region -> Stamp
}
review.checks: {shape: diamond}
review: {
  Open the request -> checks
  checks -> sign off
  sign off -> close
}
ship: {
  final checks -> load the outbound truck
  load the outbound truck -> hand to carrier
}
intake -> review -> ship
`
	diagram := compileDefaultMode(t, source)
	for _, connection := range diagram.Connections {
		route := connection.Route
		if len(route) != 2 || route[0].X != route[1].X || route[1].Y <= route[0].Y {
			t.Fatalf("%s -> %s does not run straight down", connection.Src, connection.Dst)
		}
	}
}
