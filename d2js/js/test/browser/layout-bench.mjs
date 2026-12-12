// From this directory, run `npm ci && npx playwright-core install chromium` for packed mode.
// node layout-bench.mjs packed /path/to/unpacked/package/dist/browser/index.js
// node layout-bench.mjs native /path/to/d2
// JSONL includes artifact versions, worker startup and each attempt. Compare native process
// time across native builds, and browser compile time across packed builds.
// Filter cases with --case NAME and select an engine with --layout NAME.
// Use --svg-dir DIR to keep the first successful render of each case for visual comparison.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { arch, cpus, loadavg } from "node:os";
import { resolve } from "node:path";
import { parseArgs } from "node:util";
import { corpus } from "./layout-bench-corpus.mjs";

const {
  values,
  positionals: [mode, artifact],
} = parseArgs({
  allowPositionals: true,
  options: {
    runs: { type: "string", default: "3" },
    "timeout-ms": { type: "string", default: "45000" },
    case: { type: "string", multiple: true, default: [] },
    layout: { type: "string" },
    "svg-dir": { type: "string" },
  },
});
const runs = Number(values.runs);
const timeout = Number(values["timeout-ms"]);
assert.ok(artifact && ["native", "packed"].includes(mode), "expected native|packed ARTIFACT");
assert.ok(Number.isSafeInteger(runs) && runs > 0 && Number.isSafeInteger(timeout) && timeout > 0);
const cases = values.case.length ? values.case : Object.keys(corpus);
for (const name of cases) assert.ok(Object.hasOwn(corpus, name), "unknown case " + name);
const layout = values.layout;
const svgDir = values["svg-dir"];
if (svgDir) mkdirSync(svgDir, { recursive: true });
const bytes = readFileSync(artifact);
const sha = (input) => createHash("sha256").update(input).digest("hex");
const report = (row) => console.log(JSON.stringify({ mode, layout: layout ?? "default", ...row }));

