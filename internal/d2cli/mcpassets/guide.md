# D2 guide

D2 turns text into diagrams. It is built for software diagrams: architecture, sequence, entity-relationship and class diagrams. It is not for charts, Gantt charts or mind maps.

## Workflow

1. Write the D2 source.
2. Call `render` and look at the image.
3. If it failed, fix the reported lines and render again. If it rendered, check that nothing overlaps, that the text is readable, and that the flow reads in the direction you intended.

Call `check` to validate source without rendering. Its `diagnostics` array includes compile errors and the default source warnings from `d2 validate`. Warnings have a stable `code` and can appear alongside an error. A diagram with warnings alone still returns `ok: true`. Lines and UTF-8 byte columns start at one, and the end position is exclusive.

Pass `"warn": ["unmatched-glob", "overwritten-style"]` to add checks for style selectors that match nothing and literal style assignments replaced by the next assignment. Either rule can be enabled on its own. An optional `layout` argument (`dagre`, `elk`, or `tala`) overrides the diagram’s layout engine for warning checks on that call.

For animated diagrams, call `storyboard` to see the boards in playback order, with a timestamp under each frame. Call `lint_motion` to find changes that are hard to follow. Edit the reported step and review the new storyboard.

## House style

Follow these five rules and most mistakes cannot happen.

1. Names are plain identifiers: letters, digits, `_` and `-`. Put the visible text in a quoted label.
2. Quote every label that contains punctuation.
3. Declare a container with braces before you connect to something inside it.
4. From the top level, refer to a nested shape by its full path, such as `cluster.web`.
5. Keep one board under about 25 shapes. Use layers for detail.

```d2
direction: right

user: "Shopper" {shape: person}

edge: "Edge" {
  cdn: "CDN"
  gateway: "API gateway" {shape: hexagon}
  cdn -> gateway: "cache miss"
}

cluster: "Kubernetes cluster" {
  web: "Web BFF"
  orders: "Orders"
  web -> orders: "place order"
}

data: "Data plane" {
  orders_db: "Orders DB" {shape: cylinder}
  events: "Kafka" {shape: queue}
}

user -> edge.cdn: "HTTPS"
edge.gateway -> cluster.web: "REST"
cluster.orders -> data.orders_db: "write"
cluster.orders -> data.events: "OrderPlaced"
```

## Basics

```d2
# A shape. The name is also the label unless you give one.
api
db: "Orders DB"

# Connections. The label goes after the colon.
api -> db: "reads"
api <- db: "rows"
api <-> db
api -- db

# A chain
a -> b -> c
```

Writing the same connection twice makes two connections.

## Shapes

Set `shape` to change what a node looks like. The ones used most in software diagrams:

```d2
db: "Orders DB" {shape: cylinder}
topic: "order-events" {shape: queue}
user: "Customer" {shape: person}
stripe: "Stripe" {shape: cloud}
gateway: "API gateway" {shape: hexagon}
bucket: "Invoices bucket" {shape: stored-data}
decision: "In stock?" {shape: diamond}
```

There is no `database` shape: use `cylinder`. Call `guide` with topic `reference` for the full list.

## Containers

```d2
client: "Client"
vpc: "VPC" {
  app: "App server"
  cache: "Redis" {shape: cylinder}
  app -> cache
  app -> _.client: "push"
}
client -> vpc.app
```

Inside a container, `_` is the parent.

## Named ports

Declare a child with `shape: port` to connect to a specific point on a rectangle,
square, diamond or hierarchy. Use its full path outside the parent.

```d2
direction: right
orders: {
  submit.shape: port {side: left}
  created.shape: port {icon: tab}
  submit -> worker -> created
}
web -> orders.submit
mobile -> orders.submit
orders.created -> queue
```

`shape.side` accepts `auto` (default, follows the flow), `left`, `right`, `top` or
`bottom`. `shape.icon` accepts `square` (default), `tab` or `none`. An empty
label defaults to `none` for an invisible anchor.

## Styles

Style keys go under `style`. Colors can be CSS names or hex codes, and `fill` and `stroke` also accept gradients. Hex codes such as `#ff0000` work with or without quotes. For `dots` and `lines` fill patterns, set `style.fill-pattern.color` (or `style.fill-pattern: dots { color: white }`) to customize the pattern color.

```d2
api: "API" {
  style: {
    fill: "#EEF4FF"
    stroke: "#3B6FD9"
    stroke-width: 2
    border-radius: 6
    font-color: navy
    shadow: true
  }
}
db: "DB" {shape: cylinder}
api -> db: "async" {
  style.stroke-dash: 4
  style.animated: true
}
```

On a connection, `icon.style.animated: 2/s` launches two icons each second.
Set `icon.style.animated: 200ms` to loop one icon with a fixed trip time of
200 milliseconds, or use `true` to loop it at the default travel speed.
A step can set the rate to `0/s`
to let the stream drain. Set `icon.shape` to `circle` (the default), `square`,
`triangle`, or `diamond`. Each uses the wire's stroke color. Set `icon` to an
image path to use your own artwork.
Choose what one icon represents for your diagram, for example a batch of 100
requests. D2 caps the displayed rate so a steady stream has at most 64 icons in flight.
On a wire with a two-second trip, `32/s` and higher rates all show 32
departures per second.

