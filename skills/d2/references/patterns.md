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

Globs apply both backward and forward in a file and are case-insensitive. Use `&leaf: true` / `&leaf: false` to separate shapes from containers, and `(* -> *)[*]` / `(** -> **)[*]` to style connections:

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

# Style all connections recursively, then accent one nested edge
(** -> **)[*].style.stroke-width: 1
(core.gateway -> core.orders)[0].style.stroke: "#bf4520"
```

---

## 3. Grids & Legends

Use `grid-columns` / `grid-rows` for **unordered peer catalogs** or to break a wide >3:1 strip. The first key (`grid-columns` vs. `grid-rows`) sets whether cells fill row-by-row or column-by-column. Do not use grids for ordered edge-heavy pipelines.

For explicit placement, use `grid-map` alone. Each line is a row, repeated names span a rectangle, and `.` leaves a hole. D2 infers the dimensions and sizes tracks from their contents. Names declare ordinary children, so labels, styles and edges can refer to them directly. Run `d2 fmt` to align the columns.

```d2
grid-map: |
  Web  Mobile  Logs
  API  API     Logs
  DB   .       Logs
|
Web: Merchant dashboard
grid-gap: 12
```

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
  grid-columns: 2
  grid-gap: 24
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

Declare **all** actors at the top first — including any actor referenced inside an `edge-group` — to lock left-to-right order and avoid misordered lifelines. Use `shape: edge-group` for conditional/retry blocks, `shape: sequence-diagram-checkpoint` to repeat headers in long flows, and message `annotation` for side notes:

```d2
shape: sequence-diagram

client: "Web client"
api: "API"
db: "Orders DB"

client -> api.handle: "POST /orders"
api.handle -> db: "insert" {
  annotation: "p99 < 12ms"
}
db -> api.handle: "ok"

retry: "on transient timeout" {
  shape: edge-group
  api.handle -> db: "insert (idempotent)"
}

api.handle -> client: "201 Created"
```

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
3. Map Mermaid `subgraph` -> D2 containers; `sequenceDiagram` -> `shape: sequence-diagram` + `edge-group`; `erDiagram` -> `shape: sql-table`; huge draw.io canvases -> overview root + `layers.*`.
4. Collapse identical numbered replicas (`worker-1..4` -> `"Worker x4"` with `style.multiple: true`) when simplifying for docs, and briefly note what was merged or moved to a layer.
