package d2animate

const layerWaypointHoldMS = 250

// LayerRouteTiming divides the configured movement time among the legs of a
// linked-layer route and holds each intermediate board at its resting pose.
type LayerRouteTiming struct {
	legs       int
	movementMS int
}

// NewLayerRouteTiming plans a route with the configured aggregate movement time.
func NewLayerRouteTiming(legs, movementMS int) LayerRouteTiming {
	if legs <= 0 || movementMS <= 0 {
		return LayerRouteTiming{}
	}
	return LayerRouteTiming{legs: legs, movementMS: movementMS}
}

// DurationMS returns the full travel window, including intermediate holds.
func (t LayerRouteTiming) DurationMS() int {
	return t.movementMS + max(0, t.legs-1)*layerWaypointHoldMS
}

// Leg returns the start and duration of one camera move in milliseconds.
func (t LayerRouteTiming) Leg(index int) (startMS, durationMS float64) {
	durationMS = float64(t.movementMS) / float64(t.legs)
	return float64(index) * (durationMS + layerWaypointHoldMS), durationMS
}

// Sample returns the active camera move and its progress. A waypoint hold
// samples the arriving move at its endpoint so all renderers paint the same pose.
func (t LayerRouteTiming) Sample(elapsedMS float64) (index int, progress float64) {
	if t.legs == 0 || elapsedMS <= 0 {
		return 0, 0
	}
	_, durationMS := t.Leg(0)
	index = min(int(elapsedMS/(durationMS+layerWaypointHoldMS)), t.legs-1)
	startMS, _ := t.Leg(index)
	return index, max(0, min(1, (elapsedMS-startMS)/durationMS))
}
