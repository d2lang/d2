---
name: d2
description: Create, edit, review, and animate software diagrams with D2 (architecture, sequence diagrams, SQL/ER schemas, UML classes, grids, multi-board layers/scenarios/steps, and annotated explainers). Also converts Mermaid, PlantUML, or draw.io diagrams into clean, diffable .d2 source.
license: MPL-2.0
---

# D2

D2 turns declarative text into software diagrams: architecture, sequence, entity-relationship/SQL, UML class, grids, and step-by-step animated explainers.

**Do not use D2 for** bar/line/scatter charts, Gantt charts, mind maps, or plain lists that read better as a Markdown table.

---

## 1. Closed Verification Loop

Never return a diagram without compiling and looking at the rendered output. D2 renders `.svg`, `.png`, `.pdf`, `.gif`, and `.txt` natively with **no browser or Chromium** (`.mp4`/`.webm` uses FFmpeg >= 5.1). Put scratch previews in `/tmp`; save final `.d2` source alongside exported deliverables so diagrams stay editable and diffable.

- **If `d2 mcp` tools are available**, prefer `check` (with `"warn": ["unmatched-glob", "overwritten-style"]`) -> `render` (PNG) -> visual review. For animations, also run `lint_motion` and `storyboard`. Call `guide(topic="reference")` when you need the full shape/theme/keyword catalog.
- **Otherwise use the local `d2` CLI**:
  1. Validate source and catch unused globs or overwritten styles:
     ```bash
     d2 validate --warn unmatched-glob --warn overwritten-style diagram.d2
     ```
  2. Render a preview PNG (`--layout=tala` for nested containers) and open it to inspect visually:
     ```bash
     d2 --layout=tala diagram.d2 /tmp/d2-preview.png
     ```
  3. For animated diagrams (`steps`, `scenarios`, or `animate-interval`), inspect pacing and continuity before finishing:
     ```bash
     d2 lint --motion diagram.d2
     d2 storyboard diagram.d2 /tmp/d2-storyboard.png
     ```
  4. Format final source with `d2 fmt diagram.d2` before exporting the requested output (`.svg`, `.png`, `.pdf`, `.gif`, `.mp4`, `.webm`, `.txt`).

### Visual review checklist (restructure before tweaking styles)

