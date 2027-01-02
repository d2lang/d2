# TALA architecture

TALA is a D2 layout and edge-routing engine. Its public API follows the other
packages under `d2layouts`: options plus layout and routing entry points. TALA
keeps seed coordination, scoring, its mutable layout graph, and its algorithms
private so they can evolve without becoming part of D2's API.

## Boundaries

The runtime is divided by concrete layout-engine responsibilities:

1. `d2talalayout` validates options and translates a D2 graph into TALA's graph
   representation.
2. An explicit hierarchy can use one private graph for ranking and routing.
   The general search starts each seed on an independent clone and scores
   completed candidates after routing and labeling.
3. The adapter validates the selected graph and commits its geometry
   and routes to the original D2 graph.
4. `nodeshape` owns TALA's shape-specific port and label-position policy on top
   of D2's shared geometric shape implementations.

The source tree enforces that direction with Go's `internal` mechanism:

```text
d2layouts/d2talalayout/
  *.go                   D2 translation and public layout adapter
  internal/engine/       ordered layout pipeline and stage orchestration
  internal/layoutgraph/  graph, node, edge, topology, and shared geometry
  internal/graphbounds/  work-accounted node-set and fixed-origin bounds
  internal/grouping/     cluster and sequence discovery and lifecycle
  internal/proximity/    near, hub, and herd relationships
  internal/trees/        tree discovery, preprocessing, and placement
  internal/hierarchy/    DAG discovery, ranking, and layered placement
    channels/            joint rank ordering and routing for explicit hierarchies
  internal/placement/    general node placement and refinement
  internal/placementcost/ candidate-geometry objective functions
  internal/packing/      disconnected-component and container packing
  internal/loops/        self-edge routes and their reserved extents
  internal/routing/      visibility graphs, path search, and route cleanup
  internal/labeling/     node, icon, edge, and arrowhead-label placement
  internal/quality/      completed-layout scoring
  internal/graphjson/    graph fixture representation and reconstruction
  internal/nodeshape/    TALA port and label-position behavior by shape
  internal/labelgeom/    renderer-exact arrowhead-label geometry
  internal/limits/       shared work budgets and checked arithmetic
  internal/invariant/    shared invariant-error classification
  internal/typedpool/    typed object-pool helper
  internal/testdata/     shared layout, routing, fuzz, and benchmark fixtures
```

The layout package may import internal TALA packages. Packages outside
`d2layouts/d2talalayout` use only the public layout adapter; the Go compiler
rejects direct access to internal types.

```text
D2 graph -> adapter -> TALA graph -> explicit hierarchy -> selected graph
                                  -> direct in-memory clone per seed
                                     -> discover layout structures
                                     -> place + pack nodes
                                     -> route edges + place labels
                                     -> validate + score -> selected graph

selected graph -> adapter validation -> patch original D2 graph
```

## Explicit hierarchies

When the board requests `layout: hierarchical`, the adapter tries
`engine.LayoutChannels` before the seed search. A synthetic root used to
lay out a grid cell or a detached panel inherits the choice through
`nestedhints`. An explicit local layout can override it. Independent
boards, including layers, choose their own layout.

The channel solver owns one private translation. It orders siblings using
the ports of the actual connected children. A long connection has a temporary
cell at each intermediate rank. Ordering those cells together with the nodes
lets a connection pass between containers. The solver reserves the space
for turns and captions before it places the next rank. Different directions
use separate drawings joined at the enclosing frame. See
[`hierarchy/channels`](internal/hierarchy/channels/doc.go) for the stages.

The first configured seed supplies step grouping. The adapter checks any
consumed step edges against the original measurements. Competing handoff
and parallel stage layouts still go through candidate scoring. The selected
drawing uses the usual validation and atomic patch. A declined placement
discards all private geometry and uses the general search on the original
input. Cancellation and work limit errors propagate to the caller.

## Package rules

