package routing

type routeAxis struct {
	coordinate float64
	vertical   bool
}

type directedInterval struct{ from, to float64 }

type routeDirSeg struct {
	coord    float64
	from     float64
	to       float64
	vertical bool
}

const routeDirectionFlatLimit = 16

type routeDirectionIndex struct {
	flat   []routeDirSeg
	byAxis map[routeAxis][]directedInterval
	built  bool
}

// Preserve segment order within each line. An endpoint-only contact encountered
// before another collinear segment has an explicit tie break in the router.
func (router *ovgEdgeRouter) hasOpposingSegment(route *Route, from, to *OVGNode) (bool, error) {
	return router.hasOpposingSegmentCoords(route, from.X, from.Y, to.X, to.Y)
}

func (router *ovgEdgeRouter) hasOpposingSegmentCoords(route *Route, fromX, fromY, toX, toY float64) (bool, error) {
	work := router.work
	workFastLimit := work.fastLimit()
	index := router.routeDirections[route]
	if !index.built {
		segCount := len(route.OVGNodes) - 2
		index.built = true
		if segCount <= routeDirectionFlatLimit {
			if segCount > 0 {
				index.flat = make([]routeDirSeg, 0, segCount)
			}
			for i := 0; i < segCount; i++ {
				if work.used < workFastLimit {
					work.used++
				} else {
					if err := work.step(); err != nil {
						return false, err
					}
					workFastLimit = work.fastLimit()
				}
				a, b := route.OVGNodes[i], route.OVGNodes[i+1]
				if a.Y == b.Y && a.X != b.X {
					index.flat = append(index.flat, routeDirSeg{coord: a.Y, from: a.X, to: b.X})
				} else if a.X == b.X && a.Y != b.Y {
					index.flat = append(index.flat, routeDirSeg{coord: a.X, from: a.Y, to: b.Y, vertical: true})
				}
			}
		} else {
			index.byAxis = make(map[routeAxis][]directedInterval)
			for i := 0; i < segCount; i++ {
				if work.used < workFastLimit {
					work.used++
				} else {
					if err := work.step(); err != nil {
						return false, err
					}
					workFastLimit = work.fastLimit()
				}
				a, b := route.OVGNodes[i], route.OVGNodes[i+1]
				if a.Y == b.Y && a.X != b.X {
					key := routeAxis{coordinate: a.Y}
					index.byAxis[key] = append(index.byAxis[key], directedInterval{a.X, b.X})
				} else if a.X == b.X && a.Y != b.Y {
					key := routeAxis{coordinate: a.X, vertical: true}
					index.byAxis[key] = append(index.byAxis[key], directedInterval{a.Y, b.Y})
				}
			}
		}
		router.routeDirections[route] = index
	}
	coord := fromY
	vertical := false
	a, b := fromX, toX
	if fromY != toY {
		if fromX != toX {
			return false, nil
		}
		coord = fromX
		vertical = true
		a, b = fromY, toY
	}
	if index.byAxis == nil {
		for i := range index.flat {
			seg := &index.flat[i]
			if seg.vertical != vertical || seg.coord != coord {
				continue
			}
			if work.used < workFastLimit {
				work.used++
			} else {
				if err := work.step(); err != nil {
					return false, err
				}
				workFastLimit = work.fastLimit()
			}
			if intersects, opposing := (directedInterval{seg.from, seg.to}).opposes(a, b); intersects {
				return opposing, nil
			}
		}
		return false, nil
	}
	for _, segment := range index.byAxis[routeAxis{coordinate: coord, vertical: vertical}] {
		if work.used < workFastLimit {
			work.used++
		} else {
			if err := work.step(); err != nil {
				return false, err
			}
			workFastLimit = work.fastLimit()
		}
		if intersects, opposing := segment.opposes(a, b); intersects {
			return opposing, nil
		}
	}
	return false, nil
}

// A contact that leaves a route segment at one of its ends stops the scan.
// Crossings in the same direction leave later segments eligible.
func (segment directedInterval) opposes(from, to float64) (stop, opposing bool) {
	lo, hi := min(segment.from, segment.to), max(segment.from, segment.to)
	if max(from, to) < lo || hi < min(from, to) {
		return false, false
	}
	if (from == lo || from == hi) && (to < lo || to > hi) ||
		(to == lo || to == hi) && (from < lo || from > hi) {
		return true, false
	}
	opposing = segment.to > segment.from && to < from || segment.to < segment.from && to > from
	return opposing, opposing
}
