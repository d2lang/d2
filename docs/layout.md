# Layout

Use `layout` at the top of a diagram or inside a container to arrange its
children. The container keeps its own shape.

```d2
services: {
  shape: package
  layout: grid {columns: 2; gap: 20}
  API
  Cache
  Worker
  Database
}
```

| Mode | What it does |
| --- | --- |
| `auto` | The default. TALA can choose regular or hierarchical placement for each scope. |
| `hierarchical` | Arrange nodes in ranks along the direction of the graph. |
| `orthogonal` | Use regular TALA placement even when TALA would choose ranks automatically. |
| `grid` | Fill a matrix in declaration order or use `map` to position cells. |
| `cycle` | Arrange peers clockwise, optionally around a hub. |
| `sequence` | Treat children as actors and connections as messages in source order. |

A child container gets its own choice. For example, this diagram places
the two packages in a row. Each package lays out its own contents.

```d2
layout: grid {columns: 2}
build: {
  shape: package
  layout: hierarchical
  Compile -> Test -> Publish
  Compile -> Scan -> Publish
}
runtime: {
  shape: package
  layout: orthogonal
  Web -> API -> Cache
  API -> Database
}
```

## Grid options

With no dimensions, D2 chooses a near-square grid. Five objects fill three
columns and two rows. Set `columns` or `rows` to choose one dimension and
let D2 calculate the other.

- `flow: row` fills from left to right, then down. This is the default.
- `flow: column` fills from top to bottom, then right. With no dimensions,
  five objects fill three rows and two columns.
- When both dimensions are set and the grid overflows, row flow adds rows
  and column flow adds columns. A list of `heights` fixes the row count,
  and a list of `widths` fixes the column count. The order of the keys has no effect.
- `gap` sets both gaps in pixels. `horizontal-gap` and `vertical-gap` override
  the corresponding axis. Gaps can be zero.

Dotted keys also work. For example, `services.layout.columns: 3` changes
the number of columns in the first example. Changing modes clears the
previous mode’s options. Use `layout: auto` to override a class that forces
a particular placement.

### Place cells by name

Use `map` to specify positions directly. Each line is a row, repeated names
span a rectangle, and `_` leaves a cell empty. The names declare children,
so you can label, style or connect them like other objects.

```d2
layout: grid {
  gap: 12
  map: |
    Web  Mobile  Logs
    API  API     Logs
    DB   _       Logs
  |
}
Web: Merchant dashboard
```

Put `map` directly on the container because it declares objects. The map
sets both dimensions and the fill order, so leave out `rows`, `columns` and
`flow` on that container. A local map replaces those three settings inherited
from a class or wildcard. Inherited gaps and sizing still apply.

### Size columns and rows

Start with the content. When a parent gives a named grid extra room, its
columns and rows expand to fill the frame. You can stack single-row grids
with different numbers of cells and their outer edges will line up.

Use `widths` for columns and `heights` for rows. Both take the same values.

```d2
Services: {
  layout: grid {
    widths: fit 2 1
    heights: equal
    padding: 24
    gap: 8
    map: |
      Env   Service   Status
      Prod  Checkout  Healthy
      Test  Search    Pending
    |
  }
  Status: Release status
  Checkout: Checkout\nAPI
  Healthy: {width: fit; height: fit}
  Pending: {width: fit; height: fit}
}
```

| Setting | Effect |
| --- | --- |
| `widths: auto` (default) | Measure each column, then split extra space evenly among columns with flexible cells. |
| `widths: equal` | Give every column the same final width, large enough for the widest content. |
| `widths: fit` | Keep each column at its natural width. Center the group if space remains. |
| `widths: 1 1 2 4` | Give the last column half of the usable width. `2 2 4 8` gives the same proportions. |
| `widths: fit 2 1` | Fit the first column to its contents. Give the second twice the width of the third. |

A list supplies its own count. Write one positive integer or `fit` per
column or row, separated by spaces. Match any explicit count or map.
A list fixes the length of that axis, so overflow can only add tracks
on an axis without a list. For a single count, use `columns` or `rows`.

With six cells and four row heights, use `flow: column` to put **job1** in
the tall fourth row. Row flow would fill three rows of two cells and
leave the fourth row empty.

```d2
layout: grid {
  flow: column
  heights: 1 1 1 4
}
api1; api2; api3
job1; job2; job3
```

Proportions apply to the final sizes, excluding gaps and fitted tracks.
The grid grows as needed to fit the measured content. A spanning cell
includes its internal gaps. D2 rounds at track boundaries, so widths or
heights can differ by a pixel. A row or column with an explicit hole
and only spanning cells keeps at least 40 px under automatic sizing.

- Set `width: fit` or `height: fit` on a cell to keep it at its measured
  size and center it on that axis. Use classes or globs such as
  `tag*.width: fit` to do this for several cells.
- A numeric `width` or `height` sets the starting size of a cell or the
  minimum size of a named grid. In `auto`, a column whose cells all have
  a specified width does not take extra space. The same rule applies to rows.
- Inside a named grid, the left and right insets follow `horizontal-gap`.
  The top and bottom insets follow `vertical-gap`. Both gaps default to
  40 px. Set `padding` to override all four insets, even when the value is
  zero. D2 can widen a gap to fit an arrow or caption. Titles and shape
  outlines can also increase the minimum padding.
  For space outside the whole diagram, use `--pad`.