For a single-board GIF, omit `animate-interval` to let D2 derive the loop
from the animation. A stream at `0.25/s` needs a four-second loop. If you
specify an interval, the full exported loop must cover at least one departure
period for each positive rate and one full trip for each fixed duration.
Individual steps can be shorter. If several
streams have no common loop within the GIF frame limit, choose an explicit
duration that covers the slowest stream. SVG can play continuously when even
one departure period exceeds the GIF limit.

```d2
relay -> broker: OrderPlaced {
  icon: ./envelope.svg
  icon.style.animated: 2/s
}
```

Reuse styles with classes. A style set directly on a shape or connection overrides
its class style. A class style overrides a matching glob default.

```d2
classes: {
  service: {
    style.fill: "#EEF4FF"
    style.stroke: "#3B6FD9"
  }
  store: {
    shape: cylinder
    style.fill: "#FFF4E5"
  }
}
orders: "Orders" {class: service}
orders_db: "Orders DB" {class: store}
orders -> orders_db
```

## Connecting to connections

Use a zero-based index to select a connection in declaration order. You can
style it or use it as either end of another connection. Here the log records
requests as they travel from the client to the API.

```d2
client -> api: Request
(client -> api)[0].style.stroke: teal
(client -> api)[0] -> log: Record request
```

Use a numeric index for each endpoint, even for a single match. The referenced
connection must join shapes or ports on the same board. A branch cannot attach
to another branch, a sequence message or a legend entry.

## Layout

`direction` at the top sets the flow: `right`, `down`, `left` or `up`.

Use `layout` at the top level or inside a container. Omit it for `auto`.
Use `hierarchical` to force ranks, `orthogonal` for regular TALA placement,
or `grid` to fill cells in order. A container can also have a shape such as
`package`. Quote `"layout"` and `"grid-map"` when they identify nodes.

Hierarchical, orthogonal and cycle modes select TALA. You can also choose an engine in the `render` call or in the source.

```d2
vars: {
  d2-config: {
    layout-engine: tala
  }
}
a -> b
```

Use `tala` for architecture diagrams with containers. Use `dagre` or `elk` for simple flows.

A title:

```d2
title: "Checkout: runtime view" {
  shape: text
  near: top-center
  style.font-size: 28
}
a -> b
```

Use `layout: grid` for new grids. Existing diagrams can still use the deprecated
flat grid keys. To migrate before D2 1.0, move `grid-rows`, `grid-columns`,
`grid-gap` and `grid-map` into the layout block as `rows`, `columns`, `gap` and
`map`. Move grid spacing options `horizontal-gap` and `vertical-gap` there too.
If both dimensions were set with `grid-columns` first, add `flow: column`.
Check single-axis grids after migration because the new layout aligns cells
in a regular matrix.

```d2
regions: "Regions" {
  layout: grid {columns: 3}
  us: "us-east-1"
  eu: "eu-west-1"
  ap: "ap-south-1"
}
```

Use `layout: cycle` on a board or container for a clockwise ring. D2 selects TALA.
Add `center` with a direct child ID for a hub. Declare connections explicitly.
Omit `start` to let TALA rotate the ring toward outside callers.

```d2
layout: cycle {center: bus; start: top}
Orders
Shipping
Search
Billing
bus -> *
```

Use `layout.map` to place objects explicitly. Each line is a row. Repeat a name to span a rectangle and use `_` for an empty cell. The map declares its children and determines both dimensions. Omit `rows`, `columns` and `flow`. D2 sizes the cells from their contents.

```d2
layout: grid
layout.map: |
  Web  Mobile  Logs
  API  API     Logs
  DB   _       Logs
|
Web: Merchant dashboard
```

Within `layout: grid`, `widths: fit 2 1` fits the first column to its contents
and makes the second twice as wide as the third. Use `heights: equal` for
equal rows. Set `width: fit` on one cell to keep it compact. Set `padding`
for space inside the frame and `gap` for space between cells.

## Sequence diagrams

Use `layout: sequence` for new diagrams. The deprecated
`shape: sequence_diagram` still uses the original sequence rules until the
planned D2 1.0 cutover. When migrating an implicit message group to v2, give
it `shape: edge-group`.

The order of the lines is the order of the messages. Declare the actors first to fix their order from left to right.

```d2
layout: sequence
client: "Web client"
api: "API"
db: "Orders DB"

client -> api: "POST /orders"
api -> db: "insert"
db -> api: "ok"
api -> client: "201 Created"
```

Arrows are numbered in send order by default. Use `layout.numbered: false`
to hide numbers or `layout.numbered: inline` for text prefixes. A wait such as
`client -- api: 2 seconds` skips the counter. Use `style.stroke-dash: 3` for
a dashed reply with an open arrowhead.

