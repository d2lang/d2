# D2.js

[![npm version](https://badge.fury.io/js/%40d2lang%2Fd2.svg)](https://www.npmjs.com/package/@d2lang/d2)
[![License: MPL-2.0](https://img.shields.io/badge/License-MPL_2.0-brightgreen.svg)](https://mozilla.org/MPL/2.0/)

D2.js is a JavaScript wrapper around D2, the modern diagram scripting language. It enables running D2 directly in browsers and Node environments through WebAssembly.

See the [D2 release notes](https://d2lang.com/releases/intro/) for changes to D2.js.

For an example of usage, see [https://play.d2lang.com](https://play.d2lang.com), which is powered by d2.js and is [open-source](https://github.com/d2lang/d2-playground).

## Features

- 🌐 **Universal** - Works in both browser and Node environments
- 🚀 **Modern** - Built with ESM modules, with CJS fallback
- 🔄 **Isomorphic** - Same API everywhere
- ⚡ **Fast** - Powered by WebAssembly for near-native performance
- 📦 **Lightweight** - Minimal wrapper around the core D2 engine

## Installation

```bash
# npm
npm install @d2lang/d2

# yarn
yarn add @d2lang/d2

# pnpm
pnpm add @d2lang/d2

# bun
bun add @d2lang/d2
```

`@terrastruct/d2` is deprecated and has moved to `@d2lang/d2`.

### Command line

Render a single D2 file to SVG using the same WebAssembly engine as the JavaScript API:

```sh
npx @d2lang/d2 input.d2 output.svg
```

Omit the output path to write `input.svg` beside the source. Use `-` for stdin or stdout:

```sh
printf 'client -> server\n' | npx @d2lang/d2 - - > architecture.svg
```

For a project with imports, supply a file map through the [JavaScript API](#imports)
or use the [native D2 CLI](https://github.com/d2lang/d2/blob/master/docs/INSTALL.md).

After installing `@d2lang/d2` in a project, use `d2-svg input.d2 output.svg`
in npm scripts. Scripts can use `d2` for PNG, PDF, and other formats when the
native D2 CLI is installed on your PATH.

### Nightly

CI checks `master` daily and publishes a new `@d2lang/d2@nightly` when D2.js or its
WebAssembly build inputs have changed since the last published nightly.

```bash
npm install @d2lang/d2@nightly
```

## Usage

D2.js uses webworkers to call a WASM file.

### Basic Usage

```javascript
// Same for Node or browser
import { D2 } from '@d2lang/d2';
// Or using a CDN
// import { D2 } from 'https://esm.sh/@d2lang/d2';

const d2 = new D2();

try {
  const svg = await d2.renderSVG('x -> y');
  console.log(svg);
} finally {
  await d2.dispose();
}
```

Reuse the same instance for multiple diagrams before calling `dispose()`. Pass
options as the second argument, for example `d2.renderSVG('x -> y', { sketch: true })`.

For inline HTML, pass `noXMLTag: true` and a different `salt` for each placement.
See [Embedding SVGs](https://github.com/d2lang/d2/blob/master/docs/embedding-svg.md)
for an example that compiles once and renders two copies.

On runtimes with explicit resource management support, such as Node.js 24,
`await using` waits for worker cleanup when the block exits, including when
rendering throws.

```javascript
import { D2 } from '@d2lang/d2';

{
  await using d2 = new D2();
  console.log(await d2.renderSVG('x -> y'));
}
```

Use the `try`/`finally` example above on runtimes without this support.
For `await using` in TypeScript, use TypeScript 5.2 or later and include
`ESNext.Disposable` in your project's libraries if your target does not include it.

### Open in Playground

Use `d2.encode(source)` to put a diagram into a shareable Playground URL.
It compresses the UTF-8 source with raw DEFLATE and encodes the result as padded,
URL-safe Base64.

```javascript
import { D2 } from '@d2lang/d2';

const d2 = new D2();
try {
  const url = new URL('https://play.d2lang.com/');
  url.searchParams.set('script', await d2.encode('client -> server'));
  console.log(url.href);
} finally {
  await d2.dispose();
}
```

To read a link, get its `script` value with `url.searchParams.get('script')`.
When present, pass that value to `await d2.decode(encoded)` to recover the original source.
You can set other parameters on the same URL, such as `sketch=1` or `theme=300`.
From the command line, `d2 play diagram.d2` opens a file directly in the Playground.

### Imports

In order to support [imports](https://d2lang.com/tour/imports), a mapping of D2 file paths to their content can be passed to the compiler.

```javascript
import { D2 } from '@d2lang/d2';

const d2 = new D2();

const fs = {
  "project.d2": "a: @import",
  "import.d2": "x: {shape: circle}",
}

const svg = await d2.renderSVG({
  fs,
  inputPath: "project.d2",
  options: { sketch: true },
});
await d2.dispose();
```

## API Reference

### `new D2(options?)`

Creates a D2 instance with its own worker. Browsers use a blob URL by default.
Calling the constructor from a dedicated browser worker starts a nested worker.
Node.js uses its bundled worker.

The browser option `workerURL` accepts a string or a `URL`. For a site with a
Content Security Policy such as `worker-src 'self'`, serve the JavaScript file
exported as `@d2lang/d2/worker` from the same origin. For example, if your app
serves `public/` at its root, copy the worker from the same installed package
during your build.

```sh
node -e "require('node:fs').copyFileSync(require.resolve('@d2lang/d2/worker'), 'public/d2-worker.js')"
```

```javascript
const d2 = new D2({ workerURL: '/d2-worker.js' });
```

The worker's Content Security Policy must also allow WebAssembly compilation.

### `format(source: string): Promise<string>`

Formats a single D2 source string with the same formatter as `d2 fmt`. It leaves
imports in place, so an editor can format the current file even when its imports
are unavailable. Syntax errors reject the promise.

```javascript
const formatted = await d2.format('client->server'); // "client -> server\n"
```

### `validate(input: string | ValidationRequest, options?: ValidationOptions): Promise<ValidationReport>`

Checks D2 source and its imports without running layout. Source errors and warnings
resolve to the same report format as `d2 validate --json`. Warnings leave `valid`
true. A malformed request, such as a missing entry in the virtual filesystem,
rejects the promise. Positions are one-based, with columns measured in UTF-16
code units to match JavaScript strings.

```javascript
const report = await d2.validate({
  fs: { "main.d2": "api: @shared", "shared.d2": "label: API" },
  inputPath: "main.d2",
});
for (const { file, line, column, severity, code, message } of report.diagnostics) {
  console.log(file, line, column, severity, code, message);
}
```

Pass `{ warn: ["unmatched-glob", "overwritten-style"] }` to enable the two
optional checks, or choose either one. Pass `layout` to select the engine
for layout-specific warnings. For file-map input, `input.options` takes
precedence over the second argument.

### `renderSVG(input: string | CompileRequest, options?: CompileOptions): Promise<string>`

Compiles D2 source and returns an SVG string in one worker call. It accepts the
same input and options as `compile`, including file imports and custom fonts.
For ASCII output, use `compile` and `render`. Passing `ascii: true` to
`renderSVG` rejects the promise.

### `compile(input: string | CompileRequest, options?: CompileOptions): Promise<CompileResponse>`

Compiles D2 markup into an intermediate representation. Pass options directly as the
second argument, for example `d2.compile('x -> y', { layout: 'tala' })`. For an object
input, `input.options` is optional and takes precedence over the second argument when
both specify the same option.

Use the two-step API to inspect the graph or render a diagram again with different
options.

```javascript
const { diagram, renderOptions } = await d2.compile('x -> y');
const svg = await d2.render(diagram, renderOptions);
```

#### Editing a compiled connection

Use `connection.sourceID` for D2 source edits. `connection.id` identifies
the rendered wire, which can have a different index or omit a table column.
This example removes the first of two parallel connections and styles the survivor.

```js
const source = `a -> b: debit
a -> b: credit
(a -> b)[0]: null`;
const { diagram } = await d2.compile(source);
const [credit] = diagram.connections;
// credit.id is "(a -> b)[0]". credit.sourceID is "(a -> b)[1]".
if (credit.sourceID) {
  const edited = await d2.compile(`${source}\n${credit.sourceID}.style.stroke: red`);
}
```

A selector is local to its board. `diagram.boardPath` is `[]` at the root
and contains one name per nested layer, scenario or step. Put the override
inside that board's source. Re-read the selector after edits, since changing
declarations can renumber connections. Lifelines, tween samples and edges
supplied solely by a variable have no `sourceID`.

### `render(diagram: Diagram, options?: RenderOptions): Promise<string>`

Renders a compiled diagram to SVG. A compiled diagram retains its custom font faces,
including when you serialize the root diagram to JSON and render it in another D2 instance.

### `dispose(): Promise<void>`

Terminates the worker backing this D2 instance and rejects any pending operations. Call
this when the instance is no longer needed so Node processes can exit and browser worker
resources are released. Calling `dispose()` more than once is safe.

### `CompileOptions`

All [RenderOptions](#renderoptions) properties in addition to:

- `layout`: Engine for the whole document (`'dagre' | 'elk' | 'tala'`). By default D2 uses Dagre unless the source selects another engine. Set [placement](https://d2lang.com/tour/layouts/) in the D2 source. For example, `await d2.renderSVG("layout: cycle\nA -> B -> C -> A")` selects TALA automatically, as do `layout: hierarchical` and `layout: orthogonal`. Passing `{ layout: "cycle" }` as a JavaScript option rejects the promise.
- Pass `layoutCache: true` on consecutive `compile` or `renderSVG` calls in a TALA editor to reuse up to four recent layouts in that D2 instance. Color edits can reuse geometry while still updating the source, graph and styling. Layout changes, grids, sequence diagrams and multi-board diagrams take the normal layout path. The cache is off by default. Omit the option on the next compile to release the history, or call `d2.dispose()` when the editing session ends.
- `sequenceWidth`: Preferred width in pixels for a standalone sequence (`layout: sequence`), including padding. Set a positive integer to wrap plain messages during compilation. Defaults to natural widths.
  To fit one board, set `target` at compile time, for example `{ target: "scenarios.delayed", sequenceWidth: 640 }`. Use `target: ""` for the root alone. Subtree and multi-board exports keep their shared canvas.
  The same width applies to plain auto-sized page notes, including shared notes. The `label` field keeps the original text. When D2 adds line breaks, `wrappedLabel` contains the display text.
- `animateDuration`: Transition duration in milliseconds (0–600000, default 0). During playback, entering a linked layer zooms through its shape on the enclosing board. Returning to that board zooms out. A move between linked branches zooms out to their nearest common ancestor and into the destination within the same transition duration. Readers can also follow the links directly in a standalone SVG. Numeric properties, solid colors, compatible gradients, variables, and grid layouts animate across steps and scenarios. Each scenario inherits its parent. Its incoming tween starts at the parent or the previous sibling scenario when that board immediately precedes it in playback. Underlines and Markdown strikethroughs draw or retract when the same text gains or loses its decoration across boards. Set this in `compile()` or `renderSVG()` to override `vars.d2-config.animate-duration`. A shorter transition uses the rest of the board interval to hold its final value. A longer transition extends the board.
- `fontRegular` A byte array containing .ttf file to use for the regular font. If none provided, Source Sans Pro Regular is used.
- `fontItalic` A byte array containing .ttf file to use for the italic font. If none provided, Source Sans Pro Italic is used.
- `fontBold` A byte array containing .ttf file to use for the bold font. If none provided, Source Sans Pro Bold is used.
- `fontSemibold` A byte array containing .ttf file to use for the semibold font. If none provided, Source Sans Pro Semibold is used.

### `RenderOptions`

- `sketch`: Enable sketch mode (default `false`). In an animated diagram, changed solid fills shade in with pencil strokes. You can enable sketch when compiling or when rendering an already compiled diagram.
- `themeID`: Theme ID to use [default: 0]
- `darkThemeID`: Theme ID to use when client is in dark mode
- `center`: Center the SVG in the containing viewbox [default: false]
- `pad`: Outer padding in pixels. Defaults to 24 for a standalone or individually targeted `sequence-diagram` and 100 otherwise.
- `scale`: Overrides the diagram’s `vars.d2-config.scale`. A positive multiplier sets the SVG dimensions. For example, `0.5` halves its natural size. Use `-1` to fit the screen (default).
- `forceAppendix`: Adds a numbered SVG appendix for tooltips and links (default `false`). An explicit option overrides `vars.d2-config.force-appendix`, including `false`.
- `target`: Target board/s to render. If target ends with '*', it will be rendered with all of its scenarios, steps, and layers. Otherwise, only the target board will be rendered. E.g. `target: 'layers.x.*'` to render layer 'x' with all of its children. Pass '*' to render all scenarios, steps, and layers. By default, only the root board is rendered. Multi-board SVG requires a positive animation interval.
- `animateInterval`: Minimum milliseconds per board in a multiboard SVG. A positive interval loops through all exported boards, including linked layers. Defaults to the diagram’s `vars.d2-config.animate-interval` setting. An explicit option overrides the source setting, including `0` to disable animation.
- `animateProgress`: Show elapsed time on a faint track at the bottom of an animated SVG. Gaps mark board changes. A positive `animateInterval` or source `animate-interval` shows the track by default. Set `animateProgress: false` or `vars.d2-config.animate-progress: false` to hide it. The render option takes precedence.
- `animateProgressColor`: Fill color for the elapsed part of the track, such as `"orange"` or `"#e53"`. A nonempty option overrides `vars.d2-config.animate-progress-color` for both light and dark themes. By default, D2 inverts the background color. If the inverse has less than 3:1 contrast, D2 uses whichever of black or white has higher contrast. The unplayed track uses the automatic color at 24% opacity.
- `title`: Sets the accessible name of the SVG via `<title>` and `aria-labelledby`. A nonempty option overrides `vars.d2-config.title`.
- `description`: Sets the accessible description via `<desc>` and `aria-describedby`. Without a title, the description supplies the accessible name. A nonempty option overrides `vars.d2-config.description`.
- `salt`: Use a different salt for each inline SVG on the same page. The salt is mixed into the diagram hash used for generated IDs and styles.
- `omitVersion`: Omit the `data-d2-version` attribute from static and animated SVGs.
- `noXMLTag`: Omit XML tag `(<?xml ...?>)` from output SVG files. Useful when generating SVGs for direct HTML embedding.

### `CompileRequest`

- `fs`: A mapping of D2 file paths to their content
- `inputPath`: The path of the entry D2 file [default: index]
- `options`: Optional [CompileOptions](#compileoptions) to pass to the compiler

### `CompileResponse`

- `diagram`: `Diagram`: Compiled D2 diagram
- `renderOptions`: `RenderOptions`: Render options merged with configuration set in diagram
- `fs`: Source files by path
- `inputPath`: Entry file path
- `graph`: Compiled graph, including placement settings in `graph.root.attributes` and each object's `attributes`

For a grid, `attributes.gridMap` holds zero-based positions and spans for a
named map. `attributes.gridSizing` holds the sizing rules. For example,
`widths: fit 2 1` gives `widths: [0, 2, 1]`. Read `diagram.shapes` for
the final sizes.

When inspecting `diagram.connections`, check `srcIsConnection` and
`dstIsConnection` independently. If a flag is true, the corresponding
`src` or `dst` is an ID in the same board's `connections` array. A named
port has its own shape ID. Read its resolved `shape.icon` from `portMarker`.
The graph object stores `shape.side` in `attributes.port.side` and
`shape.icon` in `attributes.port.marker`.

## Development

D2.js builds its browser and Node.js WebAssembly module with TinyGo. Install the
Go version in the root `go.mod`, TinyGo 0.44.0-d2.3 from
[d2lang/tinygo](https://github.com/d2lang/tinygo/releases) (`ci/wasm-flags.sh`
says why the build needs it), Binaryen (CI uses version 133), the Bun version in
`package.json`, and Node.js 24 with npm. Put `tinygo` and `wasm-opt` on PATH. The
build bundles the JavaScript runtime from the same TinyGo installation as the
compiler. The fork publishes a prebuilt compiler for Linux amd64. On other hosts,
use a Linux amd64 build environment or build the pinned fork from source.

### Building from source

```bash
git clone https://github.com/d2lang/d2.git
cd d2/d2js/js
./make.sh all
```

If you change the main D2 source code, you should regenerate the WASM file:
```bash
./make.sh build
```

### Running the dev server

You can browse the examples by running the dev server:

```bash
./make.sh dev
```

Visit `http://localhost:3000` to see the example page.

### Tests

```bash
./make.sh test
```

### Publishing

See the [npm release instructions](https://github.com/d2lang/d2/blob/master/ci/release/README.md#npm-publishing) for stable
releases and nightly publisher setup.

## Contributing

D2 no longer accepts [external contributions](https://github.com/d2lang/d2/blob/master/docs/CONTRIBUTING.md).
[Bug reports and feature requests](https://github.com/d2lang/d2/issues) are still welcome.

## License

This project is licensed under the Mozilla Public License Version 2.0.
