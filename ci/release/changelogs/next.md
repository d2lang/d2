#### Breaking Changes

- A property set directly on a shape or connection takes precedence over a class value, and a class value takes precedence over a glob default, even if the glob appears last. If a diagram relied on a glob to override a class, set the property directly or update the class. [#1766](https://github.com/d2lang/d2/issues/1766)

#### Features 🚀

#### Improvements 🧹

#### Bugfixes ⛑️

- Imports: `near` keys of a shape imported into another shape (`a: @b`, `a: {...@b}`) now keep pointing at the right shape. Fixes [#1744](https://github.com/terrastruct/d2/issues/1744).
- Shared imports and repeated class applications no longer use up the default variable-substitution budget. This restores diagrams that failed to compile after upgrading from v0.9.0. [#3198](https://github.com/d2lang/d2/issues/3198)

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
