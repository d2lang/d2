#### Breaking Changes

- TALA is now the default layout engine across the CLI, Go and D2.js. Dagre and its spacing controls have been removed. Diagrams using the old default may change shape, and explicit Dagre selections need to be updated (`d2 fmt` automatically replaces `vars.d2-config.layout-engine: dagre` with `tala`). ELK has been removed too, so TALA is the only built-in layout engine; `d2 fmt` rewrites `layout-engine: elk` to `tala`, and the deprecated `getELKGraph` D2.js export is gone.
- `shape: sequence-diagram` now numbers arrows by default. Omitting `numbered` or setting it to `true` selects `paired`. Set `shape.numbered: false` to hide numbers or `shape.numbered: inline` for text prefixes. Waits (`--`) no longer consume a number. The legacy `sequence_diagram` spelling is unchanged.

- A property set directly on a shape or connection takes precedence over a class value, and a class value takes precedence over a glob default, even if the glob appears last. If a diagram relied on a glob to override a class, set the property directly or update the class. [#1766](https://github.com/d2lang/d2/issues/1766)
- In `shape: sequence-diagram`, the implicit targets `Worker.create` and `Worker.delete` now start and end the actor's lifeline. To keep an ordinary activation, quote the last component (`Worker."create"` or `Worker."delete"`) or declare the span explicitly. The legacy `sequence_diagram` spelling keeps its existing behavior.

- Connection edits now require an index. Use `(a -> b)[0]: null` to delete the first connection or `(a -> b)[*]: null` to delete all matches. The same rule applies to `suspend`, `unsuspend` and dotted properties. Replace `(a -> b).style.stroke: red` with `a -> b: {style.stroke: red}` to declare a new red connection or `(a -> b)[0].style.stroke: red` to recolor the first one.

#### Features 🚀

- Declare a named port with `Payments.charge.shape: port` and connect to it with `Checkout -> Payments.charge`. Multiple wires can share the same point or continue inside the box. Set `shape.side` to pick a face and `shape.marker` to choose a square, a tab or a bare endpoint.
- Slant a one-way message in a `sequence-diagram` with `Shop -> Bank: Pay {height: 24}`. The receiver is 24 pixels lower than the sender. The next gap starts at receipt.
- A later message can now arrive first between the same two participants in a `sequence-diagram`. Use a negative `vertical-gap` on the first message and a shorter `height` on the next. Message numbers follow send order.
- Create an actor on the row of its first message with `Queue -> Worker.create: Start`. End its lifeline with `Queue -> Worker.delete: Retire`. Checkpoints and mirrored headers repeat only the actors present at that point. [#2633](https://github.com/d2lang/d2/issues/2633)
- Use `--sequence-width 640` or `D2_SEQUENCE_WIDTH=640` to fit a standalone sequence diagram into a column. D2 wraps plain message text and warns when the content still needs more space. Go callers can set `CompileOptions.SequenceWidth`.
- **Claude Code plugin.** Run `/plugin marketplace add d2lang/d2` and then `/plugin install d2@d2lang` to install the D2 agent skill and the D2 MCP server together. [MCP and AI tools](https://d2lang.com/tour/mcp/)

#### Improvements 🧹

- V2 sequence diagrams use finer participant outlines, rounded activation bars and centered frame titles. Dashed one-way messages default to open arrowheads. Explicit styles still take precedence.
- Standalone v2 sequences default to 24 pixels of outer padding. Use `--pad 100` to keep the previous margin. Actor lanes use the tightest spacing that fits the messages. Activation captions try the opposite side before making extra room.
- Undirected v2 messages such as `Shop -- Bank: Wait 2 seconds` default to a dotted separator with a centered caption. Explicit styles still take precedence.
- Choose `paired`, `filled`, `tinted` or `inline` for `shape.numbered`. Paired markers are filled for calls and outlined for dashed, single-headed replies.
- V2 sequences place branch guards below the frame title and use theme colors for native code labels and fenced code in Markdown.
- In a standalone sequence diagram, `--sequence-width` also wraps plain auto-sized page notes, including notes shared across adjacent participants.

#### Bugfixes ⛑️

- TALA keeps facing ports aligned when a branch can connect directly to an outer wire without crossing the other connections.
- The CLI rejects output paths ending in `.d2` regardless of case. Running `d2 --watch first.d2 second.d2` now leaves the second source file untouched. [#774](https://github.com/d2lang/d2/issues/774)
- Shared imports and repeated class applications no longer use up the default variable-substitution budget. This restores diagrams that failed to compile after upgrading from v0.9.0. [#3198](https://github.com/d2lang/d2/issues/3198)
- A shape with `shape: hierarchy` takes the styles a rectangle takes, including `style.3d` and `style.double-border`, and is drawn like a rectangle, with the same rounded corners. [#3290](https://github.com/d2lang/d2/pull/3290)
- `shape: hierarchy {orthogonal: false}` now curves only the connections of the scope it is written on, not those inside a container it holds. Written on a diagram with containers, it no longer switches the drawing to the layout that ranks the inside of every container in the diagram's direction and curves every connection: that layout is now taken first only when every container also writes the option and runs the diagram's way (a container that writes no direction counts as running down), and it is still used when the drawing is too large for the ordinary layout. Otherwise the drawing is laid out as with plain `shape: hierarchy`, and connections inside a container that does not write the option stay orthogonal. Where the ordinary layout draws them, the curves run the way their scope is laid out, keep clear of container labels and of other connections' ends, and keep their labels off container borders and off other connections' lines. A curve that would pass through more shapes than the route it replaces follows that route instead, with rounded corners; so does one that would cross more connections than that route, or as many while meeting a shape almost along its side, where the route passes through no more shapes.

#### D2.js (unreleased)

- Pass `{ sequenceWidth: 640 }` to `compile` or `renderSVG` to fit a standalone sequence diagram to a target width in pixels, including padding. For messages and notes, `label` retains the source text and `wrappedLabel` holds any display wrapping.

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
