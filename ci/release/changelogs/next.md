#### Features 🚀

#### Improvements 🧹

- **Hollow arrowheads.** `circle`, `diamond`, `box`, unfilled `triangle`, `cf-one` and `cf-many` arrowheads are now see-through instead of painted with the diagram background, so they no longer leave a patch on a filled container or shape. [#635](https://github.com/d2lang/d2/issues/635)

#### Bugfixes ⛑️

- Imports: `near` keys of a shape imported into another shape (`a: @b`, `a: {...@b}`) now keep pointing at the right shape. Fixes [#1744](https://github.com/d2lang/d2/issues/1744).

- **Annotation line breaks.** A `\n` in an annotation string starts a new line, the same way `<br/>` does. A Markdown block keeps the line breaks it was written with. [#3199](https://github.com/d2lang/d2/issues/3199)

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
