#### Features 🚀

- **Animated scenarios.** Set `animate-interval` and `animate-duration` to compare independent alternatives in one animation. Each scenario inherits its parent, and adjacent scenarios tween directly between their resolved values. [Animated order-processing architecture](https://github.com/d2lang/d2/blob/master/docs/examples/order-outbox-failures.gif) · [D2 source](https://github.com/d2lang/d2/blob/master/docs/examples/order-outbox-failures.d2)
- **Movement easing.** Animated nodes and containers use cubic ease-in-out when they move or resize. Grid rows and columns grow and fade into view on insertion, then shrink and fade on removal. Individual nodes also ease in and out when the surrounding diagram stays in place.
- **Animation progress.** A positive `animate-interval` shows elapsed playback time along the bottom of animated SVG, GIF, MP4, and WebM exports. A faint track with gaps at board changes fills from left to right. The fill inverts its background color, switching to black or white when the inverse has low contrast. Set `animate-progress-color` to choose your own fill color. Set `vars.d2-config.animate-progress: false` or pass `--animate-progress=false` to hide the bar.
- **Video export.** Run `d2 tour.d2 tour.webm` for VP9 WebM or `d2 tour.d2 tour.mp4` for H.264 MP4. D2 samples motion at 60 fps and stores holds with their duration. Choose an exact resolution with `--video-size=1920x1080`, set `--video-quality` to `low`, `medium`, `high` (default), or `best`, and use `--video-duration=10s` for a fixed-length clip. Video export requires FFmpeg 5.1 or newer with libvpx-vp9 for WebM or libx264 for MP4.
- **Layer zooms.** Animated SVG and GIF tours zoom through linked shapes as they enter or leave a layer. Moving between sibling layers passes through their shared parent. In a standalone SVG, readers can click a linked shape to explore the destination directly. D2.js supports the same SVG playback and navigation.
- **Connection icons.** Set `icon.style.animated: 2/s` to launch two icons a second along a connection. Give a duration such as `200ms` to loop one icon with a fixed trip time. Switch to `0/s` in a step to let the last icons finish their trips. Choose `circle` (the default), `square`, `triangle`, or `diamond` with `icon.shape`, or supply an image with `icon`. Labels beside a connection leave room for the moving icon. A steady stream shows up to 64 icons in flight. Single-board GIFs choose a loop duration from the animation, and D2 reports an error if an explicit loop is too short for a departure period.
- **Annotations.** `annotation` draws a mark and a Markdown note over a shape or connection without changing the layout: a `circle`, `box`, `underline`, `brace` or `cross`, a `highlight` over a label, an `arrow` from the note, a `trace` along a connection, or a `lasso` round every shape that a class or a glob gives it to. Leave `shape` out and D2 picks the mark that suits the target. An annotation lasts for the board it is declared on, so each step points at something new. `annotation.style.stroke` is the pen: any color, for the mark and its note together. `annotation.style.font-color` colors the note alone. On a board's root, `annotation` is the caption, and a Markdown link to a shape (`[the replica](db.r2)`) marks that shape in the caption's pen. Caption links cue shapes only. To mark a connection, set its own annotation, for example `(a -> b)[0].annotation.shape: trace`. With `animate-duration`, old marks are erased as new marks appear. Linked shapes are drawn first in caption order, followed by the other shapes in board order and then connections in declaration order. Captions crossfade between steps, and each step is held for as long as its text takes to read.
- **Animation review.** `d2 storyboard film.d2 board.png` puts timestamped frames from every board in one PNG. `d2 lint --motion film.d2` points to source lines for crowded transitions, short-lived labels, hidden caption targets, and possible shape ID replacements. Both are available to MCP clients as `storyboard` and `lint_motion`.

- **Sequence diagrams v2.** Use `shape: sequence-diagram` for explicit participant and message groups, branched frames, shared rows, activation labels, repeated headers, and numbered messages. [Guide and example](../../../docs/sequence-diagrams.md)

#### Improvements 🧹

- Step tweens now target 60 fps. Animated SVG reuses compatible artwork and lets the browser interpolate translations and supported paint changes at display refresh. TALA preserves subpixel movement between pins, including in native exports.
- SVG exports use 28.4% fewer bytes across the 157 documentation diagrams, or 35.1% fewer with gzip. D2 embeds smaller bundled fonts and writes more compact stylesheets, code blocks, arrowhead references, textures, sketch paths, and LaTeX glyphs.
- SVG appendices use precompressed WOFF2 fonts for ASCII footnotes and numbered markers while retaining their kerning, ligatures, and hinting.

#### Bugfixes ⛑️

- Spreading a null edge attribute clears that attribute and preserves the connection.

- Touching shape borders, shared connection segments, and coincident class or SQL table dividers now draw at the weight of a single stroke in static diagrams. [#3126](https://github.com/d2lang/d2/pull/3126)

- Labels that mention a fill pattern class such as `paper-overlay` no longer embed an unused texture in ordinary SVG exports.
- **GIF.** The ceiling on an animation's total frame area rose from 160 to 256 Mi-pixels, enough for a narrated explainer of about twenty seconds at 700 by 600.
- Animated SVG connections with crossing gaps render more smoothly on large diagrams. [#3091](https://github.com/d2lang/d2/issues/3091)

<!-- When this release changes D2.js, add a “#### D2.js <npm version>” section here. -->
