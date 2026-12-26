#### Breaking Changes

- **TALA only.** TALA is now the only built-in layout engine across the CLI, Go and D2.js. Dagre and ELK have been removed, along with Dagre's spacing controls, the `--elk-*` flags and the deprecated `getELKGraph` D2.js export. Diagrams using the old default may change shape. `d2 fmt` rewrites `vars.d2-config.layout-engine: dagre` or `elk` to `tala`. D2 warns about retired ELK options in `vars.d2-config.data`. Remove those options after migrating.

#### Features 🚀

- **Batch export.** `--out-dir` compiles one or more input files into a directory, naming each output after its input (`d2 --out-dir=out ./diagrams/*.d2`). `--out-format` picks the format of every output (default `svg`). [#13](https://github.com/d2lang/d2/issues/13)

#### Improvements 🧹

- **Grid syntax.** Flat grid keys are deprecated and will be removed in D2 1.0. Existing diagrams keep their layout and now show a warning.

- **Large diagrams.** More layers and scenarios can share a stylesheet, inherit shapes and apply wildcard styles before hitting the compiler’s expansion limits. [#3198](https://github.com/d2lang/d2/issues/3198)

#### Bugfixes ⛑️

- **Text diagrams.** Long connection labels leave nearby boxes and other labels intact. [#3523](https://github.com/d2lang/d2/issues/3523)

- **Grid labels.** A shape with an icon outside it now centers its label by default. [#1495](https://github.com/d2lang/d2/issues/1495)

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
