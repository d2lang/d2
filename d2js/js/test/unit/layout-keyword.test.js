import { expect, test } from "bun:test";
import { D2 } from "../../dist/node-esm/index.js";

test("per-container layouts compile without an engine option", async () => {
  const d2 = new D2();
  try {
    const source = `
layout: grid {columns: 2}
pipeline: {shape: package; layout: hierarchical {orthogonal: false}; a -> b}
services: {layout: orthogonal; ui -> api}
cells: {
  layout: grid {
    widths: fit 2 1
    heights: equal
    padding: 0
    map: |
      topRow topRow _
      foo    bar    baz
    |
  }
  foo: {width: fit; height: fit}
}
other: {layout: auto; x -> y}
receipt: {
  shape: package
  layout: sequence {mirrored: true; numbered: tinted}
  Shop -> Bank: Authorize
}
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
    expect(attrs("cells").gridSizing).toEqual({
      widths: [0, 2, 1],
      heights: [1],
      padding: 0,
    });
    expect(attrs("foo").gridSizing).toEqual({ fitWidth: true, fitHeight: true });
    expect(attrs("other").layout.value).toBe("auto");
    expect(attrs("receipt").shape.value).toBe("package");
    expect(attrs("receipt").layout.value).toBe("sequence");
    expect(attrs("receipt").sequence).toMatchObject({
      mirrored: true,
      numberStyle: "tinted",
    });
    expect(diagram.connections.find((c) => c.label === "Authorize").sequenceRole).toBe(
      "message"
    );
    expect(diagram.shapes.some((s) => s.id === "cells.foo")).toBe(true);
    await d2.compile("layout: orthogonal; a -> b", { ascii: true });
  } finally {
    await d2.dispose();
  }
}, 30000);