- TALA's `Graph`, `Node`, and `Edge` are layout-engine records, not aliases or
  wrappers around `d2graph` types. TALA temporarily removes and reconnects
  entities, creates synthetic placement nodes, and runs seeds independently;
  those operations must not mutate D2's compiler graph.
- The graph records and their invariant-preserving topology mutations stay
  together. Splitting node and edge types into separate packages would create
  cycles or ID-based indirection without adding a useful boundary.
- Runtime cloning is an explicit `layoutgraph.Clone` operation. It copies graph
  ownership and topology directly, without routing ordinary layout work
  through a serialized representation. Raw graph conversion remains an
  explicit `graphjson` operation used by fixtures and developer tooling.
- An algorithm moves into its own package only when that package owns a
  recognizable layout domain and has a one-way dependency on lower-level
  state. Do not introduce generic `model`, `common`, or callback-heavy adapter
  packages merely to move files.
- Packages name their actual dependencies. The engine does not re-export graph
  or algorithm symbols, and graph transactions share the concrete
  `limits.WorkGuard` instead of forwarding through package-local guard layers.
- Reuse D2 leaf value types such as geometry, label positions, and base shapes
  when their semantics are identical. Do not reuse broader D2 graph or style
  records when TALA needs different ownership or only a small subset of them.

The dependency direction is from shared geometry and graph state toward layout
algorithms, then toward the engine pipeline. `graphbounds` owns the exact
work-accounted node-set bounds shared by packing and routing; it depends on
`layoutgraph`, while neither shared package depends on a layout algorithm.
Algorithm packages do not read or write serialized `graphjson` records.
Packing owns disconnected-subgraph arrangement. The few sibling
dependencies describe concrete layout work: placement uses grouping, labeling,
loops, packing, proximity, and trees; routing uses hierarchy, labeling, and
loops; quality uses labeling. Other algorithm packages depend only on lower
graph, geometry, resource, and shape packages.

`placementcost` owns the objective functions used to compare candidate node
geometry. It depends only on graph state and lower geometry, invariant, and
pooling leaves; only `placement` imports it. Placement keeps ownership of
mutations and search strategy, while the graph retains ownership of the score
cache.

`engine` exports only the internal layout operation and its layout-specific
options; the pipeline, stages, snapshots, and timings remain private
implementation.
Layout-algorithm packages never import `engine`. The package-boundary test
enforces this direction and also prevents D2 compiler and renderer records from
leaking into the TALA graph. The narrow `labelgeom` leaf is the deliberate
exception for renderer-exact arrowhead-label geometry; it accepts geometric
values rather than graph records.

## Ownership and mutation

- A caller's D2 graph is mutated only after a completed graph has been
  validated and selected.
- Every seed exclusively owns its mutable TALA graph. Graphs are not shared by
  concurrent layout attempts.
- Cancellation or failure before the final commit leaves the caller's D2 graph
  unchanged.
- Internal seed results own their memory and cannot mutate another attempt
  through aliases.
- Speculative geometry changes restore their complete prior state unless they
  are explicitly accepted. Topology changes are built and validated before
  they replace live state.

## Context and errors

- Public operations and expensive internal operations accept a context.
- Cancellation is cooperative. An engine attempt must stop promptly after
  `ctx.Done()` is closed.
- Context errors remain standard `context.Canceled` or
  `context.DeadlineExceeded` causes wrapped with operation context.
- Speculative candidate rejections are owned by `layoutgraph`; invariant
  failures wrap `invariant.ErrViolation`.
- Errors wrap their causes, so callers can classify them with `errors.Is`.
- Invalid input returns an error. Panics are reserved for impossible programmer
  invariants and are recovered only at a public or goroutine trust boundary.
- The engine does not log diagram data or include stack traces in ordinary
  returned errors.

## Determinism

A graph, options, and seed define a layout attempt. Any map iteration that
affects a decision must be converted to a stable ordering.
Concurrency may change execution time, but it must not change the result.
Completed attempts are ordered by exact penalty, then area; exact ties favor
the later configured seed. Approximate pairwise ties would make that ordering
nontransitive and allow completion order to affect selection.