Inspect the rendered PNG or storyboard for:
- **Thin strip / extreme aspect ratio (>3:1)**: the most common layout defect. Do not just flip `direction` (that only rotates the strip). Reshape in order: (1) merge stages to <=5 nodes along the main spine, (2) wrap unordered peers with `layout: grid` (never grid an ordered edge-heavy pipeline), or (3) split into `layers`.
- **Clipped, tiny, or overlapping labels** and **tangled crossings**: regroup containers, try `--layout=elk`, or check `d2 layout <engine>` for spacing knobs.
- **Equal-loudness clutter** where nothing stands out.
- **Broken or unsupported icons**: never guess `icons.d2lang.com` URLs, and avoid unverified external SVGs (D2's built-in PNG renderer supports a tighter SVG subset than browsers).

---

## 2. Layout Engines & Visual Taste

1. **Choose the right layout engine**:
   - Use `tala` (`vars.d2-config.layout-engine: tala`) for container-heavy architecture diagrams and step animations. Set `layout: hierarchical` on the diagram or a container for a layered flow, `layout: orthogonal` for regular TALA placement, or leave it on `auto`. Per-container `direction`, `top`/`left`, and object-relative `near: other_shape` work **only in TALA**.
   - `elk`: switch to ELK when strict left-to-right order matters on symmetric or bidirectional graphs (if TALA flips flow direction) or on dense >100-node diagrams.
   - `dagre`: fast default for simple flat DAGs (does not support container `width`/`height` or ancestor-to-descendant edges).
2. **One focal accent, quiet neutrals, dark-mode safety**: start from a calm theme (`theme: "Neutral Grey"` or `"Neutral Default"`) and define semantic `classes` so **at most 1-2 focal nodes or paths** carry an accent. Avoid rainbow fills, `shadow: true`, and `3d: true` unless requested. **Never pair `dark-theme` with hardcoded light `style.fill` hexes in `classes`** (classes do not branch on dark mode — use `theme-overrides` + `dark-theme-overrides` and stroke-only emphasis for dual-mode diagrams). Set `style.fill: transparent` at root when embedding on slides or mixed backgrounds.
3. **Keep boards digestible**: aim for <=12-15 shapes on an overview board. Push subsystem detail into linked `layers` instead of cramming 30+ boxes onto one canvas.
4. **Short, scannable labels**: concise node names; 1-3 word edge labels (`HTTPS`, `writes`, `OrderPlaced`). Use `direction: right` for flows and `direction: down` for hierarchies.
5. **Make SVGs accessible** by giving diagrams for docs, READMEs, or the web a short `vars.d2-config.title` and a `vars.d2-config.description` that explains what the diagram shows. For an HTML `<img>`, supply `alt` on the page too.

---

## 3. D2 syntax and limits

Check the version used to render the diagram (`d2 --version` for the CLI). The `layout` keyword, named ports, connections to connections and `--sequence-width` require D2 v0.12+. For v0.11, use `shape: sequence-diagram`, `shape: hierarchy` and `grid-columns` or `grid-rows`. Use ordinary shapes for junctions and validate with the target version.

1. Use plain identifiers (`a-z`, `0-9`, `_`, `-`) for keys and quoted strings for visible labels: `api: "API gateway"`.
2. Quote any key or label containing punctuation (`.`, `:`, `{`, `#`, `<`, `;`). Dots nest containers (`main.go` creates `main { go }`; write `"main.go"`).
3. Declare containers before connecting into them, and reference nested shapes by full path from root (`core.orders`). Inside a container, `_` refers to its parent.
4. Use `layout: sequence` in v0.12+, `shape: edge-group` for sequence message groups, `shape: sql-table` for tables and `vars.d2-config.theme` / `dark-theme` for themes. Quote object IDs named `"layout"` or `"grid-map"` everywhere they appear.
5. Restyle an existing edge by index (`(a -> b)[0].style.stroke: "#bf4520"`, or `(core.gateway -> core.orders)[0].style.stroke: ...` for nested edges) instead of repeating `a -> b`, which creates a second edge.
6. For a named point on a rectangle, square, diamond or hierarchy, declare `api.http.shape: port` and connect `client -> api.http`. Set `shape: port {side: left; icon: tab}` for a caption on the left border. Use column names directly for SQL tables.
7. To branch off a connection, write `a -> b` and then `(a -> b)[0] -> log`. Either end can reference a connection between shapes or ports on the same board. Use a numeric index. Branches, sequence messages and legend entries cannot serve as attachment points.
8. Use globs for defaults, classes for reusable styles and direct properties for exceptions. In D2 v0.12, a direct value overrides a class and a class overrides a glob, even if the glob appears last.
9. In `layout: sequence`, D2 v0.12 numbers arrows in send order by default (`paired`). Use `--` for an unnumbered wait, `style.stroke-dash: 3` on an arrow for a reply and `layout.numbered: false` to hide numbers. For a narrow column, try `d2 --sequence-width 640 diagram.d2 diagram.svg` on a standalone sequence.
10. For grid spans, repeat a name in `layout.map` to fill a rectangle. Use `_` for an empty cell. For column proportions, try `layout: grid {widths: fit 2 1}`.

**What D2 does not support (do not waste retries working around these):**
- One shape cannot belong to two overlapping containers simultaneously (no Venn overlap — use an external shared node or `class` + `annotation.shape: lasso`).

```d2
vars: {
  d2-config: {
    layout-engine: tala
    theme: "Neutral Grey"
    title: "Checkout Request Flow"
    description: "Shopper requests pass through the edge gateway to the Order Service and Postgres."
  }
}

direction: right

classes: {
  focal: {
    style.fill: "#fdf1ed"
    style.stroke: "#bf4520"
    style.stroke-width: 2
  }
  store: {
    shape: cylinder
    style.fill: "#f4f5f7"
    style.stroke: "#4f5d75"
  }
}

user: "Shopper" {shape: person}

core: "Core platform" {
  gateway: "API gateway"
  orders: "Order service" {class: focal}
  orders_db: "Orders DB" {class: store}

  gateway -> orders: "POST /orders" {style.stroke: "#bf4520"}
  orders -> orders_db: "write"
}

user -> core.gateway: "HTTPS"
```

### Common pitfalls

| Mistake | Why it fails | Fix |
|---|---|---|
| `api.v2 -> db` | `.` creates nested containers | `"api.v2" -> db` |
| `nginx:1.25 -> app` | `:` starts a label | `"nginx:1.25" -> app` |
| `a -> b: GET /u/{id}` | `{` opens a map | `a -> b: "GET /u/{id}"` |
| `a: C# service` | `#` starts a comment | `a: "C# service"` |
| `direction: LR` / `subgraph` | Mermaid syntax | `direction: right` / `grp: { ... }` |
| `shape: database` | Not a shape name | `shape: cylinder` |
| `fill: red` / `color: white` | Missing `style.` / wrong key | `style.fill: red` / `style.font-color: white` |
| `x.class: servce` | Silent typo (unstyled) | Use the declared class name, `x.class: service`. `d2 validate` does not report this, so check the render |

Run `d2 themes` or `d2 layout` for the full built-in catalog.

---

## 4. Deeper References (Load Only When Needed)

- **Brand & dark-mode themes (`...@brand`), globs/filters, named ports, connection branches, grids, legends (`vars.d2-legend`), model-view reuse (`suspend`/`unsuspend`), Sequence v2, SQL tables, layers, SVG embedding, or Mermaid/PlantUML/draw.io migration** -> read `references/patterns.md`.
- **Animated explainers, `steps`/`scenarios`, overlay `annotation` marks/captions, icon streams, and `d2 storyboard` / `d2 lint --motion`** -> read `references/animation.md`.
