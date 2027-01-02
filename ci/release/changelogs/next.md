#### Breaking Changes

- **TALA only.** TALA is now the only built-in layout engine across the CLI, Go and D2.js. Dagre and ELK have been removed, along with Dagre's spacing controls, the `--elk-*` flags and the deprecated `getELKGraph` raw WebAssembly export. Diagrams using the old default may change shape. `d2 fmt` rewrites `vars.d2-config.layout-engine: dagre` or `elk` to `tala`. D2 warns about retired ELK options in `vars.d2-config.data`. Remove those options after migrating.

- **Sequence diagrams and hierarchies.** Replace `shape: sequence-diagram` with `layout: sequence` and `shape: hierarchy` with `layout: hierarchical`. Move diagram options and exact filters to `layout` too. For the older `shape: sequence_diagram`, [review the timeline](https://github.com/d2lang/d2/blob/master/docs/sequence-diagrams.md#migrating-an-existing-diagram). Mark message groups with `shape: edge-group` and notes with `shape: page`. Use `layout.numbered: false` to hide message numbers.
- **Grids.** Move `grid-rows`, `grid-columns`, `grid-map` and `grid-gap` to `rows`, `columns`, `map` and `gap` inside `layout: grid`. Move grid `horizontal-gap` and `vertical-gap` there too. Sequence spacing still works. If columns came first, start with `flow: column`. Check [single-axis grids](https://github.com/d2lang/d2/blob/master/docs/layout.md#compatibility) for changes in cell placement.
- **Shapes, SQL and themes.** Use `sql-table`, `stored-data`, `primary-key` and `foreign-key` in declarations and exact filters. Replace `theme-id` and `dark-theme-id` in `vars.d2-config` with `theme` and `dark-theme`. Numeric theme IDs still work.

- **Arrows and wildcards.** Write `<-` and `<->` for left and two-way arrows. Replace a separate `-*` with `--` for a line. Quote shape names that contain comparisons, such as `"latency < 100ms"`. A star touching an arrow belongs to the endpoint. For example, `app --*db` matches all names ending in `db`. Use `app -- db` for a single shape.

- **Board names and filters.** Links, render targets, editor references, class filters and endpoint IDs now match regardless of case. Give sibling boards distinct names across layers, scenarios and steps. In `&src` and `&dst`, use `api.east` for a path and `"api.east"` for a single name containing a dot. Check [filters](https://d2lang.com/tour/globs/#connection-endpoint-filters) before using `null` to delete matches.

#### Features 🚀

#### Improvements 🧹

- **Hierarchical layout.** TALA now lays out explicitly ranked boards in a single pass through the engine when possible. It orders branches across containers and reserves room for turns and labels between ranks. This speeds up diagrams where many hosts connect to the same services.

#### Bugfixes ⛑️

- **SVG icons.** PNG, GIF, PDF and PPTX exports now accept icons with `em` units on the outer SVG's width or height, including Iconify's `1em` icons. [#3616](https://github.com/d2lang/d2/issues/3616)

- **Keyword casing.** Mixed-case text transforms, fill patterns, boolean styles and named label, icon and tooltip positions now render like their lowercase forms. Filters recognize mixed-case built-in names such as `&Leaf` and `&Src`. Labels, URLs and endpoint IDs keep their original spelling.

#### D2.js 0.6.0

- `@d2lang/d2` now uses TALA by default. Remove `layout: "dagre"` and `layout: "elk"` from compile options and saved settings.
- Use `layout: grid` or `layout: sequence` in the diagram source. The JavaScript `layout` option selects the engine for the document.
