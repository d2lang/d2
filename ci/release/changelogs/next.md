Try D2 in your browser with a [release flowchart](https://d2lang.com/examples/release-flowchart/), a [checkout sequence](https://d2lang.com/examples/checkout-sequence/) or a [database schema](https://d2lang.com/examples/orders-erd/).

#### Arrays

In `[Web; Mobile] -> API -> [Orders; Inventory]`, each client calls the API and the API calls both databases.

[<img src="https://d2lang.com/img/releases/0.12.1/arrays.svg" width="442" alt="Web and Mobile connect to the API. The API connects to the Orders and Inventory databases." />](https://d2lang.com/img/releases/0.12.1/arrays.svg)

[D2 source](https://d2lang.com/bespoke-d2/release-0.12.1-arrays.d2.txt) · [Open in Playground](https://play.d2lang.com/?script=bcgxCsJAEAXQfk7xL6AH2ICQMoVoZxFSmOzXHRh2ZbIoi3j3kN7qwYvqXKqWHOD6TFVkvHHucC6zGiccTuivw8548UhfOwz5zVyLt0n-XMBXgDXdXwxYmmmO9H1qMx4fahaQSmaL_MhPNg%3D%3D&layout=tala)

#### Animated PNG

Export a looping animation with `d2 -l tala --pad 20 --animate-interval=650 flow.d2 flow.apng`.

[<img src="https://d2lang.com/img/releases/0.12.1/flow.apng" width="412" alt="Billing and Shipping turn green in sequence, followed by Receipt." />](https://d2lang.com/img/releases/0.12.1/flow.apng)

[D2 source](https://d2lang.com/bespoke-d2/release-0.12.1-flow.d2.txt) · [Open in Playground](https://play.d2lang.com/?script=jY-xCsIwEIb3e4qjLjpYMmmpIKj0BexYOkh7pochCUkWkb67RFNdFDrez_fz_dezoy6w0SU6lkMAqINxhOs9NkdWirXcYT2wtaxlCz-yiJ6pI7YBwAeyvsQHIHbDxUnq3wdiKuY-3BXlV1aqxGxx2FbFqcpexPJjTuyqEW3ifXDmRrEhRFFtitgYAdHHFV_JNGqWZYJnaHqjaXKkX_8qRhjhCQ%3D%3D&layout=tala)

#### Features 🚀

- **JSON export.** Use `d2 input.d2 output.json` or `d2 input.d2 --stdout-format=json -` to read shape positions, styles and connection routes from another program. One document includes all boards unless you select a subset with `--target`.
- **Array connections.** Write `Fruit -> [Apple; Pear]` to connect Fruit to both shapes. Arrays work on either side and in chains. `[A; B] -> [X; Y]` creates four connections. [#742](https://github.com/d2lang/d2/issues/742)
- **Shape arrays.** Write `[Apple; Pear]: {style.fill: red}` to declare several shapes at once. Each shape gets its own copy of the label, style and contents. `[Apple; Pear].style.fill: red` sets one property and `[Apple; Pear]: null` removes both shapes. [#3533](https://github.com/d2lang/d2/issues/3533)
- Export animations as APNG with `d2 input.d2 out.apng` or `--stdout-format=apng`. APNG plays 60fps motion with lossless full-color frames and loops like a GIF. It needs no FFmpeg and accepts `--video-duration` and `--video-size`. `d2 serve` also renders it at `/render/apng`. Each frame stores only the pixels that changed, so APNGs are often smaller than the equivalent GIF. [#3286](https://github.com/d2lang/d2/issues/3286)

#### Improvements 🧹

- **Large diagrams.** More layers and scenarios can share a stylesheet, inherit shapes and apply wildcard styles before hitting the compiler’s expansion limits. [#3198](https://github.com/d2lang/d2/issues/3198)

- **Inline SVGs.** Use a different `--salt` for each placement to keep IDs, styles, fonts and animations separate. Built-in styles no longer change unrelated page elements. D2 also shortens gradient IDs and reuses identical definitions across animation frames.

- **SVG version marker.** Animated boards now use `data-d2-version` on the outer SVG, just like single boards. When reading older animations, also check `d2Version` in XML and `d2version` in HTML. Use `--omit-version` to omit it.
- **PDF metadata.** PDFs now name D2 and its version as their creator and producer instead of the PDF library. [#1022](https://github.com/d2lang/d2/issues/1022)

- **Tooltips on touch screens and keyboards.** A shape's tooltip icon can now be tapped or reached with Tab to show the tooltip, and it closes when you tap elsewhere or move focus away. Hovering still shows it as before. The box stays inside the diagram, and long lines wrap to fit. [#897](https://github.com/d2lang/d2/issues/897)
- **Hollow arrowheads.** `circle`, `diamond`, `box`, unfilled `triangle`, `cf-one` and `cf-many` arrowheads are now see-through instead of painted with the diagram background, so they no longer leave a patch on a filled container or shape. [#635](https://github.com/d2lang/d2/issues/635)
- **Transparent backgrounds.** Use `--background transparent`, `D2_BACKGROUND=transparent` or `vars.d2-config.background: transparent` for SVG and PNG. An explicit root `style.fill` takes precedence. PNG also preserves transparency from `style.fill: transparent`. [#3428](https://github.com/d2lang/d2/issues/3428)

- **TALA branches.** Arrows that leave a shape together can now split without pushing a group of nodes out of place. Queues and other curved shapes can also connect directly to the near sides of sibling nodes.

- TALA uses less memory to route dense diagrams. It skips distant shapes when testing routes and reuses crossing counts when a group moves together. [#3309](https://github.com/d2lang/d2/issues/3309)
- **Faster steps with TALA.** Steps and scenarios that only change colors reuse the layout of the board before them, also under a title placed by `near` or when a step sets a class. A 50-shape diagram with five such steps renders about six times faster.
- **Large TALA diagrams.** Diagrams with more than 256 shapes, or hierarchies with more than 256 connections in one row, no longer take several times as long as slightly smaller ones. 800 unconnected shapes take 7 seconds instead of 51.
- **Long text in text output.** Exporting a long code or Markdown block as text needs megabytes instead of gigabytes of memory. A short block no longer fails with "text canvas exceeds limit".

#### Bugfixes ⛑️

- **Output permissions.** On Unix, new files respect your umask. With `umask 002`, your group can edit the files D2 creates. Replacing an output keeps its existing permissions. [#2665](https://github.com/d2lang/d2/issues/2665)

- **Markdown labels.** Long lines wrap when you set `width` on a shape or any enclosing container. The shape grows taller to show all the lines. [#633](https://github.com/d2lang/d2/issues/633)
- **Cut-off Markdown text.** A line with an em dash, an ellipsis or some emoji, or a heading with inline code, no longer loses its last words.

- **TALA container titles.** When a straight arrow would run through a container title, TALA looks for a clear path on either side. It can leave the side of a shape to avoid an extra bend.

- **TALA flowcharts.** TALA no longer groups the outcomes of a decision on one side of a diamond when each connection can use its own corner. This avoids unnecessary bends at forks and joins.

- **SVG accessibility.** The title now names the image and the description is available separately. A lone title, description or tooltip label no longer doubles as both the name and description in Chromium.

- **Rounded images.** SVG clip paths now end at the close command so strict path readers can import them.

- **Animated sketches.** Reused shapes and arrows keep their colors and rounded strokes in browsers that isolate styles inside SVG `<use>` instances.

- **Concurrent edits.** You can reuse the same compiled graph for independent `d2oracle` edits and ID previews. Each edit leaves the original graph unchanged, even if the edit fails. [#2517](https://github.com/d2lang/d2/issues/2517)

- **Connection selectors.** Pass `edge.SourceID()` and `board.BoardPath()` to `d2oracle.GetEdge` and editing functions. A render ID from `AbsID()` can select a different connection after `null` or `suspend`, or omit a column or class member. `Create` and arrow changes through `Rename` now return the actual source selector. Reconnecting a wire keeps indexed styles with their original connections.

- Imports: `near` keys of a shape imported into another shape (`a: @b`, `a: {...@b}`), or of a part of a file (`a: @b.c`), now keep pointing at the right shape. Fixes [#1744](https://github.com/d2lang/d2/issues/1744).

- **Line breaks in annotations and positioned tooltips.** Use `\n` in a string to start a new line, just like `<br/>`. Markdown blocks keep their usual line wrapping. [#3199](https://github.com/d2lang/d2/issues/3199)
- **Unicode labels.** Cyrillic and Greek labels use the width of each character in your chosen font. [#3489](https://github.com/d2lang/d2/issues/3489)
- **Animated crow's feet.** `style.animated: true` keeps the moving dashes on the shaft, including a sketched crow's foot. The circle, bar, and claws stay solid, and the animation starts after the arrowhead instead of running through it. [#653](https://github.com/d2lang/d2/issues/653)
- **Crow’s feet in PNG.** The lines of a crow’s foot now stop at the shape border, just as they do in SVG.
- **Multi-board output without an extension.** `d2 input.d2 out` for a diagram with layers, scenarios or steps now writes `out/index`, `out/<board>` and so on, the same SVG default as a single board. It used to leave every file under its temporary staging name, such as `index.d2-board-output-123`. [#3509](https://github.com/d2lang/d2/pull/3509)
- **Same drawing on every machine.** Some Dagre, ELK and TALA diagrams came out slightly different on ARM computers, such as Apple silicon Macs, than on x86 ones. Tangled TALA diagrams could even get another layout. ARM now draws what x86 draws.
- **Light labels on dark fills.** A connection label with a light `font-color` blends into the dark container, board or sequence group behind it again, instead of sitting on a white box.
- **Globs and imports.** A rule such as `prod.*.style.fill: red` written before `prod: @services` colors the imported shapes again, and `*.*.style.fill: red` works as the first line of a file. `**.*.*: {...}` applies at every nested level. Globs that use variables no longer crash or leave labels blank. A glob in an imported file no longer crashes beside a shape named by a variable of the file that imports it.
- **Layout options in globs and classes.** `*.layout.gap: 40` no longer fails on shapes without a layout. A container's own `layout` overrides `grid-rows` and `grid-columns` from a class or glob. Grid maps can come from an import or a variable, also in a `**` rule written as a block.
- **Shared classes in layers.** A class library used by many layers no longer fails with a variable substitution limit error.
- **Icons and labels.** In grids, cycles and dagre layouts, a shape with an icon and a label is tall enough for both.
- **Code in other shapes.** A code block in a rectangle, cylinder, participant or event no longer runs out of the bottom of the shape. Code and Markdown blocks with Windows line endings are measured like any other.
- **Grids.** Gaps make room for 3D and stacked cells and for the labels at both ends of an arrow. Arrows from outside a grid go around the cells next to their target. Calls, replies and loops no longer land on other connections, and arrows stay attached beside a caption.
- **Ports.** Wires go around the names of ports, people and images, and arrive side by side at a small shape. Boxes with ports are large enough for their titles, icons and connection labels. Port names on diamonds stay clear of the slopes, and names written as code or Markdown fit.
- **Arrows beside ports.** A connection to a shape no longer ends on top of one of its ports, and a shape that lines up with a port no longer lands on another connection. A connection from a shape to itself keeps its loop when the shape has tabs or a busy port. Arrowhead labels keep off port names where there is room. PNG paints ports above lines, as SVG does.
- **Connections to connections.** Arrows that start or end on another connection no longer fold back, bend for a pixel or two, or loop around a label, shape or container when a straight line is free. Their labels stay off other text. In TALA diagrams with `shape: step`, they no longer make other connections disappear. Some diagrams that failed with "must have a finite, non-zero segment length" now compile.
- **Loops and corners.** Arrowhead labels on a connection from a shape to itself go outside the loop when it also has a caption. An arrowhead right after a tight corner points at its shape.
- **Sequence diagrams.** Labels of activations, waits and notes keep clear of arrows and folded corners. The dashed lines between the branches of a frame are visible in the Origami theme. A container with `layout: sequence` shows its icon beside the title. A key placed with `near` keeps the names of its shapes.
- **Sequence diagrams inside other diagrams.** TALA draws arrows from outside into a sequence with waits, repeated table headers or imported frames instead of stopping with an error. Messages and notes stay inside their frames when the board also has ports or a cycle.
- **Grids on participants.** `grid-columns`, `grid-rows` and `grid-map` on a sequence participant with contents give the same error as `layout: grid`, instead of a crash or an empty box.
- **Containers that become classes or tables.** A scenario or step can turn a container into a `class` or `sql_table` even when the shapes inside it contain connections.
- **Themes.** The Terminal themes keep the case of code and LaTeX. In the C4 theme, labels at the ends of connections are readable again.
- **PNG, PDF, PPTX, GIF and video.** Exports show the dot or circle where a connection starts or ends on another connection, no longer fail on a tooltip without a label, and draw sketch borders as light as in SVG. Words in code no longer run into the symbols after them, connection labels in PDFs lose their thin gray frame, and footnotes are numbered without gaps. The footnote of a two-way message shows an arrow instead of an emoji. GIF exports of layers linked from other layers no longer fail with "peak offscreen pixel storage exceeds limit" at larger scales.
- **Animated connections.** An arrow that ends on another connection stays attached while shapes or grid cells move. Moving labels no longer jump across their line at bends. Ports stay on the border of a grid cell that changes size, and lifelines fade together with their participant. Dashes move toward a `circle` arrowhead on another connection.
- **Separate parts in TALA.** Parts of a diagram that are not connected to each other no longer overlap or push each other's connections into detours. Diagrams with hundreds of separate parts draw again instead of failing with "work exceeds limit".
- **Names in TALA.** The names of shapes return to the middle of their boxes after TALA moves separate parts of a diagram apart to fit a label.
- **Same output on every run.** TALA no longer picks one of two layouts at random for some nested hierarchies. Exporting a diagram to WebM twice writes the same file.
- **Import errors.** The error for a key that is missing from an imported file names the key.
- **TALA containers and tables.** Shapes stay inside when TALA gives neighboring containers the same size. Connections to table rows leave room for the line and the arrowhead. Labels at the ends of connections move to the free side of the line.
- **Curved hierarchies.** Diagrams with an icon can be exported to PNG and PDF again. Arrows avoid the names of people, images and containers, end at the edge of 3D and stacked shapes, and no longer cross the container that they start from.
- **Cycles with a center.** Arrows no longer cut across the wide shapes they connect, and a request and its reply stay side by side.
- **C4 and sketched sequence frames.** With the C4 theme, a frame around messages is transparent, so its lifelines and arrows stay visible. Names of people, images and events, labels outside a shape and plain text are no longer white on white. With `--sketch`, the border of a frame no longer runs through its title.
- **Annotations.** With TALA, adding a note no longer changes the layout of the diagram. Notes no longer cover the name of a shape or event, the title of a container or the number of a message when there is room elsewhere. A link from a caption to a sequence participant circles it.
- **Editor.** Renaming a shape or jumping to it also works in board options such as a cycle's center when the board has a `class`. Completions include the `box` and `cross` arrowheads, `fill-pattern.color` has a color picker, and the list after `style.` is in alphabetical order.
- **`d2 fmt`** keeps imports such as `[@shapes.queue[1]; b]` and no longer leaves mixed line endings.
- **`d2 serve`** answers 400 instead of 500 when a diagram uses a feature that its layout engine lacks or is over a size limit.
- **`d2 --watch`** matches the page background to animated diagrams, videos and gradients too.
- **Editing with `d2oracle`.** Deleting and moving shapes keeps their options, labels, children and connections in files with dotted keys, grid maps, cycles, ports, underscore paths, layers, scenarios and steps. Several edits no longer crash. Deleting a container no longer fails or merges shapes when the names of its children are taken. A label that comes from a class, variable or import can be changed. Deleting a shape in a large file with many `near` keys is about 30 times faster.
- **Connection IDs in `d2oracle`.** `Rename`, `Delete` and the ID delta functions report the right IDs for connections on other connections, grid cells, messages in frames and inherited containers.
- **Go renderers.** `d2svg.RenderMultiboard` and `d2animate.Wrap` use the theme, padding and other `d2-config` settings of the diagram for every board. `d2raster.Render` follows `vars.d2-config.scale` and draws LaTeX and embedded icons. Options set by the caller still win.
- **Go options.** The same `CompileOptions` can be used for several `d2lib.Compile` calls. `d2fonts` finds and registers a font whatever its size.
- **Text output to new directories.** `d2 input.d2 out/diagram.txt` creates `out` when it does not exist, as other formats do. Diagrams with boards inside other boards no longer fail to export as text.
- **Text output.** Labels near the end of a connection are no longer missing or far outside the diagram. Diagrams with ports are no longer cut off at the right or bottom. Boxes with one line of text are three rows high and level with their connections. Short connections, and those that end under a title, keep their arrowheads and labels. Titles of containers no longer cover arrows from above. Long labels get more columns instead of running over the next box. Labels stay inside pages, packages and documents, frames keep their bottom border, and tabs and wide characters no longer push borders out of line.

<a name="d2js"></a>

#### D2.js 0.5.1

- Set `omitVersion: true` in `compile()` or `render()` to omit the SVG version marker. When compiling, pass the returned `renderOptions` to `render()`.

- `compile()` exposes `diagram.boardPath` and `connection.sourceID` for source edits. `connection.id` still identifies the rendered wire.

- Use `await using` to dispose of a D2.js worker automatically when its scope exits. [#3313](https://github.com/d2lang/d2/issues/3313)
- `render` applies the theme, sketch mode and padding from `vars.d2-config` to every board, not only the root. The types include `motionCorners` on connections.
- Compared with D2.js 0.5.0, the WebAssembly module is about 40 KB smaller before compression and 20 KB smaller after Brotli compression.
