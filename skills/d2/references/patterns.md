# D2 Patterns, Styling & Migration

Load this file when styling a multi-diagram repo (including dark mode), using globs/grids/legends/model-view reuse, authoring sequence or SQL diagrams, embedding interactive SVGs, or migrating from Mermaid/PlantUML/draw.io.

---

## 1. Reusable Brand & Dark-Mode File (`brand.d2`)

Extract theme overrides and semantic classes once and spread-import them with `...@brand`.

Because `classes` cannot branch on light vs. dark mode, **keep dual-mode classes stroke-driven** and put canvas/surface tones in `theme-overrides` and `dark-theme-overrides`. (If you want custom tinted `style.fill` values in `classes`, omit `dark-theme` and verify >=4.5:1 text contrast.)

```d2
# brand.d2 — import into any diagram with: ...@brand
vars: {
  d2-config: {
    layout-engine: tala
    theme: "Neutral Grey"
    dark-theme: "Dark Mauve"
    theme-overrides: {
      N7: "#f5f5f5"
      N1: "#2d3142"
      B1: "#4f5d75"
    }
    dark-theme-overrides: {
      N7: "#14161f"
      N1: "#eef0f6"
      B1: "#9aa5be"
    }
  }
}

classes: {
  focal: {
    style.stroke: "#bf4520"
    style.stroke-width: 2
  }
  external: {
    style.stroke-dash: 4
  }
  store: {
    shape: cylinder
  }
  boundary: {
    style.fill: transparent
    style.stroke-dash: 4
  }
}
```

Keep `focal` to 1-2 elements per board. Set `style.fill: transparent` at root when a diagram sits on slides or mixed backgrounds.

---

## 2. Globs, Filters & Nested Edge Overrides

A wildcard path selects existing objects. With `prod.api` and `qa.db`, `*.api.style.fill: salmon` colors only `prod.api`. To create an API child under both parents, use `*: {api.style.fill: salmon}`. Filters like `&shape: cylinder` also match properties supplied by classes. An explicit property on the object takes precedence.

Use `**.Question*.class: question` to match names starting with `Question` at the current level and anywhere below it. Use `*.**.Question*` for nested objects only.

Globs apply both backward and forward in a file and are case-insensitive. In D2 v0.12, direct settings take precedence over classes, which take precedence over globs. If you hide `a -> b` with an explicit `style.opacity: 0`, reveal it in a later step with `(a -> b)[0].style.opacity: 1`.

Use `&leaf: true` / `&leaf: false` to separate shapes from containers. A shape whose only children are ports still counts as a leaf.

```d2
direction: right

core: "Core platform" {
  gateway: "API gateway"
  orders: "Order service"
  gateway -> orders: "POST /orders"
}

# Round corners on leaf shapes only, not containers
**: {
  &leaf: true
  style.border-radius: 6
}

# Dash container borders only
**: {
  &leaf: false
  style.stroke-dash: 4
}

# Style connections between shapes, then accent one nested edge
(** -> **)[*].style.stroke-width: 1
(core.gateway -> core.orders)[0].style.stroke: "#bf4520"
```

### Named ports and connection branches (v0.12+)

Use ports for a service interface. Here Audit records each delivery to Fulfillment by branching off the connection between the two services.

```d2
direction: right
orders: Orders {
  submit: "POST /orders" {shape: port}
  created: Created {shape: port {icon: tab}}
  submit -> Validate -> created
}
Web -> orders.submit
orders.created -> Fulfillment
(orders.created -> Fulfillment)[0] -> Audit
```

Inputs face upstream and outputs face downstream. Set `shape.side` to `left`, `right`, `top` or `bottom` to pin a port. Ports on one side keep declaration order. Set `shape.icon` to `square`, `tab` or `none`. An empty label defaults to `none` for an invisible anchor. A port cannot contain children, use `near` or appear inside a sequence diagram.

