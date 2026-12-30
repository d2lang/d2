#### Breaking Changes

- **TALA only.** TALA is now the only built-in layout engine across the CLI, Go and D2.js. Dagre and ELK have been removed, along with Dagre's spacing controls, the `--elk-*` flags and the deprecated `getELKGraph` raw WebAssembly export. Diagrams using the old default may change shape. `d2 fmt` rewrites `vars.d2-config.layout-engine: dagre` or `elk` to `tala`. D2 warns about retired ELK options in `vars.d2-config.data`. Remove those options after migrating.

- **Sequence diagrams and hierarchies.** Replace `shape: sequence-diagram` with `layout: sequence` and `shape: hierarchy` with `layout: hierarchical`. Move diagram options and exact filters to `layout` too. For the older `shape: sequence_diagram`, [review the timeline](https://github.com/d2lang/d2/blob/master/docs/sequence-diagrams.md#migrating-an-existing-diagram). Mark message groups with `shape: edge-group` and notes with `shape: page`. Use `layout.numbered: false` to hide message numbers.
- **Grids.** Move `grid-rows`, `grid-columns`, `grid-map` and `grid-gap` to `rows`, `columns`, `map` and `gap` inside `layout: grid`. Move grid `horizontal-gap` and `vertical-gap` there too. Sequence spacing still works. If columns came first, start with `flow: column`. Check [single-axis grids](https://github.com/d2lang/d2/blob/master/docs/layout.md#compatibility) for changes in cell placement.
- **Shapes, SQL and themes.** Use `sql-table`, `stored-data`, `primary-key` and `foreign-key` in declarations and exact filters. Replace `theme-id` and `dark-theme-id` in `vars.d2-config` with `theme` and `dark-theme`. Numeric theme IDs still work.

- **Go helpers.** Replace `d2ir.OverlayField` and `d2ir.OverlayEdge` with `d2ir.OverlayMap`. The test helpers `d2graph.CompareSerializedGraph`, `CompareSerializedObject` and `CompareSerializedEdge` have been removed. After a serialization round trip, check the specific properties your test relies on.
- **WebAssembly.** The raw `getObjOrder` export has been removed. Go integrations can still use `d2oracle.GetObjOrder`.

- **Arrows and wildcards.** Write `<-` and `<->` for left and two-way arrows. Replace a separate `-*` with `--` for a line. Quote shape names that contain comparisons, such as `"latency < 100ms"`. A star touching an arrow belongs to the endpoint. For example, `app --*db` matches all names ending in `db`. Use `app -- db` for a single shape.

- **Board names and filters.** Links, render targets, editor references, class filters and endpoint IDs now match regardless of case. Give sibling boards distinct names across layers, scenarios and steps. In `&src` and `&dst`, use `api.east` for a path and `"api.east"` for a single name containing a dot. Check [filters](https://d2lang.com/tour/globs/#connection-endpoint-filters) before using `null` to delete matches.

#### Features 🚀

#### Improvements 🧹

- **Recursive formatting.** `d2 fmt diagrams/` formats all `.d2` files under `diagrams/`, skipping hidden entries and symlinks. Use `d2 fmt --check --diff .` to preview changes in the current directory. Thanks @AkshitaJ0904 for the original contribution. [#1526](https://github.com/d2lang/d2/issues/1526)

- **Large diagrams.** More layers and scenarios can share a stylesheet, inherit shapes and apply wildcard styles before hitting the compiler’s expansion limits. [#3198](https://github.com/d2lang/d2/issues/3198)

#### Bugfixes ⛑️

- **Nested grids.** TALA removes unnecessary bends after spacing the lines, even when another connection crosses them. A branch can join the first clear stretch of its host. Connections can take an open gap between panels or stay in a gutter inside a shared grid. [#3605](https://github.com/d2lang/d2/issues/3605) [#3604](https://github.com/d2lang/d2/issues/3604)

- **Grid connections.** Container titles move aside for incoming connections when there’s room. Arrows from one cell to a row of nested shapes can now share a centered branch. [#1995](https://github.com/d2lang/d2/issues/1995)

- **Imports.** Shapes and connections imported into a container now link to the correct board. Importing another file preserves existing links and image paths. [#3600](https://github.com/d2lang/d2/issues/3600)

- **Keyword casing.** Mixed-case text transforms, fill patterns, boolean styles and named label, icon and tooltip positions now render like their lowercase forms. Filters recognize mixed-case built-in names such as `&Leaf` and `&Src`. Labels, URLs and endpoint IDs keep their original spelling.

- **Text diagrams.** Long connection labels leave nearby boxes and other labels intact. [#3523](https://github.com/d2lang/d2/issues/3523)

- **Grid labels.** A shape with an icon outside it now centers its label by default. [#1495](https://github.com/d2lang/d2/issues/1495)

- **Connections to grid cells.** TALA can align a grid with the shape connected to one of its cells. An automatic grid title can move below the cells to keep a connection from above straight. [#3598](https://github.com/d2lang/d2/issues/3598)

- **Sequence legends.** A legend placed with a fixed `near` such as `bottom-center` can use `layout: grid`. Actors on the timeline still cannot use a grid.

#### D2.js 0.6.0

- `@d2lang/d2` now uses TALA by default. Remove `layout: "dagre"` and `layout: "elk"` from compile options and saved settings.
- Use `layout: grid` or `layout: sequence` in the diagram source. The JavaScript `layout` option selects the engine for the document.