The number of requested seeds and the number executed concurrently are
separate policies. The public adapter coordinates attempts locally, while one
internal engine run always represents one seed.

For eligible orthogonal layouts the first two configured seeds run to
completion. After the first alignment, a later seed compares its straight
line crossings, distances between boxes and possible bends with the same
measurements from those two placements. It can stop before gap normalization
only when the estimates show a clear disadvantage and both completed
reference drawings confirm a lead. A failed reference, an ambiguous preview
or a reference with a shape or text conflict keeps the candidate in play.
This is a heuristic. A skipped seed cannot win the later comparison or be
chosen for a second placement. The reference pair is fixed by configuration
order, so a single worker and a parallel search use the same evidence.

In the general engine, hierarchy ranking is deterministic and uses no
placement randomness. `hierarchy/rank_graph.go` validates and indexes a connected simple DAG,
`hierarchy/rank_simplex.go` solves its ranking objective, and `hierarchy/rank.go`
owns the contract and final primal/dual comparison. Keeping those
responsibilities separate makes the mathematical solver replaceable without
coupling graph validation or hierarchy placement to a particular algorithm.

The ranker minimizes the weighted sum of directed edge spans, with every edge
spanning at least one level. It uses the graphical network-simplex method:
longest-path feasible ranks, a tight spanning tree, and minimum-slack exchanges
for negative-cut tree edges. Stable node and edge IDs define every tie. Bland's
smallest-index pivot rule makes degenerate zero-shift exchanges finite without
a topology-independent pivot cap. The shared optimization guard provides the
work bound and cancellation polling instead.

At termination, the nonnegative final tree cuts define the unique tree-supported
dual flow for the authored edge-weight balances. The ranker checks those node
balances and compares the dual value with an independently computed primal
weighted-span objective. Checked integer arithmetic, compact adjacency storage,
stable entity ordering, context polling, and aggregate work accounting keep the
result portable to D2's native and WASM targets.

When several rankings have the same minimum cost, the stable pivot choices
select a reproducible starting point. A later pass can move nodes as late as
possible within the same height. Edges carrying positive certified dual flow
must remain tight. The remaining edge slacks bound how far nodes may move.
The adapter can try this second optimum when a long forward edge doubles
back. It accepts the alternative when the routed result cuts both backward
travel and normalized wire length while passing the drawing checks.

