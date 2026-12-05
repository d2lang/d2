import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { test } from "node:test";
import { chromium, webkit } from "playwright-core";

const script = await readFile(
  new URL("../../../../internal/d2cli/static/watch.js", import.meta.url),
  "utf8"
);

for (const engine of [chromium, webkit]) {
  test(engine.name() + " refits live watch updates", { timeout: 30_000 }, async (t) => {
    const browser = await engine.launch();
    t.after(() => browser.close());
    const page = await browser.newPage({ viewport: { width: 800, height: 600 } });
    await page.route("http://watch.test/**", (route) =>
      route.fulfill({
        contentType: "text/html",
        body: `<!doctype html><head><link id="favicon" rel="icon">
          <script>${script}</script></head><body><div id="d2-err"></div>
          <div id="d2-svg-container"></div></body>`,
      })
    );
    const socketReady = Promise.withResolvers();
    await page.routeWebSocket("ws://watch.test/watch", socketReady.resolve);
    await page.goto("http://watch.test/");
    const socket = await socketReady.promise;

    const dimensions = async (id, width, height, scale) => {
      const svg = `<svg xmlns="http://www.w3.org/2000/svg"><svg class="d2-svg"
        id="${id}" width="${width}" height="${height}"/></svg>`;
      socket.send(JSON.stringify({ svg, scale }));
      return page.locator(`svg#${id}`).evaluate((board) => [
        Number(board.getAttribute("width")),
        Number(board.getAttribute("height")),
      ]);
    };

    assert.deepEqual(await dimensions("small", 100, 70), [100, 70]);
    assert.deepEqual(await dimensions("wide", 1600, 1000), [784, 490]);
    assert.deepEqual(await dimensions("tall", 720, 1600), [263, 584]);
    assert.deepEqual(await dimensions("small-again", 100, 70), [100, 70]);
    assert.deepEqual(await dimensions("custom-scale", 1600, 1000, 0.5), [800, 500]);
  });
}
