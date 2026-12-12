#### Breaking Changes

- TALA is now the default layout engine across the CLI, Go and D2.js. Dagre and its spacing controls have been removed. Diagrams using the old default may change shape, and explicit Dagre selections need to be updated (`d2 fmt` automatically replaces `vars.d2-config.layout-engine: dagre` with `tala`). ELK remains available.

- A property set directly on a shape or connection takes precedence over a class value, and a class value takes precedence over a glob default, even if the glob appears last. If a diagram relied on a glob to override a class, set the property directly or update the class. [#1766](https://github.com/d2lang/d2/issues/1766)

#### Features 🚀

#### Improvements 🧹

#### Bugfixes ⛑️

- Shared imports and repeated class applications no longer use up the default variable-substitution budget. This restores diagrams that failed to compile after upgrading from v0.9.0. [#3198](https://github.com/d2lang/d2/issues/3198)
- A shape with `shape: hierarchy` takes the styles a rectangle takes, including `style.3d` and `style.double-border`, and is drawn like a rectangle, with the same rounded corners. [#3290](https://github.com/d2lang/d2/pull/3290)
- `shape: hierarchy {orthogonal: false}` now curves only the connections of the scope it is written on, not those inside a container it holds. Written on a diagram with containers, it no longer switches the drawing to the layout that ranks the inside of every container in the diagram's direction and curves every connection: that layout is now taken first only when every container also writes the option and runs the diagram's way (a container that writes no direction counts as running down), and it is still used when the drawing is too large for the ordinary layout. Otherwise the drawing is laid out as with plain `shape: hierarchy`, and connections inside a container that does not write the option stay orthogonal. Where the ordinary layout draws them, the curves run the way their scope is laid out, keep clear of container labels and of other connections' ends, and keep their labels off container borders and off other connections' lines. A curve that would pass through more shapes than the route it replaces follows that route instead, with rounded corners; so does one that would cross more connections than that route, or as many while meeting a shape almost along its side, where the route passes through no more shapes.

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
