import { expect, test } from "bun:test";
import { D2 } from "../../dist/node-esm/index.js";

test("cached TALA edits preserve the current source, graph and SVG", async () => {
  const editor = new D2();
  const reference = new D2();
  const fresh = { layout: "tala" };
  const cached = { ...fresh, layoutCache: true };
  const start = "a -> b\na.style.fill: red";
  const color = "a -> b\na.style.fill: blue";
  const resize = "a: a much longer label\na -> b\na.style.fill: blue";
  try {
    for (const source of [start, color, resize, start]) {
      const actual = await editor.compile(source, cached);
      expect(actual).toEqual(await reference.compile(source, fresh));
    }
    expect(await editor.renderSVG(color, cached)).toBe(
      await reference.renderSVG(color, fresh)
    );
    expect(await editor.compile(start, fresh)).toEqual(
      await reference.compile(start, fresh)
    );
  } finally {
    await Promise.all([editor.dispose(), reference.dispose()]);
  }
}, 30000);
