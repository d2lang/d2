D2 v0.12.2 straightens connections in grids, formats whole directories and helps you prepare diagrams for 1.0. Dagre, ELK and TALA are all still available. Dagre remains the default.

#### Straighter connections in grids

The same source, rendered with TALA. In v0.12.2 the Workers title moves below the row so the arrow can go straight to macOS.

| v0.12.1 | v0.12.2 |
| --- | --- |
| <img src="https://d2lang.com/img/releases/0.12.2/before.svg" width="455" alt="A bent arrow enters macOS from the left." /> | <img src="https://d2lang.com/img/releases/0.12.2/after.svg" width="455" alt="A straight arrow enters macOS from above." /> |

[D2 source](https://d2lang.com/bespoke-d2/release-0.12.2-grid.d2.txt) · [Open in Playground](https://play.d2lang.com/?script=cyrNzEnhCs8vyk4tKrZSqOZSUMhJrMwvLbFSSC_KTFGoTs7PKc3NA0oZ1wLlfDLzSiuAdG5isn8wkA7PzEvJLy_mquVyAhmkoGunADVLD6IEAA%3D%3D&layout=tala)

#### Improvements 🧹

- **Recursive formatting.** `d2 fmt diagrams/` formats all `.d2` files under `diagrams/`, skipping hidden entries and symlinks. Use `d2 fmt --check --diff .` to preview changes in the current directory. Thanks @AkshitaJ0904 for the original contribution. [#1526](https://github.com/d2lang/d2/issues/1526)
- **Large diagrams.** Layers and scenarios can share more styles, shapes and variables before hitting expansion limits. For large, trusted local files, try `d2 validate --large-diagram diagram.d2` and `d2 --large-diagram diagram.d2`. This can use more memory. [#3198](https://github.com/d2lang/d2/issues/3198)
- **Migration warnings.** Run `d2 validate diagram.d2` to find flat grid keys, Dagre and ELK settings in the source, and deprecated spellings in unused classes and filters that match nothing. Existing diagrams still work. See the [1.0 migration guide](https://d2lang.com/tour/migrating-to-1-0/) for changes that need a manual check.
- **Dependencies.** Release builds use Go 1.27.5 and update `regexp2` to v2.19.0.

#### Bugfixes ⛑️

- **Connections to grid cells.** TALA can align a grid with the shape connected to one of its cells. An automatic grid title can move below the cells to keep a connection from above straight. [#3598](https://github.com/d2lang/d2/issues/3598)
- **Grid connections.** Container titles move aside for incoming connections when there’s room. Arrows from one cell to a row of nested shapes can now share a centered branch. [#1995](https://github.com/d2lang/d2/issues/1995)
- **Nested grids.** TALA removes unnecessary bends after spacing the lines, even when another connection crosses them. A branch can join the first clear stretch of its host. Connections can take an open gap between panels or stay in a gutter inside a shared grid. [#3605](https://github.com/d2lang/d2/issues/3605) [#3604](https://github.com/d2lang/d2/issues/3604)
- **Grid labels.** A shape with an icon outside it now centers its label by default. [#1495](https://github.com/d2lang/d2/issues/1495)
- **Sequence legends.** A legend placed with a fixed `near` such as `bottom-center` can use `layout: grid`. Actors on the timeline still cannot use a grid.
- **Imports.** Shapes and connections imported into a container now link to the correct board. Importing another file preserves existing links and image paths. [#3600](https://github.com/d2lang/d2/issues/3600)
- **Text diagrams.** Long connection labels leave nearby boxes and other labels intact. [#3523](https://github.com/d2lang/d2/issues/3523)
- **Board targets.** When a child board has the same name as its parent, an explicit path to the child now renders that child in the CLI, Go and D2.js.

#### API changes

- **Go.** Use `d2ir.OverlayMap` in place of `d2ir.OverlayField` and `d2ir.OverlayEdge`. The deprecated test helpers `d2graph.CompareSerializedGraph`, `CompareSerializedObject` and `CompareSerializedEdge` have been removed. After a serialization round trip, check the properties your test depends on.
- **WebAssembly.** The deprecated raw `getObjOrder` export has been removed. Go integrations can still use `d2oracle.GetObjOrder`.

#### D2.js 0.5.2

- `@d2lang/d2@0.5.2` bundles D2 v0.12.2. It includes the grid, board selection, import and compiler fixes above. Existing `layout: "dagre"`, `layout: "elk"` and `layout: "tala"` options still work.