[Explore grid examples](examples/grid-sizing/) including a shared logging
service, a retrieval pipeline, a packet header and a rollout table.

## Hierarchical options

`direction` sets the direction of the ranks. Hierarchical placement uses
right-angle connections by default. Use `layout: hierarchical {orthogonal: false}`
to allow direct or curved connections while keeping the ranks.

With `layout: hierarchical` on the board, TALA orders the nodes in each
rank and makes room for turns and labels between ranks. Connections can
pass through several containers on their way to a shared service.
[Try adding a fourth host to this example](examples/layout/#one-gateway-three-hosts).

Each layer is a separate board. To request hierarchical layout on the
overview and all its immediate layers, set the layout on both.

```d2
layout: hierarchical
West <-> East

layers: {
  West: {Gateway -> API -> Cache}
  East: {Gateway -> Worker -> Database}
}
layers.*.layout: hierarchical
```

The wildcard matches one level. If a layer has its own layers, add
`layers.*.layers.*.layout: hierarchical` for those boards. To rank steps
inside each layer, add `layers.*.steps.*.layout: hierarchical` as well.
Place these lines after the board definitions.

## Cycles and hubs

With TALA, `layout: cycle` places direct children clockwise on a circle.
Use it on the board or on a single container. The children stay upright
and keep their own shapes. Only connections you write are drawn.

```d2
cluster: {
  shape: package
  layout: cycle
  A -> B -> C -> D -> A
}
Client -> cluster.B
```

A center is optional. Name a direct child by ID to put it at the center.
The ID can be declared later in the same scope. A port, a grandchild or
a display label cannot stand in for the child ID.

```d2
layout: cycle {center: bus; start: top}
bus: Event bus
Billing
Search
Warehouse
Archive
bus -> *
```

| Option | Values | Default |
| --- | --- | --- |
| `layout.center` | One direct child ID | No center |
| `layout.start` | `auto`, `top`, `right`, `bottom`, `left` | `auto` |

Explicit declarations set the order. Children introduced only by
connections follow in order of first local use. An earlier outside
reference cannot move a locally declared child to the front. The hub
and named ports take no slots on the rim.

With `auto`, TALA starts at the top when there are no outside callers.
Otherwise it can rotate the whole ring so callers face their entry points
or reach the hub through a gap. Set `layout.start: left` to keep the first
rim member on the left. Routing preserves clockwise order in both cases.

Neighboring connections follow the rim, including the link between the last
and first children. Two peers can use opposite semicircles for reciprocal
connections. A spoke goes directly to the hub when possible. Other links
can cross the circle. A named port keeps its specified side. TALA reserves
space for arrows on a busy hub. If a fixed size leaves too little perimeter,
the incoming tips can stop short of the border to stay separated.

Use `shape: circle` on a child to draw it as a circle. Use a separate scope
for grid placement. A cycle and a grid each need their own container.
Direct children of a cycle cannot set `top`, `left` or `near`.

[See the rendered token ring, peer network, event bus and edge distribution examples](examples/cycle/README.md).

## Sequence options

Sequence diagrams are always explicit. D2 never selects a timeline in
`auto` mode. A package can hold a sequence, and the whole package can
still be a node in a larger graph.

```d2
checkout: {
  shape: package
  layout: sequence {numbered: paired; mirrored: true}
  Buyer -> Shop: Place order
  Shop -> Bank: Authorize
  Bank -> Shop: Approved {style.stroke-dash: 3}
}
```

- `numbered` accepts `paired` (default), `filled`, `tinted`, `inline`, `true`
  (same as `paired`) and `false`. Waits do not take a number.
- `mirrored: true` repeats live actors at the bottom. The default is `false`.
- `gap`, `horizontal-gap` and `vertical-gap` set spacing for the timeline.
  A message can still override its own `vertical-gap`.

See [sequence diagrams](sequence-diagrams.md) for actor groups,
activations, lifetimes and branches. The options on an individual
`shape: edge-group` still belong to that shape.

## Compatibility

- Quote an object named `"layout"` or `"grid-map"` wherever you declare or reference it,
  including in paths and connections such as `"layout".input -> render`.
- D2 1.0 requires `layout: hierarchical` in place of `shape: hierarchy`
  and `layout: sequence` in place of `shape: sequence-diagram`. Move diagram
  options with them. For example, `shape.mirrored` becomes `layout.mirrored`.
  In filters, replace `&shape: hierarchy` with `&layout: hierarchical`.
  For `shape: sequence_diagram`, [check the timeline roles](sequence-diagrams.md#migrating-an-existing-diagram).
- Replace flat grid keys with `layout: grid` and its options. For example,
  `grid-rows: 2` and `grid-gap: 12` become `layout: grid {rows: 2; gap: 12}`.
  Move `horizontal-gap` and `vertical-gap` into that same block. Use
  `layout.map` instead of `grid-map` for a cell map.
- If `grid-columns` came first or was the only dimension, start with
  `flow: column`. Check the result when only one dimension was set.
  The old layout could balance uneven groups. The new grid aligns its cells
  in a regular matrix. Use a map to keep a particular grouping.
- `hierarchical`, `orthogonal` and `cycle` are TALA placement modes. TALA
  is the only built-in engine, so none of these modes needs an engine
  setting.

[Compare a dependency graph with a timeline](examples/layout/) or [explore automatic, hierarchical, orthogonal and grid layouts](examples/layout.d2).
