#### Features 🚀

#### Improvements 🧹

- **Grid syntax.** Flat grid keys are deprecated and will be removed in D2 1.0. Existing diagrams keep their layout and now show a warning.

- **Large diagrams.** More layers and scenarios can share a stylesheet, inherit shapes and apply wildcard styles before hitting the compiler’s expansion limits. [#3198](https://github.com/d2lang/d2/issues/3198)

#### Bugfixes ⛑️

- **ASCII diagrams.** Long labels on vertical connections move aside instead of overwriting a neighboring box. [#3523](https://github.com/d2lang/d2/issues/3523)

- **TALA flowcharts.** TALA no longer groups the outcomes of a decision on one side of a diamond when each connection can use its own corner. This avoids unnecessary bends at forks and joins.

- **SVG accessibility.** The title now names the image and the description is available separately. A lone title, description or tooltip label no longer doubles as both the name and description in Chromium.

- **Rounded images.** SVG clip paths now end at the close command so strict path readers can import them.

- **Animated sketches.** Reused shapes and arrows keep their colors and rounded strokes in browsers that isolate styles inside SVG `<use>` instances.

- **Connection selectors.** Pass `edge.SourceID()` and `board.BoardPath()` to `d2oracle.GetEdge` and editing functions. A render ID from `AbsID()` can select a different connection after `null` or `suspend`, or omit a column or class member. `Create` and arrow changes through `Rename` now return the actual source selector. Reconnecting a wire keeps indexed styles with their original connections.

- Imports: `near` keys of a shape imported into another shape (`a: @b`, `a: {...@b}`) now keep pointing at the right shape. Fixes [#1744](https://github.com/d2lang/d2/issues/1744).

- **Line breaks in annotations and positioned tooltips.** Use `\n` in a string to start a new line, just like `<br/>`. Markdown blocks keep their usual line wrapping. [#3199](https://github.com/d2lang/d2/issues/3199)
- **Unicode labels.** Cyrillic and Greek labels use the width of each character in your chosen font. [#3489](https://github.com/d2lang/d2/issues/3489)
- **Animated crow's feet.** `style.animated: true` keeps the moving dashes on the shaft, including a sketched crow's foot. The circle, bar, and claws stay solid, and the animation starts after the arrowhead instead of running through it. [#653](https://github.com/d2lang/d2/issues/653)
- **Crow’s feet in PNG.** The lines of a crow’s foot now stop at the shape border, just as they do in SVG.
- **Multi-board output without an extension.** `d2 input.d2 out` for a diagram with layers, scenarios or steps now writes `out/index`, `out/<board>` and so on, the same SVG default as a single board. It used to leave every file under its temporary staging name, such as `index.d2-board-output-123`. [#3509](https://github.com/d2lang/d2/pull/3509)

<a name="d2js"></a>

#### D2.js 0.5.1

- Set `omitVersion: true` in `compile()` or `render()` to omit the SVG version marker. When compiling, pass the returned `renderOptions` to `render()`.

- `compile()` exposes `diagram.boardPath` and `connection.sourceID` for source edits. `connection.id` still identifies the rendered wire.
- **Grid labels.** A shape with an icon outside it now centers its label by default. [#1495](https://github.com/d2lang/d2/issues/1495)

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
