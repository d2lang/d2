#### Breaking Changes

- **Default layout engine.** TALA is now the default layout engine across the CLI, Go and D2.js. Dagre and its spacing controls have been removed. Diagrams using the old default may change shape, and explicit Dagre selections need to be updated (`d2 fmt` automatically replaces `vars.d2-config.layout-engine: dagre` with `tala`). ELK remains available.

#### Features 🚀

#### Improvements 🧹

- **Grid syntax.** Flat grid keys are deprecated and will be removed in D2 1.0. Existing diagrams keep their layout and now show a warning.

- **Large diagrams.** More layers and scenarios can share a stylesheet, inherit shapes and apply wildcard styles before hitting the compiler’s expansion limits. [#3198](https://github.com/d2lang/d2/issues/3198)

#### Bugfixes ⛑️

- **Grid labels.** A shape with an icon outside it now centers its label by default. [#1495](https://github.com/d2lang/d2/issues/1495)

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