function svgStats(svg, name, attempt) {
  const root = svg.match(/<svg\b[^>]*>/)?.[0];
  const viewBox = root?.match(/\bviewBox="([^"]+)"/)?.[1];
  assert.ok(viewBox && svg.trimEnd().endsWith("</svg>"), "incomplete SVG");
  if (svgDir && attempt === 0) writeFileSync(resolve(svgDir, name + ".svg"), svg);
  return { viewBox, svgHash: sha(svg.replace(/\sdata-d2-version="[^"]*"/, "")) };
}

// Containers enclose their own children. Count only overlapping bounding-box interiors of
// leaves; shared boundaries (e.g. a grid) contribute zero. This is a signal for visual review.
function leafBoxOverlaps(shapes) {
  const leaves = shapes.filter(([id]) => !shapes.some(([other]) => other.startsWith(id + ".")));
  let count = 0;
  for (const [i, [, a, aw, ah]] of leaves.entries()) {
    for (const [, b, bw, bh] of leaves.slice(i + 1)) {
      if (a.x < b.x + bw && b.x < a.x + aw && a.y < b.y + bh && b.y < a.y + ah) count++;
    }
  }
  return count;
}

function native(args, options = {}) {
  return execFileSync(resolve(artifact), args, {
    encoding: "utf8",
    timeout,
    killSignal: "SIGKILL",
    maxBuffer: 64 * 1024 * 1024,
    stdio: ["pipe", "pipe", "pipe"],
    ...options,
  });
}

async function runCase(name, sample) {
  const source = corpus[name];
  for (let i = 0; i < runs; i++) {
    const base = { case: name, inputHash: sha(source), sample: i + 1, load1: loadavg()[0] };
    try {
      report({ ...base, ...(await sample(source, i)) });
    } catch (error) {
      report({ ...base, error: String(error.stderr || error.message).trim() });
      process.exitCode = 1;
      break;
    }
  }
}

report({
  event: "environment",
  timestamp: new Date().toISOString(),
  cpu: cpus()[0].model,
  arch: arch(),
  node: process.version,
  artifactHash: sha(bytes),
  timeoutMs: timeout,
  runs,
});

if (mode === "native") {
  report({ event: "version", version: native(["version"]).trim() });
  for (const name of cases) {
    await runCase(name, (source, attempt) => {
      const args = ["--bundle=false", ...(layout ? ["--layout", layout] : []), "-", "-"];
      const start = performance.now();
      const svg = native(args, { input: source });
      const processMs = performance.now() - start;
      return { processMs, ...svgStats(svg, name, attempt) };
    });
  }
} else {
  await runPacked();
}

async function runPacked() {
  const { chromium } = await import("playwright-core");
  const browser = await chromium.launch();
  const server = createServer((req, res) => {
    if (req.url === "/") {
      res.setHeader("Content-Type", "text/html");
      res.end("<!doctype html><title>D2 layout benchmark</title>");
    } else if (req.url === "/index.js") {
      res.setHeader("Content-Type", "text/javascript");
      res.end(bytes);
    } else {
      res.writeHead(404).end();
    }
  });
  try {
    await new Promise((done, reject) => {
      server.once("error", reject);
      server.listen(0, "127.0.0.1", done);
    });
    const origin = "http://127.0.0.1:" + server.address().port;
    report({ event: "browser", version: browser.version() });
    for (const name of cases) {
      const context = await browser.newContext();
      try {
        const page = await context.newPage();
        await page.goto(origin);
        const init = await deadline(
          page.evaluate(async () => {
            const start = performance.now();
            const { D2 } = await import("/index.js");
            globalThis.sdk = new D2();
            const version = await sdk.version();
            return {
              initMs: performance.now() - start,
              engine: version,
              sdk: await sdk.jsVersion(),
            };
          })
        );
        report({ event: "worker", case: name, ...init });
        await runCase(name, async (source, attempt) => {
          const { svg, shapes, connections, compileMs, renderMs } = await deadline(
            page.evaluate(
              async ({ source, layout }) => {
                const start = performance.now();
                const result = await sdk.compile(source, layout ? { layout } : undefined);
                const compiled = performance.now();
                const svg = await sdk.render(result.diagram, result.renderOptions);
                const rendered = performance.now();
                const parsed = new DOMParser().parseFromString(svg, "image/svg+xml");
                if (parsed.querySelector("parsererror")) throw new Error("invalid SVG");
                const shapes = (result.diagram.shapes ?? []).map(({ id, pos, width, height }) => [
                  id,
                  pos,
                  width,
                  height,
                ]);
                const connections = (result.diagram.connections ?? []).map(({ id, route }) => [
                  id,
                  route,
                ]);
                return {
                  svg,
                  shapes,
                  connections,
                  compileMs: compiled - start,
                  renderMs: rendered - compiled,
                };
              },
              { source, layout }
            )
          );
          let routePoints = 0;
          let routeLength = 0;
          for (const [, route] of connections) {
            routePoints += route.length;
            for (let i = 1; i < route.length; i++) {
              routeLength += Math.hypot(route[i].x - route[i - 1].x, route[i].y - route[i - 1].y);
            }
          }
          return {
            compileMs,
            renderMs,
            ...svgStats(svg, name, attempt),
            shapes: shapes.length,
            connections: connections.length,
            routePoints,
            routeLength: Math.round(routeLength),
            leafBoxOverlaps: leafBoxOverlaps(shapes),
            contentHash: sha(
              JSON.stringify([
                shapes.map(([id]) => id).sort(),
                connections.map(([id]) => id).sort(),
              ])
            ),
            geometryHash: sha(JSON.stringify([shapes, connections])),
          };
        });
      } finally {
        // Closing the context terminates the worker even when a compile exceeded the deadline.
        await context.close();
      }
    }
  } finally {
    await browser.close();
    server.close();
  }
}

async function deadline(operation) {
  let timer;
  try {
    return await Promise.race([
      operation,
      new Promise((_, reject) => {
        timer = setTimeout(() => reject(new Error("exceeded " + timeout + " ms")), timeout);
      }),
    ]);
  } finally {
    clearTimeout(timer);
  }
}
