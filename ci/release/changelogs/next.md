#### Breaking Changes

- TALA is now the default layout engine across the CLI, Go and D2.js. Dagre and its spacing controls have been removed. Diagrams using the old default may change shape, and explicit Dagre selections need to be updated (`d2 fmt` automatically replaces `vars.d2-config.layout-engine: dagre` with `tala`). ELK remains available. See the [migration guide](https://github.com/d2lang/d2/blob/master/docs/layout-migration.md).

- A property set directly on a shape or connection takes precedence over a class value, and a class value takes precedence over a glob default, even if the glob appears last. If a diagram relied on a glob to override a class, set the property directly or update the class. [#1766](https://github.com/d2lang/d2/issues/1766)

#### Features 🚀

#### Improvements 🧹

#### Bugfixes ⛑️

- Shared imports and repeated class applications no longer use up the default variable-substitution budget. This restores diagrams that failed to compile after upgrading from v0.9.0. [#3198](https://github.com/d2lang/d2/issues/3198)
- A shape with `shape: hierarchy` takes the styles a rectangle takes, including `style.3d` and `style.double-border`, and is drawn like a rectangle, with the same rounded corners. [#3290](https://github.com/d2lang/d2/pull/3290)

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
