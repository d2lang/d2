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
| `grid` | Fill a matrix in declaration order. |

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
  and column flow adds columns. The order of the keys has no effect.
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

The map determines both dimensions and fill order. Leave out `rows`,
`columns` and `flow`. Put `map` directly on the container because it declares
objects. A class can still supply the layout mode and gaps.

## Hierarchical options

`direction` sets the direction of the ranks. Hierarchical placement uses
right-angle connections by default. Use `layout: hierarchical {orthogonal: false}`
to allow direct or curved connections while keeping the ranks.

## Compatibility

- Quote an object named `"layout"` wherever you declare or reference it,
  including in paths and connections such as `"layout".input -> render`.
- Existing `shape: hierarchy` and flat grid declarations still work. When
  migrating a two-axis grid, use `flow: column` if `grid-columns` came first.
  A legacy single-axis grid can balance tracks unevenly. The new grid
  always uses a regular matrix.
- On builds with multiple engines, `hierarchical` and `orthogonal` select
  TALA for the document. Remove explicit Dagre or ELK settings before
  using either mode. Omission and `layout: auto` use the usual engine
  default.

[See all four modes together](examples/layout.d2).
