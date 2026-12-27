import assert from "node:assert/strict";
import test from "node:test";
import { D2 } from "@d2lang/d2";

test("installed ESM package compiles and renders", async () => {
  const d2 = new D2();
  try {
    const result = await d2.compile("x -> y");
    assert.ok(result.diagram);
    const svg = await d2.render(result.diagram);
    assert.match(svg, /<svg\b/);
    assert.match(svg, /<\/svg>/);
  } finally {
    await d2.dispose();
  }
});

test("await using disposes the installed ESM instance at block exit", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());

  {
    await using scoped = d2;
    assert.match(await scoped.renderSVG("x -> y"), /<svg\b/);
  }

  await assert.rejects(d2.version(), /D2 instance has been disposed/);
});

test("Playground links round-trip D2 source through the installed package", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  const source = "client -> café: 🚀\n";
  const url = new URL("https://play.d2lang.com/");
  url.searchParams.set("script", await d2.encode(source));
  const shared = new URL(url.href);
  assert.equal(await d2.decode(shared.searchParams.get("script")), source);
  // A previously shared Playground link must remain readable.
  assert.equal(await d2.decode("qlDQtVOo5AIEAAD__w=="), "x -> y\n");
});

test("format returns canonical source without resolving imports", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  const formatted = "# café\nservice: @missing\nuser -> service\n";
  assert.equal(await d2.format("# café\n  service:@missing\nuser   ->service"), formatted);
  assert.equal(await d2.format(formatted), formatted);
  await assert.rejects(d2.format("broken: {"), /maps must be terminated/);
  assert.equal(await d2.format(""), "");
});

test("validate returns source diagnostics, resolves imports, and counts UTF-16 columns", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  const input = {
    fs: { "boards/main.d2": "api: @../shared\n🚀; api.grid-gap: 5", "shared.d2": "label: API" },
    inputPath: "boards/main.d2",
  };
  const report = await d2.validate(input);
  assert.equal(report.valid, true);
  assert.equal(report.format_version, "1.0");
  assert.equal(report.error_count, 0);
  assert.equal(report.warning_count, 1);
  assert.deepEqual(
    report.diagnostics.map(({ severity, code, file, line, column }) => ({ severity, code, file, line, column })),
    [{ severity: "warning", code: "grid-gap-without-grid", file: input.inputPath, line: 2, column: 5 }]
  );
  const invalid = await d2.validate("broken: {");
  assert.equal(invalid.valid, false);
  assert.equal(invalid.diagnostics[0].severity, "error");
  assert.match(invalid.diagnostics[0].message, /maps must be terminated/);
  await assert.rejects(d2.validate({ fs: {} }), /missing 'index'/);
  await assert.rejects(d2.validate("a", { warn: ["missing"] }), /unknown.*warning/);
  await assert.rejects(d2.validate("a", { layout: "missing" }), /layout option 'missing' not recognized/);
});

test("removed syntax fails validation and rendering with a migration hint", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  for (const [source, code, hint] of [
    ["shape: sequence_diagram\na -> b", "removed-sequence-diagram", "layout: sequence"],
    ["shape: hierarchy\na -> b", "removed-layout-shape", "layout: hierarchical"],
    ["grid-columns: 2\na; b", "removed-grid-key", "layout: grid"],
    ["a.shape: stored_data", "removed-shape-name", "stored-data"],
    ["t: {shape: sql-table; id: int {constraint: primary_key}}", "removed-constraint-name", "primary-key"],
    ["vars.d2-config.theme-id: 4\na", "removed-config-key", "theme"],
  ]) {
    const report = await d2.validate(source);
    assert.equal(report.valid, false, source);
    assert.equal(report.error_count, 1, source);
    const [error] = report.diagnostics;
    assert.equal(error.severity, "error");
    assert.equal(error.code, code);
    assert.ok(error.message.includes(hint), error.message);
    await assert.rejects(d2.renderSVG(source), new RegExp(hint));
  }
  const source = "layout: grid {columns: 2}\norder: {layout: sequence; a -> b}\nt: {shape: sql-table; id: int {constraint: primary-key}}";
  assert.equal((await d2.validate(source)).valid, true);
  assert.match(await d2.renderSVG(source), /<svg\b/);
});

test("validate respects explicit layout and request-level warning options", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  const source = "a.elk-layer-constraint: FIRST\na.style.fill: red\na.style.fill: gold\nz*.style.stroke: blue";
  const data = await d2.validate("vars.d2-config.data.elk-algorithm: radial\na -> b");
  assert.equal(data.valid, true);
  assert.deepEqual(data.diagnostics.map((d) => d.code), ["deprecated-config-key"]);
  assert.match(data.diagnostics[0].message, /elk-algorithm/);
  const implicit = await d2.validate(source);
  assert.deepEqual(implicit.diagnostics.map((d) => d.code), ["elk-constraint-with-tala"]);
  await assert.rejects(d2.validate(source, { layout: "elk" }), /elk is deprecated, use tala instead/);
  const report = await d2.validate(
    { fs: { index: source }, options: { layout: "tala", warn: ["overwritten-style"] } },
    { warn: ["unmatched-glob"] }
  );
  assert.deepEqual(report.diagnostics.map((d) => d.code), ["elk-constraint-with-tala", "overwritten-style"]);
  const unmatched = await d2.validate(source, { warn: ["unmatched-glob"] });
  assert.deepEqual(unmatched.diagnostics.map((d) => d.code), ["elk-constraint-with-tala", "unmatched-glob"]);
});