The index selects a connection in declaration order, starting at zero. D2 chooses where to attach the branch. You can connect two distinct lines with `(a -> b)[0] -> (c -> d)[0]`. The recursive connection glob `(** -> **)[*]` skips branches. To style all branches from the selected line to Audit, use `((orders.created -> Fulfillment)[0] -> Audit)[*].style.stroke: navy`.

### Cycles and hubs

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

---

## 3. Grids & Legends

Use `layout: grid` for peer catalogs. Set `columns` or `rows` to control the dimensions and `flow: column` to fill down each column. The default is row order. Use `layout: hierarchical` for ranked pipelines, `layout: orthogonal` for regular TALA placement, or omit `layout` for `auto`. A package can use any of these layouts.

For explicit placement use `layout: grid` with `map`. Omit `rows`, `columns` and `flow`. Each line is a row, repeated names span a rectangle, and `_` leaves a hole. D2 infers the dimensions and sizes tracks from their contents. Names declare ordinary children, so labels, styles and edges can refer to them directly. Run `d2 fmt` to align the columns.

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

Use `widths` for columns and `heights` for rows. A list sets the count. Here `fit` keeps the region column at its natural width, and the service column gets twice the width of the status column. Set `width: fit` on a cell to center it at its natural width.

```d2
rollout: Checkout {
  layout: grid {
    widths: fit 2 1
    gap: 8
    padding: 20
  }
  East
  Payments
  Live
  West
  Search
  Queued
}
```

This leaves 8 px between cells and at least 20 px inside the frame. Without `padding`, the left and right insets follow `horizontal-gap`, and the top and bottom follow `vertical-gap`. Both gaps default to 40 px.

When six cells need four rows, use `layout: grid {heights: 1 1 1 4; flow: column}` to put the fourth cell in the tall row. Row flow leaves the fourth row empty.

Declare legends with `vars.d2-legend`. Because `a -> b` adds three entries (two shapes + one edge), set `style.opacity: 0` on dummy endpoints when you only want a connection style in the legend:

```d2
vars: {
  d2-legend: "Legend" {
    svc: "Stateless service"
    db: "Stateful store" {shape: cylinder}
    x -> y: "Async event" {style.stroke-dash: 4}
    x.style.opacity: 0
    y.style.opacity: 0
  }
}

services: "Microservices" {
  layout: grid {columns: 2; gap: 24}
  auth: "Auth"
  billing: "Billing"
  orders: "Orders"
  notify: "Notifications"
}

ledger: "Ledger DB" {shape: cylinder}
services.billing -> ledger: "event" {style.stroke-dash: 4}
```

---

## 4. Sequence Diagram v2

Actors appear in order of first use. Declare them first to choose their order. Use `shape: actor-group` to group participants and `shape: edge-group` to frame messages. Frames share actors. Keep each alternative's messages together.

```d2
layout: sequence

client: "Web client"
api: "API"
db: "Orders DB"

client -> api.handle: "POST /orders"
api.handle -> db: "insert" {
  annotation: "p99 < 12ms"
}
result: "Insert result" {
  shape: edge-group {branched: true; numbered: true}
  saved: Saved {
    db -> api.handle: "ok" {style.stroke-dash: 3}
    api.handle -> client: "201 Created" {style.stroke-dash: 3}
  }
  duplicate: Duplicate {
    db -> api.handle: "duplicate key" {style.stroke-dash: 3}
    api.handle -> client: "409 Conflict" {style.stroke-dash: 3}
  }
}
```

In v0.12, `layout.numbered` defaults to `paired` (filled requests and outlined dashed replies). Choose `filled`, `tinted`, `inline` or `false` on the diagram. On a branched frame, `numbered: true` starts both paths at the same number, here `3a` and `3b`. To edit the first reply in Saved, use `result.saved.(db -> api.handle)[0]`.