The formulation follows Gansner, Koutsofios, North, and Vo's
[DAG ranking model](https://graphviz.org/documentation/TSE93.pdf). Degenerate
pivots use Bland's finite rule from
[New Finite Pivoting Rules for the Simplex Method](https://doi.org/10.1287/moor.2.2.103).
These are algorithmic references; the Go implementation is original to TALA.

## Drawing hierarchies

Cycle orientation considers the edges that enter and leave a strongly
connected component. This lets a path retain its reading direction through
a feedback loop. During crossing minimization, exchanging nodes on two
consecutive ranks together can preserve the order of their connecting edges
and remove crossings on the neighboring ranks. Small hierarchies can also
try a sweep from the other end. The selection uses crossings in the routed
drawing, where ports and bends determine what a reader sees. A scope the
author ranked with `layout: hierarchical` gets a trial of both without the
budget: when they find an order with fewer crossings between its ranks than
the single sweep, the selected seed is finished in both orders and the
finished drawing that scores better is kept. Comparing as first placed would
miss what the later passes make of each order.

Undirected and two-way connections give the ranker no direction. They follow
a topological order of the arrows whose ties fall to the stable IDs. When a
component has such a connection, discovery also ranks it with them pointed
along the order that takes the longest chain of arrows first, and keeps that
ranking when its weighted span is smaller. A two-way link between the first
two steps of a flow then leaves the head of the flow instead of pushing the
whole flow a rank down. Automatic discovery needs a shape where the arrows
start and one where they end, and such a link takes that role from both of its
ends. A flow that has none only because of such links is ranked in a trial
after the seed search.

The compact placement tries reducing rank gaps while keeping the lateral
corridors intact. It can then tighten gaps between neighboring leaves and
estimate how many transverse tracks occupy each part of a planar, unlabeled
strip. Disjoint runs can share space. The resulting orthogonal drawing must
pass the same crossing, clearance and occlusion checks. If a smaller placement
eliminates a crossing but shares a provisional arrowhead, the engine can retain
it until both alternatives have finished routing. It checks the final arrowheads
and obstructions before selecting the replacement.

For rectangular boxes, the visibility solver chooses box positions and
straight wire coordinates together. When a wire skips a rank it needs a
clear interval at each intervening row. The incumbent route supplies an
initial choice of which side of those boxes to pass. Measured text supplies
the basic box dimensions. Width or height along a face can grow to fit its
ports and captions. The adapter places the labels and checks for obstructed
wires, overprinted text, hidden markers, crossings, area and wire length.

The solver first tries both row orders at the measured sizes, including space
needed for port separation. If both fail, adjacent leaves with a single port
provide a lower bound on the width needed at a fork or join. A flexible box
can grow by up to one short side to cover that span. The full visibility solve
must then produce an unobstructed drawing with straight wires.

A nested hierarchy is laid out from the leaves up. Each connection contributes
precedence between two child blocks in their lowest common enclosing scope.
The outer layout can then position each measured frame as a unit while its
contents retain their internal reading direction. Within a scope, children
joined by connections form groups. Each group is ranked on its own, and the
groups are placed side by side across the flow. A child connected to none of
its siblings has no rank. It takes a place beside the groups when one of its
connections leaves the scope. Otherwise it goes to a compact grid beside the
groups. In a vertical flow, the grid goes in rows under groups that are wider
than tall, unless a connection joins their bottom rank to a shape outside the
scope. The ranked placement lines up the children of a group by their middles.
When a connection reaches a shape inside a frame away from the frame's middle
across the flow, the children are then moved across the flow toward the shapes
they connect to, so that those connections run straight where they can. A
connection pulls a child this way only between neighboring ranks, and only when
nothing stands in its way: no other shape inside either child, no label outside
or on the border of the shapes it joins, and no icon outside them. The children
are lined up in passes, each by their connections to the ranks on one side, the
last by all of them. A child that a pass lines up by none of its connections
gives way to
those that line up. Otherwise the pass leaves a child where it is when the
child is an end of any other connection, or when its connections in that pass
pull it to different places, or to one no more than half a pixel away, and a
child left there is not pushed by the others. When lining up moves a child, the
ranked placement as it is takes another trial from the shared allowance, and
each candidate must beat the incumbent; if only one does, it is kept. When both
do, the lined-up one is kept unless it adds a defect, a crossing or a self-loop
through another shape, has longer wire, runs fewer connections forward, or
scores worse on bends, diagonal segments, crossings and label placement taken
together: the score does not count the connections it runs into the middles of
their shapes. With only one trial left, only the ranked placement is tried. The
spacing keeps room for the self-loops of each child and, except between ranks,
for its outside label and 3D or multiple decoration. An icon outside a child
keeps its room between ranks too, and a frame is fitted around the outside
icons the source places; the frame's padding holds the icons the labels pass
places. Shapes may have icons, but other decorations the router cannot see,
such as rounded corners, badges and shadows, keep the ordinary layout. If a
rerouted loop still runs through another shape, the ordinary layout is kept.
When a scope is laid out again, the near hints and clusters that the ordinary
placement derived inside it are dropped, and those elsewhere are kept. A near
written anywhere in the source keeps the ordinary layout for the whole diagram.
The channel router aligns compatible ports across frames. It can also give
unrelated connections separate tracks when a shared segment would suggest a
junction. A single crossing is sometimes easier to read than a stretch of
coincident wire.
The nested drawing must not raise the count of crossings between visible
connections, which also takes in some places where one route touches another,
such as the ends of a stretch of coincident wire. Within that count, it may
turn such touches into crossings that lie inside a straight segment of each
route only when, for each one, a pair of unrelated connections stops sharing a
stretch and both the drawing and its wire get smaller. It must also add no
defect and run at least as many connections forward. It then replaces the
ordinary one when it runs more of them forward, separates the ends of more of
them along the flow in a smaller drawing, scores better, or is smaller without
more wire. Running more forward or separating more ends may score worse on
bends, diagonal segments, crossings and label placement taken together only
when the source declares a direction: a written direction or `layout: hierarchical`
on the diagram or on a container. Forward is down unless a written direction
says otherwise, and a hierarchy that TALA picks on its own declares none.

Directed stages whose leaves are independent inside each frame can share rows
across frame boundaries. The placement orders adjacent leaves by crossings
and distance, then slides ports within the overlap between facing boxes. A
second trial can extend a flexible leaf within its row by up to one short
side. Each enlarged box must gain a straight connection relative to the
aligned drawing at the previous sizes. The candidate must also reduce bends
and routing cost without increasing drawing area or crossings.

The router considers each ranked fork or join as a group. It first looks for
compact routes with separate ports, then tries to keep an arrowhead’s width
between each attachment and the nearest corner. On a short face the
midpoint gives the largest possible clearance. Facing boxes can share a
straight line through the interiors of both faces. When the preferred port
falls outside that interval, bisecting the overlap balances the two corner
clearances. A narrow overlap can justify a side port and one bend, or two
bends between facing ports. All proposed routes must clear nearby geometry
and the other branches. The first segment at a side port must point out of
its own box. A flexible terminal can widen within the existing envelope when
both ends of that expansion gain a straight branch. When several routes
occupy each side face, two inner branches can instead use the forward face
if the resulting paths reduce the busiest face and earn their extra bends
in wire savings. When a trial cannot fit, the group keeps its previous paths. After an attachment moves, opposite ports on a one-in,
one-out box can share a straight line when it clears all three boxes’
corners and preserves the port order.

When a final bend crowds an arrowhead in the gap between siblings, a cut
through a box-free strip can
open space while preserving the routes' topology. This can increase the
canvas in exchange for a visible shaft at the arrowhead.

Runs between adjacent frames can share a bend coordinate when their transverse
intervals are disjoint. Only overlapping intervals constrain the relative order
of their channels. Centering each bend between its earliest and latest feasible
channel makes opposite branches of a balanced fan reflect about its center.
To go straight, a run may slide its ports along their faces, but it keeps them
at least 12px from a corner, the width of a standard arrowhead. Any nearer, it
would barely meet the shape. Where the run would otherwise bend by less than
16px, which looks like a mistake, it may come as near as 8px. A short or
crowded face leaves less room, so its ports can be nearer.

For two facing panels whose leaves exchange directed handoffs, a direct drawing
can express the entire graph in two columns. Each nested group must occupy
consecutive rows. Within the search budget, the grouped handoff placement
enumerates both panels' legal row orders and minimizes crossings between
straight connections. It then minimizes the sum of row distances on normalized
scales. Larger search spaces use alternating sibling-order sweeps and retain
only improvements to the same crossing and distance costs. Edges sharing a
leaf receive distinct ports in opposite-endpoint order. An automatic leaf
can grow enough to separate its arrowheads. Measured captions occupy the
space between the panel frames, clear of unrelated wires and other captions.
For larger combinatorial searches, alternating sweeps sort siblings by the
average rank of their neighbors and retain improvements. Measured captions
reserve space between the columns. Declarations that paint the same geometry
as an implicit default keep the same layout choices.

Spacing, alternate rank order and nested placement share an allowance for
complete placement and routing trials. The allowance scales with the number
of edges and the square of the obstacle count, an estimate of the work in an
orthogonal search. An expensive diagram gets one trial that can tighten both
axes. Local route repairs and the requested seed search remain available.

After the seed search the selected seed is laid out once more as a tight-gap
trial. Gap normalization may then leave two connected nodes closer than its
fixed target of 150, down to the minimum of 60. The tighter drawing replaces
the selection only when the completed-layout score prefers it, and every later
trial then places with the same option, so candidates are compared like for
like. A pair keeps the fixed target when a connection between the two carries
a label, when moving it would break up a fan or a rank, when the graph has a
near or an outside label or icon that overhangs its node, or when a direction
is written and the gap is already within the target. Unlike for the nested
drawing, a direction on a shape with nothing inside counts here, and
`layout: hierarchical` alone does not.

Children of a container that connect into the same sibling container form a
herd. Placement draws its members toward the side that faces the sibling and
keeps them near one another, but the local search looks for a member's place
around the middle of the others. The free places at the ends of their row are
out of its reach, so one of several equal members can stay a row behind. When
the selected placement leaves a member there, a herd-row trial lays the seed
out once more and offers each such member the places along the row, where it
moves when its own placement score is lower. Two facing rows come out of
placement evenly spaced but each in its own order, and axis alignment merges
the orders by moving single members onto their partners' lines, which can
leave a gap a member would fit in. In the trial each such gap is narrowed to
the row's usual gap after alignment, in both rows together, when nothing
stands in it and the move adds no length to the connections. That drawing
replaces the selection only when the completed-layout score prefers it, and
later trials then place with the same option.

A rigid-container trial that loses as placed is not dropped at once. It is
first finished the way a winning one is, nested placement included, and kept
when that scores better than the selection. This look-ahead has an allowance
of its own, so a diagram where it does not win is drawn as if it had not run.

Tree placement gives each group of an isolated tree's branches a side of the
root to itself, a group being the branches that point the same way and end in
the same arrowhead at the root. A root has four sides, so a fifth group is
placed beyond a group already on a side, and its connections detour around
that group. When no direction is declared and the selection stacks a group
this way, each scope holding such a tree is laid out once more in layers, as a
declared direction down would place it. The layers are compact; when two of
their connections cross, the layers with the usual gaps are tried as well, as
for a declared direction, and kept if they cross less. The direction is
removed before the layered drawing is finished and scored, and the layered
drawing replaces the selection only when the completed-layout score prefers
it. A top level without a direction keeps each container where the star
drawing put it, so when it holds nothing but containers laid out this way,
their gaps are normalized before routing; the containers would otherwise keep
the extent of the larger star drawing between them.

Discovery leaves a flow to free placement when two-way or undirected links take
away its start or its end, even when the shapes at their other ends carry
arrows of their own. When discovery left such a flow free during the layout,
the seeds are laid out once more with such flows ranked, and the best of them
is finished the way the selection was. Ranking can turn a column that free
placement stacked into rows, and it can bend connections that free placement
drew straight, so the two finished drawings are compared. The ranked one
replaces the selection when it adds no overlap, obstruction, hidden text or
hidden end, and no crossing, and either the completed-layout score prefers it
or it removes a crossing without growing the area or the wire. A link to a
store without arrows of its own still keeps a flow free, and no trial runs for
it.

Alternate placements and route refinements have work limits. Each trial starts
from an owned graph or records sufficient state to restore the incumbent.
Unsupported geometry and exhausted budgets leave a complete drawing available.

Packing arranges the separate parts of a diagram before routes and connection
labels exist, so the extent it gives a part holds the part's shapes but not
its connection labels, and it leaves 20 between parts. A label placed beside
its connection can then reach over the next part. The last trial runs only
when a connection or arrowhead label of one part of the root overlaps another
part or comes within label padding of it. Parts move as units, with their
routes and labels, and keep the arrangement packing chose. One candidate keeps
the rows: a row is a run of parts whose shapes overlap vertically. Each part
moves right within its row as far as the parts beside it need, and then each
row moves down as a whole. A tall part can join parts that stand one above
another into a row; a part never moves right to clear those, and only keeps
its distance from them. The other candidate keeps the columns the same way,
moving parts down within their column and then each column right. Every move
is the least that keeps each label 20 from the parts it must clear, and each
other item as far from them as it was, or 20 if it was farther. A candidate
replaces the selection when the completed-layout score prefers it. Of two
that do, the one with the smaller penalty wins, and with equal penalties the
one that keeps more parts lined up as packing lined them up, even if larger.
The comparisons have a work limit, past which the selection stands. Parts
inside a container are not moved.

Names have made way for the labels of other parts by then. In the finished
drawing of separate parts TALA places again the names of shapes without
children that are not in their usual place, mostly the middle of the box.
Names beside an icon or at a position the input sets stay. So do the titles of
containers, which may have cleared a wire, and everything else.

## Connections to connections

TALA receives the authored board before port projection. A junction keeps a
reference to an unsplit host edge. The port router provides the painted path,
candidate attachment points and obstacle routing for each placement.

On whole boards with at most 80 objects and 128 edges, excluding grids and
sequences, TALA checks for two direct placements before running the general
solver. Both require a flat board without pinned objects.

* For parallel paths, rank the **gaps** between successive nodes. Ranks
  increase along each path. A bridge gives its two host gaps the same rank.
  Pull each path's unconnected prefix up to its first bridge. This leaves
  room for extra steps on other paths. Measure the boxes, captions and
  arrowheads before placing the nodes. Offset adjacent bridges that use
  the same host so their junction markers remain distinct. Conflicting
  ranks, forks, cycles and repeated bridges in a gap use ordinary routing.
* On a single path, a long row of independent tools can use both sides of
  the wire. Separate balanced groups of writers and readers, or alternate
  sides for six or more tools going one way. The staggered row must shorten
  the space reserved for the attachments by at least a fifth, including
  caption and end clearance. When a single row has a tap under its host
  caption, slide the caption into the nearest gap that fits it.

The router projects the proposed taps onto the painted paths. Keep a
direct placement only if the completed drawing has no bends, crossings,
collisions or crowded junctions. Otherwise restore the original board.

When the longest straight runs on two wires are parallel, TALA can move
both taps together without moving the nodes. Intersect the usable spans,
subtract the space occupied by obstacles, and choose a clear interval near
the preferred taps. The other runs of each wire remain obstacles. This also
works with fixed positions and named ports. Limit this search to boards
without containers and at most 24 branches. Guided attempts test only
straight segments. If a tap is unavailable, a segment is blocked, or the
clearance checks fail, retry with the ordinary site search and router.

In the general solver, a bridge between A → B and C → D can benefit from
ranking A before D and C before B. These constraints exist only in a trial
rank problem. Cycles discard the preferences. For tools on a single line,
the spacing pass reserves their measured widths or heights along the real
host. A simple chain with independent tools can use this directed placement
even for larger fans.

Within the same board limits, a detour can trigger a second placement.
With up to 24 branches, TALA can also route the most bent branch first.
If a branch crosses a parallel connection between its host's endpoints,
try exchanging their routes, refitting both captions and rerouting the
branches. Try at most four exchanges per placement and keep one only
when it reduces crossings. Connection indexes keep their authored order.

Compare finished routes and captions, rejecting increases in collisions,
crossings or crowded junctions. The ordinary placement wins ties.

## Compatibility

The supported Go boundary is `Options`, `DefaultOptions`, `DefaultLayout`,
`Layout`, and `RouteEdges`. Internal seed, scoring, and engine types are
implementation details. Layout geometry may improve between D2
releases; deterministic seeds make those changes reviewable rather than a
promise that coordinates never change.

## Tests

Public facade tests cover D2 mutation, cancellation, options, and bounded local
coordination. Internal tests cover algorithm invariants and focused stages.
Synthetic final layout goldens are the regression contract; focused stage tests
assert invariants without freezing every intermediate pipeline state.

The neutral `internal/testdata` tree is shared by the engine pipeline, routing,
quality, hierarchy, and adapter validation tests. The engine integration tests
own layout and OVG golden acceptance without making the graph-state package own
algorithm output.
