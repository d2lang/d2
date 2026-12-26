#### Features 🚀

#### Improvements 🧹

- **Grid syntax.** Flat grid keys such as `grid-columns: 2` now warn ahead of removal in D2 1.0. Existing diagrams keep their layout. Use `layout: grid {columns: 2}` for new diagrams. [Migration guide](https://github.com/d2lang/d2/blob/master/docs/layout.md#migrating-a-grid)

- **Large diagrams.** More layers and scenarios can share a stylesheet, inherit shapes and apply wildcard styles before hitting the compiler’s expansion limits. [#3198](https://github.com/d2lang/d2/issues/3198)

#### Bugfixes ⛑️

- **Grid labels.** A shape with an icon outside it now centers its label by default. [#1495](https://github.com/d2lang/d2/issues/1495)

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
