# Shape options

An object’s `shape` can own a map of settings. The shape name selects which
options are available. These declarations configure the same message frame
inside a sequence diagram.

```d2
layout: sequence
result: {
  shape: edge-group {branched: true; numbered: true}
  approved: {Bank -> Shop: Accepted}
  declined: {Bank -> Shop: Declined}
}
```

```d2
layout: sequence
result.shape: edge-group
result.shape.branched: true
result.shape.numbered: true
result.approved: {Bank -> Shop: Accepted}
result.declined: {Bank -> Shop: Declined}
```

[Sequence options](layout.md#sequence-options) control message numbering and
mirrored headers across the whole diagram.

| Shape | Option | Values | Default | Effect |
| --- | --- | --- | --- | --- |
| `edge-group` | `branched` | `true`, `false` | `false` | Divide a frame into named alternatives. |
| `edge-group` | `numbered` | `true`, `false` | `false` | In a branched frame, start alternatives at the same step and add letters such as `2a` and `2b`. The diagram controls the number style. |

Other shapes use the same convention with different value types. An image
accepts `shape.src`, `shape.fit` and `shape.position`. A SQL table accepts an
ordered list of columns, such as `shape.primary-key: [tenant_id; project_id]`.
See the [image sizing example](examples/image-shape-options/diagram.d2) and
the [composite primary key example](examples/composite-primary-keys.d2).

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
| `shape.icon` | `square`, `tab`, `none` | `square`, or `none` for an explicitly empty label |

Automatic inputs face upstream and outputs face downstream. With
`direction: right`, inputs are on the left. With no direction, the flow is
down. An edge from a port to a child counts as an input to the parent.
Ties and unconnected ports use the output side. Ports on each side keep
declaration order, including [unconnected sockets](examples/ports/switches.d2).

Use `charge.shape: port {side: left; icon: tab}` to put a label across the
border. Use `shape.icon: none` to keep a caption without the square. An empty
label, as in `yes: "" {shape: port {side: right}}`, makes an invisible
[anchor on a decision](examples/ports/decision.d2). Set `shape.icon: square` on
a port with an empty label to draw a socket without a caption.

Rectangles, squares, diamonds and hierarchy shapes can own ports. Ports are
leaf endpoints. Their icon and label determine their size, and their side
determines their placement. Ports accept built-in icons under `shape.icon`.
They cannot have an image assigned to `icon` directly, have children, or use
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
compiled graph stores `shape.side` in `attributes.port.side` (including
`"auto"`) and `shape.icon` in `attributes.port.marker`. The rendered diagram
uses `portMarker` on each port shape.
Connections refer to the port's full ID in both directions.

When editing a connection, type the owner's name followed by a dot to get
suggestions for ports declared directly in the current file. The compiler
also resolves ports supplied by classes, globs and imports.

## Option resolution

Each shape defines its keys and accepted values. The compiler checks options
against the object’s resolved shape, including a shape supplied by a class.
A typo on a message frame reports the available keys.
Shapes without declared options continue to use a scalar, such as
`shape: rectangle`. Use [layout](layout.md) to arrange children independently of the shape.

Option names are local to the map. A child named `numbered` is an ordinary
object. A glob such as `*: {&layout.numbered: paired; style.stroke: blue}`
matches diagrams that declare `paired` or `true` and those that use the default.

For examples of branches, headers and message numbering, see
[Sequence diagrams v2](sequence-diagrams.md).
