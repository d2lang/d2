package d2talalayout

import (
	"context"
	"errors"
	"math"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

type faceRoutingStats struct {
	rawCount     [4]int // total routed endpoints per face (0=top, 1=bottom, 2=left, 3=right)
	crowdedPairs [4]int // adjacent endpoint pairs < 22px apart on same face
	hiddenTerms  [4]int // duplicate endpoint pairs <= 1.5px apart on same face
	hasDiag      [4]bool
	hasHighDet   [4]bool
}

func inspectNodeFaceRouting(n *layoutgraph.Node) faceRoutingStats {
	var st faceRoutingStats
	if n == nil || n.TopLeft == nil {
		return st
	}
	var coords [4][]float64
	addEnd := func(e *layoutgraph.Edge, p, next *geo.Point) {
		if p == nil || next == nil {
			return
		}
		side, coord := classifyEndpointFace(n, p, next)
		st.rawCount[side]++
		coords[side] = append(coords[side], coord)
		if !e.IsCurve {
			for i := 0; i+1 < len(e.Points); i++ {
				a, b := e.Points[i], e.Points[i+1]
				if math.Abs(a.X-b.X) > 1.0 && math.Abs(a.Y-b.Y) > 1.0 {
					st.hasDiag[side] = true
				}
			}
		}
		if len(e.Points) >= 3 {
			first, last := e.Points[0], e.Points[len(e.Points)-1]
			manh := math.Abs(last.X-first.X) + math.Abs(last.Y-first.Y)
			var routeLen float64
			for i := 0; i+1 < len(e.Points); i++ {
				routeLen += math.Hypot(e.Points[i+1].X-e.Points[i].X, e.Points[i+1].Y-e.Points[i].Y)
			}
			if manh > 40 && routeLen > manh*1.35 {
				st.hasHighDet[side] = true
			}
		}
	}
	for _, e := range n.Edges {
		if e.IsInvisible || e.IsLoop() || len(e.Points) < 2 {
			continue
		}
		if e.From == n {
			addEnd(e, e.Points[0], e.Points[1])
		}
		if e.To == n {
			addEnd(e, e.Points[len(e.Points)-1], e.Points[len(e.Points)-2])
		}
	}
	for s := 0; s < 4; s++ {
		if len(coords[s]) < 2 {
			continue
		}
		sort.Float64s(coords[s])
		for i := 1; i < len(coords[s]); i++ {
			gap := coords[s][i] - coords[s][i-1]
			if gap <= 1.5 {
				st.hiddenTerms[s]++
			}
			if gap < 22.0 {
				st.crowdedPairs[s]++
			}
		}
	}
	return st
}

func countAllCrowdedPorts(g *layoutgraph.Graph) int {
	total := 0
	for _, n := range g.Nodes {
		if n == nil || n.IsContainer() || n.TopLeft == nil {
			continue
		}
		st := inspectNodeFaceRouting(n)
		for s := 0; s < 4; s++ {
			total += st.crowdedPairs[s]
		}
	}
	return total
}

type elasticQualitySnapshot struct {
	hardDefects  int64
	nodeOv       int64
	routeObs     int64
	textOcc      int64
	hidden       int64
	intCross     int64
	crossings    float64
	diags        int
	crosshatches int
	crowded      int
	escapes      int
	boxOv        int
	loops        int
	detour       float64
	penalty      float64
	area         float64
}

func countForwardCrosshatches(g *layoutgraph.Graph) int {
	if g == nil || len(g.Clusters) == 0 {
		return 0
	}
	crosshatchEdges := make(map[*layoutgraph.Edge]bool)
	for _, cl := range g.Clusters {
		if cl == nil {
			continue
		}
		for _, abd := range cl.EdgeAbductions {
			if abd != nil && abd.Edge != nil {
				crosshatchEdges[abd.Edge] = true
			}
		}
	}
	count := 0
	for _, e := range g.Edges {
		if e == nil || e.IsInvisible || e.IsLoop() || e.IsCurve || len(e.Points) != 2 {
			continue
		}
		if crosshatchEdges[e] && isForwardCrosshatchEdge(g, e) {
			count++
		}
	}
	return count
}

func snapshotElasticQuality(ctx context.Context, res seedResult) (elasticQualitySnapshot, error) {
	m, err := res.inspectQuality(ctx)
	if err != nil {
		return elasticQualitySnapshot{}, err
	}
	return elasticQualitySnapshot{
		hardDefects:  m.NodeOverlaps + m.RouteObstructions,
		nodeOv:       m.NodeOverlaps,
		routeObs:     m.RouteObstructions,
		textOcc:      m.TextOcclusions,
		hidden:       m.HiddenTerminals,
		intCross:     m.InteriorCrossings,
		crossings:    m.Crossings,
		diags:        countRouteDiagonals(res.graph),
		crosshatches: countForwardCrosshatches(res.graph),
		crowded:      countAllCrowdedPorts(res.graph),
		escapes:      countContainerEscapes(res.graph),
		boxOv:        countBoxOverlaps(res.graph),
		loops:        countLoopCollisions(res.graph),
		detour:       m.Detour,
		penalty:      res.score.penalty,
		area:         res.score.area,
	}, nil
}

func elasticCompositeScore(s elasticQualitySnapshot) float64 {
	return s.penalty +
		3.5*float64(s.diags) +
		2.0*float64(s.hidden) +
		1.5*float64(s.intCross) +
		0.75*float64(s.crowded) +
		2.5*s.detour
}

func isContextCancelErr(ctx context.Context, err error) bool {
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// elasticStretchImproves enforces strict non-regression safety invariants
// against both the current best and the original incumbent baseline area.
func elasticStretchImproves(baselineArea float64, best, cand elasticQualitySnapshot) bool {
	if math.IsNaN(cand.area) || math.IsInf(cand.area, 0) ||
		math.IsNaN(cand.penalty) || math.IsInf(cand.penalty, 0) ||
		math.IsNaN(cand.detour) || math.IsInf(cand.detour, 0) {
		return false
	}
	if cand.nodeOv > best.nodeOv ||
		cand.routeObs > best.routeObs ||
		cand.textOcc > best.textOcc ||
		cand.hidden > best.hidden ||
		cand.escapes > best.escapes ||
		cand.boxOv > best.boxOv ||
		cand.loops > best.loops {
		return false
	}
	if baselineArea > 0 && cand.area > baselineArea*1.65 {
		return false
	}
	if cand.hardDefects < best.hardDefects {
		return true
	}
	if cand.diags > best.diags || cand.crosshatches < best.crosshatches {
		return false
	}
	// Never worsen TALA's own layout penalty unless a diagonal is eliminated.
	if cand.penalty > best.penalty+0.01 && cand.diags >= best.diags {
		return false
	}
	return elasticCompositeScore(cand) < elasticCompositeScore(best)-0.40
}

type elasticPlan struct {
	before                elasticQualitySnapshot
	measured              map[layoutgraph.EntityID]*layoutgraph.Node
	bus, inPlace, crowded map[layoutgraph.EntityID]engine.ElasticNodeExpansion
	feedback              map[layoutgraph.EntityID]placement.AxisPrescale
	clean, busy           bool
}

// Plan separately from running the trials so that a prospective feedback
// layout can be checked against the actual dimensions after trimming.
func planElasticStretch(ctx context.Context, input seedInput, incumbent seedResult) (*elasticPlan, error) {
	if incumbent.graph == nil ||
		len(incumbent.graph.Nodes) > 120 || len(incumbent.graph.Edges) > 180 ||
		incumbent.centeredBranches {
		return nil, nil
	}

	beforeSnap, err := snapshotElasticQuality(ctx, incumbent)
	if err != nil {
		if isContextCancelErr(ctx, err) {
			return nil, err
		}
		return nil, nil
	}
	// Check whether any plain unconstrained leaf acts as a shared-side bus bar
	// (>=3 edges all arriving from the same vertical or horizontal side, with at
	// least one bent edge that widening/lengthening can straighten cleanly).
	measuredByID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(input.graph.Nodes))
	for _, m := range input.graph.Nodes {
		if m != nil {
			measuredByID[m.ID] = m
		}
	}
	busExpansions := collectBusBarExpansions(incumbent.graph, measuredByID)
	hasBusBarOpportunity := len(busExpansions) > 0

	cleanWithoutBus := incumbent.elasticDirected ||
		(beforeSnap.hardDefects == 0 && beforeSnap.diags == 0 && beforeSnap.penalty <= 0.01) ||
		(beforeSnap.hardDefects == 0 && beforeSnap.hidden == 0 && beforeSnap.diags == 0 &&
			beforeSnap.crowded == 0 && beforeSnap.intCross == 0 && beforeSnap.crossings == 0 &&
			beforeSnap.detour < 0.35)
	if cleanWithoutBus && !hasBusBarOpportunity {
		return nil, nil
	}

	inPlaceExpansions := make(map[layoutgraph.EntityID]engine.ElasticNodeExpansion)
	crowdedExpansions := make(map[layoutgraph.EntityID]engine.ElasticNodeExpansion)
	feedbackCaps := make(map[layoutgraph.EntityID]placement.AxisPrescale)
	anyFeedbackStretch := false
	hasBusyMultiPortFace := false

	const (
		portPitch     = 28.0
		tunnelOverlap = 44.0
		maxAlignReach = 48.0
	)

	for _, n := range incumbent.graph.Nodes {
		if n == nil || n.IsContainer() || n.TopLeft == nil || len(n.Edges) == 0 {
			continue
		}
		if routing.IsElasticMultiPortCandidate(incumbent.graph, n) {
			hasBusyMultiPortFace = true
		}
		if !placement.IsElasticStretchable(n) || n.Hierarchy != nil {
			continue
		}
		if (incumbent.graph.NodeToTree != nil && incumbent.graph.NodeToTree[n] != nil) || incumbent.graph.IsTreeSentinel(n) {
			continue
		}
		orig := measuredByID[n.ID]
		if orig == nil {
			continue
		}
		st := inspectNodeFaceRouting(n)
		maxW, maxH := placement.ElasticStretchBounds(orig.Width, orig.Height)

		tbRaw := max(st.rawCount[0], st.rawCount[1])
		lrRaw := max(st.rawCount[2], st.rawCount[3])
		tbCrowd := st.crowdedPairs[0] + st.crowdedPairs[1] + st.hiddenTerms[0] + st.hiddenTerms[1]
		lrCrowd := st.crowdedPairs[2] + st.crowdedPairs[3] + st.hiddenTerms[2] + st.hiddenTerms[3]
		tbProblem := tbCrowd > 0 || st.hasDiag[0] || st.hasDiag[1] || st.hasHighDet[0] || st.hasHighDet[1]
		lrProblem := lrCrowd > 0 || st.hasDiag[2] || st.hasDiag[3] || st.hasHighDet[2] || st.hasHighDet[3]

		// Feedback targets for axis-aware Pass-2 relayout. Never shrink a loaded
		// face below Pass 1's already-trimmed size (considerPrescaleTrim ran first).
		wantW := orig.Width
		wantH := orig.Height
		capW := math.Max(maxW, n.Width)
		capH := math.Max(maxH, n.Height)
		if n.DesiredWidth == nil {
			if n.Width > wantW {
				wantW = n.Width
			}
			if tbRaw >= 2 {
				wantW = math.Max(wantW, float64(tbRaw+1)*portPitch)
			}
			if tbCrowd > 0 {
				wantW = math.Max(wantW, n.Width+24)
			} else if tbProblem && tbRaw >= 2 {
				wantW = math.Max(wantW, n.Width+16)
			}
			wantW = math.Min(wantW, capW)
		}
		if n.DesiredHeight == nil {
			if n.Height > wantH {
				wantH = n.Height
			}
			if lrRaw >= 2 {
				lrNeed := float64(lrRaw+1) * portPitch
				if n.ShapeType() == shape.PACKAGE_TYPE || n.ShapeType() == shape.DOCUMENT_TYPE {
					lrNeed = math.Ceil(lrNeed / 0.80)
				}
				wantH = math.Max(wantH, lrNeed)
			}
			if lrCrowd > 0 {
				wantH = math.Max(wantH, math.Max(64, n.Height+22))
			} else if lrProblem && lrRaw >= 1 {
				wantH = math.Max(wantH, math.Max(60, n.Height+16))
			}
			if len(n.Edges) >= 3 && (tbProblem || lrProblem) && n.Height < 60 {
				wantH = math.Max(wantH, 60)
			}
			wantH = math.Min(wantH, capH)
		}
		if n.ShapeType() == shape.OVAL_TYPE && orig.Width >= orig.Height {
			if n.DesiredWidth != nil {
				wantH = math.Min(wantH, wantW)
			} else {
				wantW = math.Max(wantW, wantH)
			}
		}
		wantW = math.Ceil(wantW)
		wantH = math.Ceil(wantH)
		if wantW > n.Width+1.0 || wantH > n.Height+1.0 {
			anyFeedbackStretch = true
		}
		// Include all multi-edge stretchable leaves in feedbackCaps so Pass-2
		// PrescaleWithCaps preserves trimmed dimensions instead of re-inflating
		// them via blind Stage-1 degree prescaling.
		if len(n.Edges) >= 2 || math.Abs(wantW-n.Width) > 1.0 || math.Abs(wantH-n.Height) > 1.0 {
			feedbackCaps[n.ID] = placement.AxisPrescale{
				Width:        wantW,
				Height:       wantH,
				KeepFontSize: true,
			}
		}

		// In-place directional expansions for Candidate B.
		var exp engine.ElasticNodeExpansion
		if n.DesiredWidth == nil && wantW > n.Width+1.0 {
			extra := math.Min(wantW-n.Width, 48.0)
			exp.ExtendLeft = math.Max(exp.ExtendLeft, math.Floor(extra/2))
			exp.ExtendRight = math.Max(exp.ExtendRight, math.Ceil(extra/2))
		}
		if n.DesiredHeight == nil && wantH > n.Height+1.0 {
			extra := math.Min(wantH-n.Height, 44.0)
			exp.ExtendTop = math.Max(exp.ExtendTop, math.Floor(extra/2))
			exp.ExtendBottom = math.Max(exp.ExtendBottom, math.Ceil(extra/2))
		}

		// Also bridge near-miss straight tunnels toward bent or diagonal facing peers.
		x0, y0 := n.TopLeft.X, n.TopLeft.Y
		x1, y1 := x0+n.Width, y0+n.Height
		cx, cy := (x0+x1)/2, (y0+y1)/2
		for _, e := range n.Edges {
			if e.IsInvisible || e.IsLoop() || len(e.Points) < 2 {
				continue
			}
			isBentOrDiag := len(e.Points) >= 3
			if !isBentOrDiag && !e.IsCurve {
				a, b := e.Points[0], e.Points[1]
				if math.Abs(a.X-b.X) > 1.0 && math.Abs(a.Y-b.Y) > 1.0 {
					isBentOrDiag = true
				}
			}
			if !isBentOrDiag {
				continue
			}
			peer := n.Adjacent(e)
			if peer == nil || peer == n || peer.TopLeft == nil || peer.IsDescendantOf(n) || n.IsDescendantOf(peer) {
				continue
			}
			px0, py0 := peer.TopLeft.X, peer.TopLeft.Y
			px1, py1 := px0+peer.Width, py0+peer.Height
			pcx, pcy := (px0+px1)/2, (py0+py1)/2
			vertSep := py1 <= y0 || py0 >= y1
			horizSep := px1 <= x0 || px0 >= x1
			ovX := math.Min(x1, px1) - math.Max(x0, px0)
			ovY := math.Min(y1, py1) - math.Max(y0, py0)
			if vertSep && ovX < tunnelOverlap && ovX > -maxAlignReach && (!horizSep || -ovY > -ovX) && n.DesiredWidth == nil {
				need := tunnelOverlap - ovX
				if pcx < cx && px0 < x0 {
					ext := math.Min(need, x0-px0)
					if ext > 0 && ext <= maxAlignReach {
						exp.ExtendLeft = math.Max(exp.ExtendLeft, ext)
					}
				} else if pcx > cx && px1 > x1 {
					ext := math.Min(need, px1-x1)
					if ext > 0 && ext <= maxAlignReach {
						exp.ExtendRight = math.Max(exp.ExtendRight, ext)
					}
				}
			} else if horizSep && ovY < tunnelOverlap && ovY > -maxAlignReach && (!vertSep || -ovX > -ovY) && n.DesiredHeight == nil {
				need := tunnelOverlap - ovY
				if pcy < cy && py0 < y0 {
					ext := math.Min(need, y0-py0)
					if ext > 0 && ext <= maxAlignReach {
						exp.ExtendTop = math.Max(exp.ExtendTop, ext)
					}
				} else if pcy > cy && py1 > y1 {
					ext := math.Min(need, py1-y1)
					if ext > 0 && ext <= maxAlignReach {
						exp.ExtendBottom = math.Max(exp.ExtendBottom, ext)
					}
				}
			}
		}

		if busExp, ok := busExpansions[n.ID]; ok {
			exp.ExtendLeft = math.Max(exp.ExtendLeft, busExp.ExtendLeft)
			exp.ExtendRight = math.Max(exp.ExtendRight, busExp.ExtendRight)
			exp.ExtendTop = math.Max(exp.ExtendTop, busExp.ExtendTop)
			exp.ExtendBottom = math.Max(exp.ExtendBottom, busExp.ExtendBottom)
			exp.MaxWidth = math.Max(exp.MaxWidth, busExp.MaxWidth)
			exp.MaxHeight = math.Max(exp.MaxHeight, busExp.MaxHeight)
		}

		if exp.ExtendLeft+exp.ExtendRight >= 2 || exp.ExtendTop+exp.ExtendBottom >= 2 {
			inPlaceExpansions[n.ID] = exp
			if tbCrowd > 0 || lrCrowd > 0 {
				crowdedExpansions[n.ID] = exp
			}
		}
	}

	if cleanWithoutBus || !anyFeedbackStretch || !incumbent.elasticAllowRelayout ||
		(len(incumbent.graph.NodeToTree) > 0 && len(incumbent.graph.Directions) == 0) {
		feedbackCaps = nil
	}
	return &elasticPlan{
		before:   beforeSnap,
		measured: measuredByID,
		bus:      busExpansions,
		inPlace:  inPlaceExpansions,
		crowded:  crowdedExpansions,
		feedback: feedbackCaps,
		clean:    cleanWithoutBus,
		busy:     hasBusyMultiPortFace,
	}, nil
}

// considerElasticStretch runs a strictly quality-gated 4-step elastic routing
// ladder on stressed non-directed layouts:
//  0. Multi-port OVG reroute (0px node growth)
//  1. Label-safe corridor elastic stretch (0 container growth)
//  2. Routed-stress elastic stretch with 1D container-local sibling-push
//  3. Axis-aware Pass-2 feedback relayout (when allowRelayout permits)
//
// Clean layouts exit immediately with zero extra passes. Every candidate is
// accepted only if it preserves all safety invariants and strictly improves
// routing quality.
func considerElasticStretch(
	ctx context.Context,
	source *d2graph.Graph,
	input seedInput,
	incumbent seedResult,
) (seedResult, error) {
	return stretchWithPreview(ctx, source, input, incumbent, nil)
}

// The last job can be a complete layout. Start there, and return each
// borrowed worker as soon as its job finishes so another anchor can use
// it. The caller still compares results and handles errors in plan order.
func runStretchTrials(ctx context.Context, n int, shared *layoutgraph.Graph, run func(int)) bool {
	spare, _ := ctx.Value(anchorSpareKey{}).(*atomic.Int32)
	if spare == nil {
		return runParallelTrials(ctx, n, shared, run)
	}
	if !seedsRunConcurrently || n < 2 || layoutgraph.HasTransactionWorkGuard(ctx) {
		return false
	}
	shared.MarkSharedInput()
	var work sync.WaitGroup
	defer work.Wait()
	for i := n - 1; i >= 0; i-- {
		// Keep a job for the anchor's own worker. If a sibling releases a
		// slot while this worker is busy, the next job can still borrow it.
		if idle := spare.Load(); i > 0 && idle > 0 && spare.CompareAndSwap(idle, idle-1) {
			work.Go(func() {
				defer spare.Add(1)
				run(i)
			})
		} else {
			run(i)
		}
	}
	return true
}

func stretchWithPreview(ctx context.Context, source *d2graph.Graph, input seedInput, incumbent seedResult, preview *stretchPreview) (seedResult, error) {
	plan, err := planElasticStretch(ctx, input, incumbent)
	if err != nil {
		return seedResult{}, err
	}
	if plan == nil {
		return incumbent, nil
	}
	beforeSnap := plan.before
	best := incumbent
	bestSnap := beforeSnap

	evaluateCandidate := func(graph *layoutgraph.Graph) (seedResult, elasticQualitySnapshot, bool, error) {
		if graph == nil || graph == incumbent.graph {
			return incumbent, beforeSnap, false, nil
		}
		cand, err := evaluateSeedResult(ctx, input, graph)
		if err != nil {
			if isContextCancelErr(ctx, err) {
				return seedResult{}, elasticQualitySnapshot{}, false, err
			}
			return incumbent, beforeSnap, false, nil
		}
		cand.seed = incumbent.seed
		cand.horizontalSource = incumbent.horizontalSource
		cand.directionEligible = incumbent.directionEligible
		cand.staggeredHerd = incumbent.staggeredHerd
		cand.centeredBranches = incumbent.centeredBranches
		cand.elasticAllowRelayout = incumbent.elasticAllowRelayout
		cand.elasticDirected = incumbent.elasticDirected
		cand.elasticRefineRoutes = incumbent.elasticRefineRoutes
		cand.elasticTightGaps = incumbent.elasticTightGaps
		cand.elasticHerdRows = incumbent.elasticHerdRows
		cand.hierarchyOptions = incumbent.hierarchyOptions

		finished, err := finishSelectedLayout(ctx, source, input, cand, incumbent.elasticRefineRoutes)
		if err != nil {
			if isContextCancelErr(ctx, err) {
				return seedResult{}, elasticQualitySnapshot{}, false, err
			}
			return incumbent, beforeSnap, false, nil
		}
		cand, err = evaluateSeedResult(ctx, input, finished.graph)
		if err != nil {
			if isContextCancelErr(ctx, err) {
				return seedResult{}, elasticQualitySnapshot{}, false, err
			}
			return incumbent, beforeSnap, false, nil
		}
		cand.seed = incumbent.seed
		cand.horizontalSource = incumbent.horizontalSource
		cand.directionEligible = incumbent.directionEligible
		cand.staggeredHerd = incumbent.staggeredHerd
		cand.centeredBranches = finished.centeredBranches
		cand.elasticAllowRelayout = incumbent.elasticAllowRelayout
		cand.elasticDirected = incumbent.elasticDirected
		cand.elasticRefineRoutes = incumbent.elasticRefineRoutes
		cand.elasticTightGaps = incumbent.elasticTightGaps
		cand.elasticHerdRows = incumbent.elasticHerdRows
		cand.hierarchyOptions = incumbent.hierarchyOptions

		snap, err := snapshotElasticQuality(ctx, cand)
		if err != nil {
			if isContextCancelErr(ctx, err) {
				return seedResult{}, elasticQualitySnapshot{}, false, err
			}
			return incumbent, beforeSnap, false, nil
		}
		return cand, snap, true, nil
	}

	return refineSeedResult(ctx, incumbent, func() (seedResult, error) {
		candCtx := routing.WithElasticMultiPorts(ctx)

		type candidateJob func() (*layoutgraph.Graph, error)
		var jobsBuf [6]candidateJob
		jobs := jobsBuf[:0]

		// Candidate 0: Multi-port OVG reroute with 0px node growth.
		if !plan.clean && plan.busy {
			jobs = append(jobs, func() (*layoutgraph.Graph, error) {
				return engine.MultiPortRerouteCandidate(candCtx, incumbent.graph, incumbent.elasticDirected)
			})
		}

		// Candidate A: Label-safe corridor elastic stretch (0 container growth).
		if !plan.clean {
			jobs = append(jobs, func() (*layoutgraph.Graph, error) {
				return engine.CorridorStretchCandidate(candCtx, incumbent.graph, input.graph, incumbent.elasticDirected)
			})
		}

		// Candidate B: Routed-stress elastic stretch with 1D container sibling-push.
		candBExp := plan.inPlace
		if plan.clean {
			candBExp = plan.bus
		}
		if len(candBExp) > 0 {
			jobs = append(jobs, func() (*layoutgraph.Graph, error) {
				return engine.StretchElasticCandidate(candCtx, incumbent.graph, input.graph, candBExp, incumbent.elasticDirected)
			})
		}

		// Candidate B2: Isolated bus-bar stretch when combined expansions did not
		// apply cleanly (prevents an unrelated hub stretch from blocking a bus bar).
		if !plan.clean && len(plan.bus) > 0 && len(candBExp) > len(plan.bus) {
			jobs = append(jobs, func() (*layoutgraph.Graph, error) {
				return engine.StretchElasticCandidate(candCtx, incumbent.graph, input.graph, plan.bus, incumbent.elasticDirected)
			})
		}

		// Candidate B3: Isolated crowded/hidden-terminal stretch when combined
		// expansions did not improve (prevents speculative high-detour stretches
		// on uncrowded leaves from introducing crossings and blocking hub relief).
		if !plan.clean && len(plan.crowded) > 0 && len(candBExp) > len(plan.crowded) {
			jobs = append(jobs, func() (*layoutgraph.Graph, error) {
				return engine.StretchElasticCandidate(candCtx, incumbent.graph, input.graph, plan.crowded, incumbent.elasticDirected)
			})
		}

		// Candidate C: Routing-driven axis-aware Pass-2 relayout.
		if plan.feedback != nil {
			jobs = append(jobs, func() (*layoutgraph.Graph, error) {
				if g := preview.result(incumbent.seed, plan.feedback); g != nil {
					return g, nil
				}
				return engine.Layout(candCtx, input.graph, engine.LayoutOptions{Seed: incumbent.seed, PrescaleCaps: plan.feedback})
			})
		}

		if len(jobs) > 0 {
			if err := ctx.Err(); err != nil {
				return seedResult{}, err
			}
			type candidateOutcome struct {
				cand      seedResult
				snap      elasticQualitySnapshot
				valid     bool
				cancelErr error
				panicked  bool
				panicVal  any
			}
			var outcomes [6]candidateOutcome
			runOne := func(i int) {
				defer func() {
					if r := recover(); r != nil {
						outcomes[i].panicked = true
						outcomes[i].panicVal = r
					}
				}()
				if err := ctx.Err(); err != nil {
					outcomes[i].cancelErr = err
					return
				}
				graph, err := jobs[i]()
				if err != nil {
					if isContextCancelErr(ctx, err) {
						outcomes[i].cancelErr = err
					}
					return
				}
				cand, snap, valid, evalErr := evaluateCandidate(graph)
				if evalErr != nil {
					outcomes[i].cancelErr = evalErr
					return
				}
				outcomes[i].cand = cand
				outcomes[i].snap = snap
				outcomes[i].valid = valid
			}
			if !runStretchTrials(candCtx, len(jobs), incumbent.graph, runOne) {
				for i := range jobs {
					runOne(i)
					if outcomes[i].panicked || outcomes[i].cancelErr != nil {
						break
					}
				}
			}
			for i := range jobs {
				o := &outcomes[i]
				if o.panicked {
					panic(o.panicVal)
				}
				if o.cancelErr != nil {
					return seedResult{}, o.cancelErr
				}
				if o.valid && elasticStretchImproves(beforeSnap.area, bestSnap, o.snap) {
					best, bestSnap = o.cand, o.snap
				}
			}
		}
		// If an earlier candidate (such as Pass-2 relayout Candidate C) won and
		// opened a fresh shared-side bus-bar opportunity, apply one bounded
		// in-place bus-bar stretch on best before returning.
		if best.graph != incumbent.graph {
			if postBus := collectBusBarExpansions(best.graph, plan.measured); len(postBus) > 0 {
				graphBus, errBus := engine.StretchElasticCandidate(candCtx, best.graph, input.graph, postBus, incumbent.elasticDirected)
				if errBus != nil {
					if isContextCancelErr(ctx, errBus) {
						return seedResult{}, errBus
					}
				} else if graphBus != nil && graphBus != best.graph {
					candBus, snapBus, validBus, evalErrBus := evaluateCandidate(graphBus)
					if evalErrBus != nil {
						return seedResult{}, evalErrBus
					}
					if validBus && elasticStretchImproves(beforeSnap.area, bestSnap, snapBus) {
						best, bestSnap = candBus, snapBus
					}
				}
			}
		}
		return best, nil
	})
}

func collectBusBarExpansions(
	g *layoutgraph.Graph,
	measuredByID map[layoutgraph.EntityID]*layoutgraph.Node,
) map[layoutgraph.EntityID]engine.ElasticNodeExpansion {
	out := make(map[layoutgraph.EntityID]engine.ElasticNodeExpansion)
	if g == nil {
		return out
	}
	for _, n := range g.Nodes {
		if n == nil || n.IsContainer() || n.TopLeft == nil || len(n.Edges) < 3 {
			continue
		}
		if !placement.IsElasticStretchable(n) || n.Hierarchy != nil {
			continue
		}
		if (g.NodeToTree != nil && g.NodeToTree[n] != nil) || g.IsTreeSentinel(n) {
			continue
		}
		if orig := measuredByID[n.ID]; orig != nil {
			if exp, ok := computeBusBarExpansion(n, orig); ok {
				out[n.ID] = exp
			}
		}
	}
	return out
}

// computeBusBarExpansion detects plain leaf nodes that act as shared-side bus
// bars (>=3 visible non-loop edges all connecting to peers strictly on one
// cardinal side, with at least one bent route whose straight drop misses the
// node's edge) and proposes a bounded in-place expansion to catch those drops
// as straight parallel lines.
func computeBusBarExpansion(n, orig *layoutgraph.Node) (engine.ElasticNodeExpansion, bool) {
	if n == nil || orig == nil || n.TopLeft == nil || n.Shape == nil || !n.Shape.IsRectangular() {
		return engine.ElasticNodeExpansion{}, false
	}
	x0, y0 := n.TopLeft.X, n.TopLeft.Y
	x1, y1 := x0+n.Width, y0+n.Height
	allAbove, allBelow, allLeft, allRight := true, true, true, true
	visCount := 0
	bentCount := 0
	const (
		margin        = 28.0
		tunnelOverlap = 44.0
	)
	minTargetX, maxTargetX := math.Inf(1), math.Inf(-1)
	minTargetY, maxTargetY := math.Inf(1), math.Inf(-1)

	for _, e := range n.Edges {
		if e == nil || e.IsInvisible || e.IsLoop() || len(e.Points) < 2 {
			continue
		}
		peer := n.Adjacent(e)
		if peer == nil || peer == n || peer.TopLeft == nil || peer.IsDescendantOf(n) || n.IsDescendantOf(peer) {
			continue
		}
		visCount++
		if len(e.Points) >= 3 {
			bentCount++
		}
		// When n is inside a container that does not enclose peer, check the
		// cardinal side against n's highest non-enclosing container as well so
		// leaves in side-by-side containers are never misclassified as bus bars.
		sx0, sy0, sx1, sy1 := x0, y0, x1, y1
		for anc := n.Container; anc != nil && !peer.IsDescendantOf(anc); anc = anc.Container {
			if anc.TopLeft != nil {
				sx0, sy0 = anc.TopLeft.X, anc.TopLeft.Y
				sx1, sy1 = sx0+anc.Width, sy0+anc.Height
			}
		}
		px0, py0 := peer.TopLeft.X, peer.TopLeft.Y
		px1, py1 := px0+peer.Width, py0+peer.Height
		if py1 > y0+1 || py1 > sy0+1 {
			allAbove = false
		}
		if py0 < y1-1 || py0 < sy1-1 {
			allBelow = false
		}
		if px1 > x0+1 || px1 > sx0+1 {
			allLeft = false
		}
		if px0 < x1-1 || px0 < sx1-1 {
			allRight = false
		}
		// Use the route's departure point on the peer side as the straight drop
		// coordinate, and ensure at least tunnelOverlap overlap with each peer so
		// buildTunnels can actually construct a 0-bend straight tunnel.
		peerPt := e.Points[0]
		if e.From == n {
			peerPt = e.Points[len(e.Points)-1]
		}
		if peerPt != nil {
			minTargetX = math.Min(minTargetX, peerPt.X-margin)
			maxTargetX = math.Max(maxTargetX, peerPt.X+margin)
			minTargetY = math.Min(minTargetY, peerPt.Y-margin)
			maxTargetY = math.Max(maxTargetY, peerPt.Y+margin)
		}
		if px0 < x0 {
			minTargetX = math.Min(minTargetX, math.Max(px0, px1-tunnelOverlap))
		}
		if px1 > x1 {
			maxTargetX = math.Max(maxTargetX, math.Min(px1, px0+tunnelOverlap))
		}
		if py0 < y0 {
			minTargetY = math.Min(minTargetY, math.Max(py0, py1-tunnelOverlap))
		}
		if py1 > y1 {
			maxTargetY = math.Max(maxTargetY, math.Min(py1, py0+tunnelOverlap))
		}
	}
	if visCount < 3 || bentCount == 0 {
		return engine.ElasticNodeExpansion{}, false
	}

	var exp engine.ElasticNodeExpansion
	if (allAbove || allBelow) && n.DesiredWidth == nil && !math.IsInf(minTargetX, 0) {
		maxBusW := math.Ceil(math.Min(orig.Width*3.2, orig.Width+360))
		if needL := x0 - minTargetX; needL > 2 {
			exp.ExtendLeft = math.Ceil(needL)
		}
		if needR := maxTargetX - x1; needR > 2 {
			exp.ExtendRight = math.Ceil(needR)
		}
		if exp.ExtendLeft+exp.ExtendRight >= 2 && n.Width+exp.ExtendLeft+exp.ExtendRight <= maxBusW {
			exp.MaxWidth = maxBusW
			return exp, true
		}
	}
	if (allLeft || allRight) && n.DesiredHeight == nil && !math.IsInf(minTargetY, 0) {
		maxBusH := math.Ceil(math.Min(orig.Height*3.2, orig.Height+240))
		if needT := y0 - minTargetY; needT > 2 {
			exp.ExtendTop = math.Ceil(needT)
		}
		if needB := maxTargetY - y1; needB > 2 {
			exp.ExtendBottom = math.Ceil(needB)
		}
		if exp.ExtendTop+exp.ExtendBottom >= 2 && n.Height+exp.ExtendTop+exp.ExtendBottom <= maxBusH {
			exp.MaxHeight = maxBusH
			return exp, true
		}
	}
	return engine.ElasticNodeExpansion{}, false
}
