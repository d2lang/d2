import { expect, test } from "bun:test";
import { D2 } from "../../dist/node-esm/index.js";

const sequence = "shape: sequence-diagram\na -> b: call";

test("standalone sequences inherit 24px of padding and preserve overrides", async () => {
  const d2 = new D2();
  try {
    const { diagram, renderOptions } = await d2.compile(sequence);
    expect(renderOptions.pad).toBe(24);
    expect(await d2.render(diagram)).toBe(await d2.render(diagram, { pad: 24 }));
    const zero = await d2.compile("vars.d2-config.pad: 0\n" + sequence);
    expect(zero.renderOptions.pad).toBe(0);
    expect((await d2.compile(sequence, { pad: 100 })).renderOptions.pad).toBe(100);
    expect((await d2.compile("a -> b")).renderOptions.pad).toBe(100);
  } finally {
    await d2.dispose();
  }
}, 20000);
