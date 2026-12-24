Try D2 in your browser with a [release flowchart](https://d2lang.com/examples/release-flowchart/), a [checkout sequence](https://d2lang.com/examples/checkout-sequence/) or a [database schema](https://d2lang.com/examples/orders-erd/).

#### Features 🚀

- **Array connections.** Write `Fruit -> [Apple; Pear]` to connect Fruit to both shapes. Arrays work on either side and in chains. `[A; B] -> [X; Y]` creates four connections. [#742](https://github.com/d2lang/d2/issues/742)
- **Shape arrays.** Write `[Apple; Pear]: {style.fill: red}` to declare several shapes at once. Each shape gets its own copy of the label, style and contents. `[Apple; Pear].style.fill: red` sets one property and `[Apple; Pear]: null` removes both shapes. [#3533](https://github.com/d2lang/d2/issues/3533)
- Export animations as APNG with `d2 input.d2 out.apng` or `--stdout-format=apng`. APNG plays 60fps motion with lossless full-color frames and loops like a GIF. It needs no FFmpeg and accepts `--video-duration` and `--video-size`. `d2 serve` also renders it at `/render/apng`. Each frame stores only the pixels that changed, so APNGs are often smaller than the equivalent GIF. [#3286](https://github.com/d2lang/d2/issues/3286)

#### Improvements 🧹

- **Configurable expansion limits.** Large trusted diagrams can raise the compiler work limits with `--max-variable-expansion`, `--max-glob-expansion`, `--max-glob-fields`, `--max-edge-expansion`, and `--max-edge-work`, or the matching `D2_MAX_*` environment variables. `d2 mcp` reads the environment variables too. The secure defaults remain unchanged.

- **Inline SVGs.** Use a different `--salt` for each placement to keep IDs, styles, fonts and animations separate. Built-in styles no longer change unrelated page elements. D2 also shortens gradient IDs and reuses identical definitions across animation frames.

- **SVG version marker.** Animated boards now use `data-d2-version` on the outer SVG, just like single boards. When reading older animations, also check `d2Version` in XML and `d2version` in HTML. Use `--omit-version` to omit it.

- **Tooltips on touch screens and keyboards.** A shape's tooltip icon can now be tapped or reached with Tab to show the tooltip, and it closes when you tap elsewhere or move focus away. Hovering still shows it as before. The box stays inside the diagram, and long lines wrap to fit. [#897](https://github.com/d2lang/d2/issues/897)
- **Hollow arrowheads.** `circle`, `diamond`, `box`, unfilled `triangle`, `cf-one` and `cf-many` arrowheads are now see-through instead of painted with the diagram background, so they no longer leave a patch on a filled container or shape. [#635](https://github.com/d2lang/d2/issues/635)

- **TALA branches.** Arrows that leave a shape together can now split without pushing a group of nodes out of place. Queues and other curved shapes can also connect directly to the near sides of sibling nodes.

- TALA uses less memory to route dense diagrams. It skips distant shapes when testing routes and reuses crossing counts when a group moves together. [#3309](https://github.com/d2lang/d2/issues/3309)

#### Bugfixes ⛑️

- **TALA container titles.** When a straight arrow would run through a container title, TALA looks for a clear path on either side. It can leave the side of a shape to avoid an extra bend.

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

- Use `await using` to dispose of a D2.js worker automatically when its scope exits. [#3313](https://github.com/d2lang/d2/issues/3313)