Send to `worker.create` to start a lifeline or `worker.delete` to end it.
Quote the last key, as in `worker."create"`, to use that name for an ordinary
activation. Place `checkpoint: {shape: sequence-diagram-checkpoint}` between
messages to repeat the headers of the participants still present.

For a folded note that occupies a row on the API lifeline, write
`api.memo: Cache hit {shape: page}`. For a comment that follows a specific
message, write `client -> api: Read {annotation: Cache hit}`. The annotation
is placed automatically. Set `annotation.near` to `center-left` or
`center-right` on that message to choose a side.

An activation span is a name under the actor. Use `shape: edge-group` to group messages.

```d2
layout: sequence
client: "Web client"
api: "API"
db: "Orders DB"

client -> api.handle: "POST /orders"
api.handle -> db: "insert"
db -> api.handle: "ok"

retry: "if the insert fails" {
  shape: edge-group
  api.handle -> db: "insert again"
}
api.handle -> client: "201 Created"
```

## Tables and classes

```d2
orders: {
  shape: sql-table
  id: int {constraint: primary-key}
  customer_id: int {constraint: foreign-key}
  total: decimal
}
customers: {
  shape: sql-table
  id: int {constraint: primary-key}
  email: varchar
}
orders.customer_id -> customers.id
```

```d2
OrderService: {
  shape: class
  +repo: OrderRepository
  +place(cart Cart): Order
  -validate(cart Cart): bool
}
```

## Boards

Layers hold detail that you open from the main board. Render one with `target`, for example `layers.api`.

```d2
web -> api -> db
api.link: layers.api

layers: {
  api: {
    handler -> service -> repository
  }
}
```

`scenarios` are variations of the board they sit in. `steps` build on one another in order.

```d2
a -> b

scenarios: {
  failover: {
    b.style.opacity: 0.3
    a -> c
  }
}
```

## Icons, links and text

An icon is a URL. Icons for common technology are hosted at https://icons.d2lang.com. If you do not know the exact URL, leave the icon out: a wrong URL renders a broken image.

```d2
db: "Postgres" {
  shape: cylinder
  icon: https://icons.d2lang.com/dev%2Fpostgresql.svg
}
```

```d2
api: "API" {
  tooltip: "Owned by the platform team"
  link: https://example.com/runbook
}
```

Longer text is a Markdown block:

```d2
notes: |md
  ## Deploy order
  1. database
  2. services
|
```

## Mistakes to avoid

| You wrote | What happens | Write this |
|---|---|---|
| `main.go -> utils.go` | A dot nests. You get containers `main` and `utils`, each holding `go`. | `"main.go" -> "utils.go"` |
| `api.example.com`, `10.0.0.1`, `v1.2` as names | Each dot starts a nested shape. | `"api.example.com"`, `"10.0.0.1"`, `"v1.2"`. |
| `nginx:1.25 -> redis:7` | The first colon starts the label of a single shape named `nginx`. | `"nginx:1.25" -> "redis:7"` |
| `a -> b: GET /users/{id}` | `{` starts a map. | `a -> b: "GET /users/{id}"` |
| `a: C# service` | The hash after `C` starts a comment, so the label is `C`. A leading hash stays literal, as in `a: #tag`. | `a: "C# service"` |
| `a: "${price}"` for literal text | `${price}` expands a variable. A plain `$`, as in `"costs $5"`, stays literal. | `a: '${price}'` |
| `a: read; write` | `;` separates statements. You get two shapes. | `a: "read; write"` |
| `Repo<Order>` as a shape name | `<` starts an edge. In a label, `a: Repo<Order>`, `a: string[]`, and `a: R&D` all work. | `"Repo<Order>"` |
| `direction: LR` | Not valid. | `direction: right` |
| `shape: database` | Not a shape. | `shape: cylinder` |
| `fill: red` inside a shape | Style keys need the prefix. | `style.fill: red` |
| `color: white` inside a shape | Creates a child shape named `color`. | `style.font-color: white` |
| `// note` | Creates a shape named `// note`. | `# note` |
| `subgraph x {}` | Creates a shape named `subgraph x`. | `x: {}` |
| `layers`, `steps` or `scenarios` as a shape at the root of a board | Those keys declare boards. Inside another shape, they name ordinary shapes. | Quote the name at the board root, for example `"layers"`. |
| `a -> b` again to change its style | Makes a second connection. | `(a -> b)[0].style.stroke: red` |
| `x.class: servce` (typo) | No error. The shape is unstyled. | Use the declared class name, for example `x.class: service`. |

Reserved words cannot be shape names unless quoted: `label`, `shape`, `icon`, `style`, `class`, `classes`, `vars`, `link`, `near`, `tooltip`, `width`, `height`, `top`, `left`, `direction`, `constraint`, and the style words such as `fill`, `stroke`, `opacity`, `font`, `bold`, `shadow`.