- Use `api.handle` for an activation, `api.note: "Queued" {shape: page}` for a note and `api -- api: "2 seconds"` for a local wait. For a long exchange, repeat headers midway with `checkpoint.shape: sequence-diagram-checkpoint` or at the bottom with `layout.mirrored: true`.
- Send to `worker.create` and `worker.delete` to start and end a lifeline. For a worker used in only one alternative, keep both events in that branch. To keep an ordinary activation named `create` or `delete`, quote the key (e.g. `worker."create"`) or declare the span explicitly.
- Set `vertical-gap: 0` to share a row where wires can fit. On a one-way message between actors, `height: 120` slants the arrow down 120 pixels. Adding `vertical-gap: -40` starts the next item 40 pixels before delivery.
- To show a lost reply, use `api -> client: "201" {target-arrowhead.shape: cross; width: 90}`. Without `width`, the cross lands on the recipient.

---

## 5. Physical SQL Schema (`shape: sql-table`)

Use `shape: sql-table` with explicit column types, constraints, and column-to-column foreign-key arrows. Show only columns relevant to the discussion rather than shrinking the whole diagram:

```d2
direction: right

customers: "public.customers" {
  shape: sql-table
  id: uuid {constraint: primary-key}
  email: text {constraint: unique}
}

orders: "public.orders" {
  shape: sql-table
  id: uuid {constraint: primary-key}
  customer_id: uuid {constraint: foreign-key}
  total: "numeric(12,2)"
}

orders.customer_id -> customers.id: "ON DELETE RESTRICT"
```

---

## 6. Layered Architecture & Model-View Reuse

When a system exceeds ~15 shapes, keep the root board scannable and link containers to `layers`:

```d2
direction: right

edge: "Edge"
checkout: "Checkout" {link: layers.checkout}
data: "Data plane"

edge -> checkout -> data

layers: {
  checkout: {
    direction: right
    api: "Orders API"
    queue: "Order queue" {shape: queue}
    worker: "Fulfilment"
    api -> queue -> worker
  }
}
```

For multi-view / C4 architecture docs (`theme: "C4"`, `shape: c4-person`), define shared entities once in `models.d2`, spread-import them (`...@models`), suspend everything, and selectively `unsuspend` only the slice each view needs:

```d2
# Typically imported from a shared models.d2 via: ...@models
shopper: "Shopper" {shape: c4-person}
gateway: "API gateway"
orders: "Order service"
billing: "Billing service"

shopper -> gateway: "HTTPS"
gateway -> orders: "create"
gateway -> billing: "charge"

# Slice to the checkout view only
**: suspend
(** -> **)[*]: suspend
(shopper -> gateway)[*]: unsuspend
(gateway -> orders)[*]: unsuspend
```

---

## 7. SVG Embedding & Static Tooltips

- `<img src="diagram.svg">` disables clickable `link`s and hover `tooltip`s. Use inline `<svg>` (render with `--no-xml-tag --salt=<unique-id>` to avoid CSS/ID collisions on multi-diagram pages) or `<object>` when interactivity matters.
- Pass `--force-appendix` when exporting static PNG/PDF/print diagrams that include `tooltip`s or `link`s so D2 renders them as a numbered appendix.

---

## 8. Migrating from Mermaid, PlantUML, or draw.io

**Redraw idiomatically — do not mechanically transliterate renderer quirks:**

1. Discard source coordinates, inline CSS hacks, and Mermaid `classDef` rainbow colors.
2. Preserve all real components, grouping boundaries, edge directions, and semantic labels.
3. Map Mermaid `subgraph` -> D2 containers; `sequenceDiagram` -> `layout: sequence` + `edge-group`; `erDiagram` -> `shape: sql-table`; huge draw.io canvases -> overview root + `layers.*`.
4. Collapse identical numbered replicas (`worker-1..4` -> `"Worker x4"` with `style.multiple: true`) when simplifying for docs, and briefly note what was merged or moved to a layer.
