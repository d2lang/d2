#### Features 🚀

- **Traveling endpoint labels.** Move the same text from one arrowhead label to the other in a step or scenario. On straight horizontal connections, endpoint labels now default to the bottom, including in static diagrams. A nearby connection caption can put them on the other side. During a transfer, the text follows the wire from its resting position to the receiving end.
- **Fill pattern colors.** Set `style.fill-pattern.color` (or `style.fill-pattern: dots { color: white }`) to customize the color of `dots` and `lines` fill patterns. [#2639](https://github.com/d2lang/d2/issues/2639)
- **HTTP server.** Run `d2 serve` to start an HTTP daemon responding to `/render/*` requests (such as `/render/svg`, `/render/png`, `/render/txt`, `/render/gif`, `/render/pdf`, and `/render/pptx`) without external dependencies. [#1907](https://github.com/d2lang/d2/issues/1907)
- **Official D2 Agent Skill.** Added `skills/d2/` (`npx skills add d2lang/d2`) with on-demand pattern and animation references covering the validate-render-inspect workflow, layout engine selection, dark-mode safe styling, and motion linting.
- **Accessible SVG metadata.** Set `vars.d2-config.title` and `vars.d2-config.description` (or `--title` / `--description`, `D2_TITLE` / `D2_DESCRIPTION`, and `RenderOpts.Title` / `RenderOpts.Description`) to emit `role="img"`, `aria-labelledby`, and diagram-scoped first-child `<title>` / `<desc>` elements on static and animated SVGs.

#### Improvements 🧹

- TALA can rank connected stages, turn a process chain inside its frame, reorder related containers, and pack lists of unconnected items while keeping them in declaration order. It compares the routed alternatives with the original drawing.

- `package` shapes place `top-left` and `top-center` labels inside the top tab when they fit. [#1739](https://github.com/d2lang/d2/issues/1739)
- TALA can straighten an independent branch into the center of its destination and shorten long detours while preserving shared paths and mirrored branches. [#3276](https://github.com/d2lang/d2/pull/3276)

#### Bugfixes ⛑️

- TALA now uses fewer bends when two connections entering or leaving the same shape can stay equally symmetric and clear.
- Animated MP4 exports use a steady frame rate when the motion and holds fit the encoder's work limits. This prevents Chromium from skipping moving frames after an opening hold. Static slideshows and long, sparse videos retain their compact encoding.
- Fixed TALA ignoring `shape: hierarchy` next to a note or another shape without connections to its siblings, or around a fan of similar shapes, and drawing separate groups of connected shapes on top of each other.
- Fixed TALA ignoring `shape: hierarchy` around containers when any shape had an icon or was an image. The layered layout now keeps room for icons between shapes, between ranks and inside containers.
- Fixed TALA lining shapes up with the middle of a layered container, such as one under `shape: hierarchy`, instead of with the shapes they connect to inside it, which drew those connections off center or bent.
- Fixed TALA sometimes drawing a self-loop through a neighboring shape, a shape across the border of its container, or a container over a neighboring shape, after shrinking shapes that it had enlarged for their connections.
- Fixed stroke and label colors that could come from the earlier of two unfiltered connection globs when the connection was declared after both. [#2485](https://github.com/d2lang/d2/issues/2485)

#### Breaking Changes

- **Go public API cleanup ahead of D2 1.0.** Internal CLI, tooling, WASM, layout-plumbing, renderer-plumbing (`d2scene`, `d2scenebuild`, `d2sketch`, `d2svgimport`, `d2image`, `d2latex`, `d2svg/appendix`, `d2ascii/*`), and utility packages (`lib/log`, `lib/svg`, `lib/syncmap`, and 18 other `lib/*` helpers) were moved under `internal/`, and unused `lib/time` was deleted, reducing the public Go surface from 72 to 28 library packages. [#3181](https://github.com/d2lang/d2/pull/3181) · [#3183](https://github.com/d2lang/d2/pull/3183)
- **Simplified `d2lib.Compile` and renderers.** `d2lib.Compile(ctx, input, compileOpts)` no longer takes `*d2svg.RenderOpts`, automatically initializes a default text ruler, defaults logging to silent (accepting optional `CompileOptions.Logger`), and accepts `CompileOptions.LayoutFunc`. `d2svg.Render` inherits unset options from `diagram.Config` (with `Scale: -1` forcing fit-to-screen). Added top-level `d2ascii.Render(ctx, diagram, opts)` (with `d2ascii.Unicode` / `d2ascii.ASCII`) and diagram-level `d2raster.Render` / `d2raster.RenderPNG`. [#3183](https://github.com/d2lang/d2/pull/3183)
- **Unified layout options & Go hygiene.** `d2dagrelayout` and `d2elklayout` now expose `Options` and `DefaultOptions()` matching `d2talalayout` (`ConfigurableOpts` and `DefaultOpts` remain as deprecated aliases). `d2fonts` replaces mutable `FontFaces`/`FontEncodings`/`FontFamiliesMu`/`D2_FONT_TO_FAMILY` globals with `LookupFace`, `LookupEncoding`, `LookupFamily`, `SetFontEncoding`, and `RemoveFontFamily`. `d2ir` replaces its trailing-underscore exported fields with unexported fields + `MarshalJSON` (use the existing getter methods). `d2themes` moves internal SVG DOM builders out of the public API and removes deprecated `PatternOverlay`. `d2svg` removes deprecated `MarkdownCSS` and unexports internal assembly helpers. [#3183](https://github.com/d2lang/d2/pull/3183)

#### D2.js 0.4.0

- Install `@d2lang/d2@0.4.0` to use D2 v0.11.0 from JavaScript or the `d2-svg` command. The deprecated `@terrastruct/d2` package stays at 0.3.0.
- Pass `title` and `description` to `d2.render()` to add accessible SVG metadata. TypeScript's diagram model now exposes fill pattern colors and endpoint label styles. For sampled animation frames, read the final `strokeWidth` directly. The separate `strokeWidthOffset` field was removed.
