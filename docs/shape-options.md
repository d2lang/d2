# Shape options

An object’s `shape` can own a map of settings. The shape name selects which
options are available. For example, these two declarations configure the same
sequence diagram:

```d2
checkout: {
  shape: sequence-diagram {numbered: tinted; mirrored: true}
  buyer -> shop: Pay
}
```

```d2
checkout.shape: sequence-diagram
checkout.shape.numbered: tinted
checkout.shape.mirrored: true
checkout: {buyer -> shop: Pay}
```

Each sequence diagram can choose how to number messages and repeat actors.

| Shape | Option | Values | Default | Effect |
| --- | --- | --- | --- | --- |
| `sequence-diagram` | `numbered` | `paired`, `filled`, `tinted`, `inline`, `true`, `false` | `paired` | Number arrows in timeline order, skipping `--` waits. `true` selects `paired` and `false` hides numbers. |
| `sequence-diagram` | `mirrored` | `true`, `false` | `false` | Repeat the participant headers at the bottom. |
| `edge-group` | `branched` | `true`, `false` | `false` | Divide a frame into named alternatives. |
| `edge-group` | `numbered` | `true`, `false` | `false` | In a branched frame, start alternatives at the same step and add letters such as `2a` and `2b`. The diagram controls the number style. |

Other shapes use the same convention with different value types. An image
accepts `shape.src`, `shape.fit` and `shape.position`. A SQL table accepts an
ordered list of columns, such as `shape.primary-key: [tenant_id; project_id]`.
See the [image sizing example](examples/image-shape-options/diagram.d2) and
the [composite primary key example](examples/composite-primary-keys.d2).

## Cycles and hubs

With TALA, `shape: cycle` places direct children clockwise on a circle.
Use it on the board or on a single container. The children stay upright
and keep their own shapes. Only connections you write are drawn.

```d2
vars.d2-config.layout-engine: tala

cluster: {
  shape: cycle
  A -> B -> C -> D -> A
}
Client -> cluster.B
```

A center is optional. Name a direct child by ID to put it at the center.
The ID can be declared later in the same scope. A port, a grandchild or
a display label cannot stand in for the child ID.

```d2
vars.d2-config.layout-engine: tala
shape: cycle {center: bus; start: top}
bus: Event bus
Billing
Search
Warehouse
Archive
bus -> *
```

| Option | Values | Default |
| --- | --- | --- |
| `shape.center` | One direct child ID | No center |
| `shape.start` | `auto`, `top`, `right`, `bottom`, `left` | `auto` |

Explicit declarations set the order. Children introduced only by
connections follow in order of first local use. An earlier outside
reference cannot move a locally declared child to the front. The hub
and named ports take no slots on the rim.

With `auto`, TALA starts at the top when there are no outside callers.
Otherwise it can rotate the whole ring so callers face their entry points
or reach the hub through a gap. Set `shape.start: left` to keep the first
rim member on the left. Routing preserves clockwise order in both cases.

Neighboring connections follow the rim, including the link between the last
and first children. Two peers can use opposite semicircles for reciprocal
connections. A spoke goes directly to the hub when possible. Other links
can cross the circle. A named port keeps its specified side. TALA reserves
space for arrows on a busy hub. If a fixed size leaves too little perimeter,
the incoming tips can stop short of the border to stay separated.

Use `shape: circle` on a child to draw it as a circle. Use a separate scope
for grid placement. A cycle cannot also set `grid-map`, `grid-rows` or
`grid-columns`, and its direct children cannot set `top`, `left` or `near`.

[See the rendered token ring, peer network, event bus and edge distribution examples](examples/cycle/README.md).

## Named ports

[Explore the examples](examples/ports/README.md) covering a nested API, a synthesizer patch, a switch fabric, a live broadcast and a stereo camera processor.

A port gives a connection a stable address on the boundary of its parent.
The same port can receive several connections and continue a path inside the
parent. Both callers below reach the same REST endpoint.

```d2
direction: right
Orders: {
  REST.shape: port
  created.shape: port
  REST -> API -> created
}
Web -> Orders.REST
Mobile -> Orders.REST
Orders.created -> Queue
```

Remove the line with `API` to show only the interface. All three external
connections keep their addresses. The [Orders example](examples/ports/orders.d2)
adds a second input and a database.

| Option | Values | Default |
| --- | --- | --- |
| `shape.side` | `auto`, `left`, `right`, `top`, `bottom` | `auto` |
| `shape.marker` | `square`, `tab`, `none` | `square`, or `none` for an explicitly empty label |

Automatic inputs face upstream and outputs face downstream. With
`direction: right`, inputs are on the left. With no direction, the flow is
down. An edge from a port to a child counts as an input to the parent.
Ties and unconnected ports use the output side. Ports on each side keep
declaration order, including [unconnected sockets](examples/ports/switches.d2).

Use `charge.shape: port {side: left; marker: tab}` to put a label across the
border. Use `marker: none` to keep a caption without the square. An empty
label, as in `yes: "" {shape: port {side: right}}`, makes an invisible
[anchor on a decision](examples/ports/decision.d2). An explicit marker can
still draw a socket with no caption.

Rectangles, squares, diamonds and hierarchy shapes can own ports. Ports are
leaf endpoints. Their marker and label determine their size, and their side
determines their placement. They cannot have children or icons, or use
`near`, `top`, `left`, `width`, `height` or `label.near`. Sequence diagrams
and SQL column references keep their own endpoint syntax.

### Layout and tooling

TALA, Dagre and ELK place the owning shapes. D2 then places the ports on
their boundaries and routes the connections. A wire to a child uses the
inner face. A wire from outside uses the outer face. Wires sharing a port
can share a segment. Crossings can still occur, particularly with fixed
positions or many connections. When setting `left` and `top` yourself,
leave room between boxes for the outer halves of tabs and for turns.

Go callers should use `d2lib.Compile` so the nested layout pass runs.
Calling a layout engine directly skips port placement. In D2.js, the
compiled graph retains the declared options in `attributes.port`, including
`side: "auto"`. The rendered diagram uses `portMarker` on each port shape.
Connections refer to the port's full ID in both directions.

When editing a connection, type the owner's name followed by a dot to get
suggestions for ports declared directly in the current file. The compiler
also resolves ports supplied by classes, globs and imports.

## Option resolution

Each shape defines its keys and accepted values. The compiler checks options
against the object’s resolved shape, including a shape supplied by a class.
A typo on a sequence diagram or message frame reports the available keys.
Shapes without declared options continue to use a scalar, such as
`shape: rectangle`. Existing settings such as `grid-rows` keep their own syntax.

Option names are local to the map. A child named `numbered` is an ordinary
object. A glob such as `*: {&shape.numbered: paired; style.stroke: blue}`
matches diagrams that declare `paired` or `true` and those that use the default.

For examples of branches, headers and message numbering, see
[Sequence diagrams v2](sequence-diagrams.md).
