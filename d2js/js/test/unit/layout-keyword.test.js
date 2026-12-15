import { expect, test } from "bun:test";
import { D2 } from "../../dist/node-esm/index.js";

test("per-container layouts compile without an engine option", async () => {
  const d2 = new D2();
  try {
    const source = `
layout: grid {columns: 2}
pipeline: {shape: package; layout: hierarchical {orthogonal: false}; a -> b}
services: {layout: orthogonal; ui -> api}
cells: {layout: grid {map: |
  topRow topRow
  foo _
|}}
other: {layout: auto; x -> y}
`;
    const formatted = await d2.format(source);
    expect(formatted).not.toContain("|md");
    const { graph, diagram } = await d2.compile(formatted);
    const attrs = (id) => graph.objects.find((o) => o.id === id).attributes;
    expect(attrs("pipeline").shape.value).toBe("package");
    expect(attrs("pipeline").layout.value).toBe("hierarchical");
    expect(attrs("pipeline").hierarchy.orthogonal).toBe(false);
    expect(attrs("services").layout.value).toBe("orthogonal");
    expect(attrs("cells").gridMap.toprow.columns).toBe(2);
    expect(attrs("other").layout.value).toBe("auto");
    expect(diagram.shapes.some((s) => s.id === "cells.foo")).toBe(true);
    await d2.compile("layout: orthogonal; a -> b", { ascii: true });
  } finally {
    await d2.dispose();
  }
}, 30000);
