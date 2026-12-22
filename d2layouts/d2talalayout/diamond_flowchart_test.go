package d2talalayout_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2target"
)

type diamondCornerHit struct {
	edgeID string
	corner string
	dist   float64
}

func diamondCorners(s d2target.Shape) [4]struct {
	name string
	x, y float64
} {
	x := float64(s.Pos.X)
	y := float64(s.Pos.Y)
	w := float64(s.Width)
	h := float64(s.Height)
	return [4]struct {
		name string
		x, y float64
	}{
		{"T", x + w/2, y},
		{"L", x, y + h/2},
		{"B", x + w/2, y + h},
		{"R", x + w, y + h/2},
	}
}

func assertAllDiamondAttachmentsOnCorners(t *testing.T, d *d2target.Diagram) map[string][]diamondCornerHit {
	t.Helper()
	shapes := shapeMap(d)
	hitsByDiamond := make(map[string][]diamondCornerHit)
	const cornerTol = 6.0

	checkEndpoint := func(nodeID, edgeID string, ptX, ptY float64) {
		s, ok := shapes[nodeID]
		if !ok || s.Type != d2target.ShapeDiamond {
			return
		}
		corners := diamondCorners(s)
		bestName := ""
		bestDist := math.Inf(1)
		for _, c := range corners {
			dist := math.Hypot(ptX-c.x, ptY-c.y)
			if dist < bestDist {
				bestDist = dist
				bestName = c.name
			}
		}
		if bestDist > cornerTol {
			t.Fatalf("edge %q attached to diamond %q at (%.1f, %.1f), %.1fpx away from nearest corner %s (want <= %.1fpx)",
				edgeID, nodeID, ptX, ptY, bestDist, bestName, cornerTol)
		}
		hitsByDiamond[nodeID] = append(hitsByDiamond[nodeID], diamondCornerHit{
			edgeID: edgeID,
			corner: bestName,
			dist:   bestDist,
		})
	}

	for _, c := range d.Connections {
		if len(c.Route) < 2 {
			continue
		}
		first := c.Route[0]
		last := c.Route[len(c.Route)-1]
		checkEndpoint(c.Src, c.ID, first.X, first.Y)
		checkEndpoint(c.Dst, c.ID, last.X, last.Y)
	}
	return hitsByDiamond
}

func TestDiamondFlowchartsAttachOnCornersAndAlign(t *testing.T) {
	const flowchartBody = `
start: Start Request { shape: oval }
auth: Authenticated? { shape: diamond }
login: Redirect Login
parse: Parse Payload
valid: Schema Valid? { shape: diamond }
err400: Return 400 Bad Request
rate: Rate Limit OK? { shape: diamond }
err429: Return 429 Too Many
exec: Execute Transaction
ok: Committed? { shape: diamond }
retry: Retry Backoff
err500: Return 500 Error
audit: Write Audit Log
done: Return 200 OK { shape: oval }

start -> auth
auth -> login: No
login -> start: Re-submit
auth -> parse: Yes
parse -> valid
valid -> err400: Invalid
valid -> rate: Valid
rate -> err429: Exceeded
rate -> exec: Allowed
exec -> ok
ok -> retry: Transient Error
retry -> exec: Retry (<3)
retry -> err500: Max Retries
ok -> audit: Yes
audit -> done
`

	for _, tc := range []struct {
		name       string
		prefix     string
		checkSpine bool
	}{
		{name: "undirected", prefix: ""},
		{name: "down", prefix: "direction: down\n", checkSpine: true},
		{name: "up", prefix: "direction: up\n", checkSpine: true},
		{name: "right", prefix: "direction: right\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := compileRoutingDiagram(t, testLogCtx(t), tc.prefix+flowchartBody, 0, nil)
			hits := assertAllDiamondAttachmentsOnCorners(t, d)
			for _, id := range []string{"auth", "valid", "rate", "ok"} {
				if len(hits[id]) != 3 {
					t.Fatalf("%s: diamond %s has %d attachments, want 3", tc.name, id, len(hits[id]))
				}
				seen := make(map[string]bool)
				for _, h := range hits[id] {
					if seen[h.corner] {
						t.Fatalf("%s: diamond %s shares corner %s across multiple edges (%+v)", tc.name, id, h.corner, hits[id])
					}
					seen[h.corner] = true
				}
			}
			if tc.checkSpine {
				shapes := shapeMap(d)
				spineX, _ := shapeCenter(shapes["auth"])
				for _, id := range []string{"start", "parse", "valid", "rate", "exec", "ok", "audit", "done"} {
					cx, _ := shapeCenter(shapes[id])
					if math.Abs(cx-spineX) > 2.0 {
						t.Fatalf("%s: spine node %s center X = %.1f, want aligned with auth (%.1f)", tc.name, id, cx, spineX)
					}
				}
			}
		})
	}
}

