#### Features 🚀

#### Improvements 🧹

- **Grid syntax.** Flat grid keys are deprecated and will be removed in D2 1.0. Existing diagrams keep their layout and now show a warning.

- **Large diagrams.** More layers and scenarios can share a stylesheet, inherit shapes and apply wildcard styles before hitting the compiler’s expansion limits. [#3198](https://github.com/d2lang/d2/issues/3198)

#### Bugfixes ⛑️

- **ASCII diagrams.** Long labels on vertical connections move aside instead of overwriting a neighboring box. [#3523](https://github.com/d2lang/d2/issues/3523)

- **Grid labels.** A shape with an icon outside it now centers its label by default. [#1495](https://github.com/d2lang/d2/issues/1495)

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
