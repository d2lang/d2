#### Features 🚀

#### Improvements 🧹

- **Hollow arrowheads.** `circle`, `diamond`, `box`, unfilled `triangle`, `cf-one` and `cf-many` arrowheads are now see-through instead of painted with the diagram background, so they no longer leave a patch on a filled container or shape. [#635](https://github.com/d2lang/d2/issues/635)

#### Bugfixes ⛑️

- **Annotation line breaks.** A `\n` in an annotation string starts a new line, the same way `<br/>` does. A Markdown block keeps the line breaks it was written with. [#3199](https://github.com/d2lang/d2/issues/3199)

<a name="d2js"></a>

#### D2.js 0.5.1

- Use `await using` to dispose of a D2.js worker automatically when its scope exits. [#3313](https://github.com/d2lang/d2/issues/3313)