func TestDiamondSymmetricForksAndFourWayFan(t *testing.T) {
	const ifElse = `
start: Start { shape: oval }
check: Valid Input? { shape: diamond }
yes_box: Process Data
no_box: Show Error
done: Finish { shape: oval }

start -> check
check -> yes_box: Yes
check -> no_box: No
yes_box -> done
no_box -> done
`

	for _, tc := range []struct {
		dir       string
		wantPairA string
		wantPairB string
	}{
		{"down", "L", "R"},
		{"up", "L", "R"},
		{"right", "T", "B"},
		{"left", "T", "B"},
		{"", "L", "R"},
	} {
		name := tc.dir
		if name == "" {
			name = "undirected"
		}
		t.Run("if_else_"+name, func(t *testing.T) {
			src := ifElse
			if tc.dir != "" {
				src = "direction: " + tc.dir + "\n" + ifElse
			}
			d := compileRoutingDiagram(t, testLogCtx(t), src, 0, nil)
			hits := assertAllDiamondAttachmentsOnCorners(t, d)
			outCorners := map[string]bool{}
			for _, c := range d.Connections {
				if c.Src != "check" {
					continue
				}
				for _, h := range hits["check"] {
					if h.edgeID == c.ID {
						outCorners[h.corner] = true
					}
				}
			}
			if !outCorners[tc.wantPairA] || !outCorners[tc.wantPairB] {
				t.Fatalf("dir=%s: outgoing diamond corners = %v, want {%s, %s}", name, outCorners, tc.wantPairA, tc.wantPairB)
			}
		})
	}

	t.Run("4way_uses_all_four_distinct_corners", func(t *testing.T) {
		const src = `
direction: down
req: Incoming Request
router: Route By Method { shape: diamond }
get: Handle GET
post: Handle POST
del: Handle DELETE
req -> router
router -> get: GET
router -> post: POST
router -> del: DELETE
`
		d := compileRoutingDiagram(t, testLogCtx(t), src, 1, nil)
		hits := assertAllDiamondAttachmentsOnCorners(t, d)
		corners := map[string]bool{}
		for _, h := range hits["router"] {
			corners[h.corner] = true
		}
		if len(corners) != 4 {
			t.Fatalf("expected 4-way diamond to use all 4 distinct corners, got %v", corners)
		}
	})

	t.Run("merge_reserves_perpendicular_decision_corners", func(t *testing.T) {
		const src = `
direction: down
web: Web Traffic
api: API Traffic
check: Rate Limit OK? { shape: diamond }
err: 429 Error
ok: Backend
web -> check
api -> check
check -> err: Reject
check -> ok: Pass
`
		d := compileRoutingDiagram(t, testLogCtx(t), src, 1, nil)
		hits := assertAllDiamondAttachmentsOnCorners(t, d)
		outCorners := map[string]bool{}
		inCorners := map[string]bool{}
		for _, c := range d.Connections {
			for _, h := range hits["check"] {
				if h.edgeID != c.ID {
					continue
				}
				if c.Src == "check" {
					outCorners[h.corner] = true
				}
				if c.Dst == "check" {
					inCorners[h.corner] = true
				}
			}
		}
		if !outCorners["L"] || !outCorners["R"] {
			t.Fatalf("expected Reject/Pass on Left & Right corners, got %v", outCorners)
		}
		if !inCorners["T"] || len(inCorners) != 1 {
			t.Fatalf("expected Web/API to merge on Top corner, got %v", inCorners)
		}
	})
}

// A cluster gives placement a single target for several edges. A diamond
// with a free corner for each neighbor can connect straight to every one.
func TestDiamondBranchesUseSeparateCorners(t *testing.T) {
	for _, tc := range []struct {
		name, source string
	}{
		{"fork", `
start -> d
d: Ready? {shape: diamond}
d -> publish: Yes
d -> revise: No
`},
		{"join", `
a -> d: Credit
b -> d: Cash
d: Paid? {shape: diamond}
d -> ship
`},
		{"four neighbors", `
d.shape: diamond
d -> north
d -> east
d -> south
d -> west
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			diagram := compileDefaultMode(t, tc.source)
			if bends := routeBends(diagram); bends != 0 {
				t.Fatalf("got %d bends, want straight connections", bends)
			}
			seen := make(map[string]bool)
			for _, hit := range assertAllDiamondAttachmentsOnCorners(t, diagram)["d"] {
				seen[hit.corner] = true
			}
			if len(seen) != len(diagram.Connections) {
				t.Fatalf("got corners %v for %d connections, want a distinct corner for each", seen, len(diagram.Connections))
			}
		})
	}
}
