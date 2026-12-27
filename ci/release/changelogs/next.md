#### Breaking Changes

- **TALA only.** TALA is now the only built-in layout engine across the CLI, Go and D2.js. Dagre and ELK have been removed, along with Dagre's spacing controls, the `--elk-*` flags and the deprecated `getELKGraph` D2.js export. Diagrams using the old default may change shape. `d2 fmt` rewrites `vars.d2-config.layout-engine: dagre` or `elk` to `tala`. D2 warns about retired ELK options in `vars.d2-config.data`. Remove those options after migrating.

#### Features 🚀

#### Improvements 🧹

- **Migration warnings.** Validation now flags deprecated spellings in unused classes and exact filters even when a selector has no matches. Layout filters suggest `&layout`.

- **Grid syntax.** Flat grid keys are deprecated and will be removed in D2 1.0. Existing diagrams keep their layout and now show a warning.

- **Large diagrams.** More layers and scenarios can share a stylesheet, inherit shapes and apply wildcard styles before hitting the compiler’s expansion limits. [#3198](https://github.com/d2lang/d2/issues/3198)

#### Bugfixes ⛑️

- **Keyword casing.** Mixed-case text transforms, fill patterns, boolean styles and named label, icon and tooltip positions now render like their lowercase forms. Filters recognize mixed-case built-in names such as `&Leaf` and `&Src`. Labels, URLs and endpoint IDs keep their original spelling.

- **Text diagrams.** Long connection labels leave nearby boxes and other labels intact. [#3523](https://github.com/d2lang/d2/issues/3523)

- **Grid labels.** A shape with an icon outside it now centers its label by default. [#1495](https://github.com/d2lang/d2/issues/1495)

- **Sequence legends.** A legend placed with a fixed `near` such as `bottom-center` can use `layout: grid`. Actors on the timeline still cannot use a grid.

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