test("renderSVG preserves imports, source configuration, and option precedence", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  const input = {
    fs: {
      "diagrams/main.d2": "vars: {d2-config: {theme: 4}}\nservice: @../shared",
      "shared.d2": "label: café",
    },
    inputPath: "diagrams/main.d2",
    options: { pad: 10 },
  };
  const options = { pad: 25, noXMLTag: true };
  const compiled = await d2.compile(input, options);
  const svg = await d2.renderSVG(input, options);
  assert.equal(svg, await d2.render(compiled.diagram, compiled.renderOptions));
  assert.match(svg, /^<svg\b/);
  assert.match(svg, /café/);
});

test("a wildcard next to an arrow belongs to its endpoint", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  for (const arrow of ["--", "->", "<-", "<->"]) {
    const source = "eastdb; westdb; app " + arrow;
    const tight = await d2.compile(source + "*db");
    const spaced = await d2.compile(source + " *db");
    assert.equal(tight.diagram.connections.length, 2);
    assert.deepEqual(tight.diagram.connections, spaced.diagram.connections);
  }
  for (const [source, hint] of [
    ["a < b", /use <-/],
    ["a <> b", /use <->/],
    ["a -* b", /wildcard/],
  ]) {
    const report = await d2.validate(source);
    assert.equal(report.valid, false);
    assert.match(report.diagnostics[0].message, hint);
    await assert.rejects(d2.compile(source));
  }
});

test("renderSVG selects a child with the same name as its parent", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  const input = "layers.x: {outer; layers.x: {inner}}";
  const svg = await d2.renderSVG(input, { target: "x.x" });
  assert.match(svg, />inner</);
  assert.doesNotMatch(svg, />outer</);
});

test("board targets and endpoint filters preserve the declared IDs", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  const input = "layers.Build: {one}; layers.build: {two}";
  const svg = await d2.renderSVG(input, { target: "LAYERS.BUILD" });
  assert.match(svg, />one</);
  assert.match(svg, />two</);
  const { diagram } = await d2.compile(
    '"api.east" -> x: flat; api.east -> y: nested; (** -> **)[*]: null {&src: API.East}'
  );
  assert.deepEqual(diagram.connections.map((e) => e.label), ["flat"]);
});

test("renderSVG propagates compile and render errors and rejects ASCII output", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  await assert.rejects(d2.renderSVG("broken: {"), /maps must be terminated/);
  await assert.rejects(
    d2.renderSVG("x -> y", { target: "layers.missing" }),
    /render target 'layers\.missing' not found/
  );
  await assert.rejects(
    d2.renderSVG({ fs: { index: "a" }, options: { ascii: true } }, { ascii: false }),
    /ASCII/
  );
});

test("connection icon rates use the duration of the selected animation", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  const source = "a -> b: {icon.style.animated: 0.25/s}\nsteps.next: {(a -> b)[0].label: next}";
  const short = { target: "*", animateInterval: 1000 };
  const enough = { target: "*", animateInterval: 2000 };
  await assert.rejects(d2.compile(source, short), /0\.25\/s/);
  await assert.rejects(d2.renderSVG(source, short), /0\.25\/s/);
  const compiled = await d2.compile(source, enough);
  assert.equal(compiled.diagram.connections[0].iconShape, "circle");
  assert.deepEqual(compiled.diagram.connections[0].iconAnimation, { rate: 0.25 });
  assert.equal(compiled.graph.edges[0].attributes.iconStyle.animated.value, "0.25/s");
  await assert.rejects(d2.render(compiled.diagram, short), /0\.25\/s/);
  assert.match(await d2.render(compiled.diagram, enough), /d2-moving-icons/);

  const standalone = "a -> b: {icon.style.animated: 0.25/s}";
  assert.match(await d2.renderSVG(standalone, short), /animateMotion/);
});

test("connection icon shapes survive compilation and render through the public API", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  const shapes = ["square", "triangle", "diamond"];
  const source = shapes
    .map((shape) => `a -> ${shape}: {icon.shape: ${shape}; icon.style.animated: true}`)
    .join("\n");
  const { diagram } = await d2.compile(source);
  assert.deepEqual(diagram.connections.map((c) => c.iconShape), shapes);
  const svg = await d2.render(diagram);
  assert.equal(Array.from(svg.matchAll(/-icon"><polygon\b/g)).length, shapes.length);
  assert.match(svg, /animateMotion/);
  diagram.connections[0].iconShape = "rectangle";
  await assert.rejects(d2.render(diagram), /iconShape/);
});

test("connection icon trip durations survive compilation and select the loop period", async (t) => {
  const d2 = new D2();
  t.after(() => d2.dispose());
  const loop = "a -> b: {icon.style.animated: 1500ms}";
  const rate = "a -> b: {icon.style.animated: 2/s}";
  const short = { target: "*", animateInterval: 500 };
  const compiled = await d2.compile(loop);
  assert.deepEqual(compiled.diagram.connections[0].iconAnimation, { durationMs: 1500 });
  assert.match(await d2.render(compiled.diagram), /dur="1\.5s"/);
  const steps = "\nsteps.next: {(a -> b)[0].label: next}";
  await assert.rejects(d2.compile(loop + steps, short), /animation loop/);
  await assert.rejects(d2.renderSVG(loop + steps, short), /animation loop/);
  const stream = await d2.compile(rate + steps, short);
  assert.deepEqual(stream.diagram.connections[0].iconAnimation, { rate: 2 });
  assert.match(await d2.render(stream.diagram, short), /d2-moving-icons/);
  await assert.rejects(d2.compile("a -> b: {icon.style.animated: 2/s in 200ms}"), /icon\.style\.animated/);
  compiled.diagram.connections[0].iconAnimation.rate = 2;
  await assert.rejects(d2.render(compiled.diagram), /iconAnimation/);
});
