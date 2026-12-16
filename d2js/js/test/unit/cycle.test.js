import { expect, test } from "bun:test";
import { D2 } from "../../dist/node-esm/index.js";

test("TALA cycles preserve options and painted arcs across cached edits", async () => {
  const d2 = new D2();
  try {
    for (const start of ["left", "right", "left"]) {
      const { graph, diagram, renderOptions } = await d2.compile(
        `mesh: {
  shape: package
  layout: cycle {center: H; start: ${start}}
  A -> B -> C -> D -> A
  H -> *
}
(mesh.A -> mesh.B)[0] -> Audit`,
        { layoutCache: true }
      );
      const mesh = graph.objects.find((o) => o.id === "mesh");
      expect(mesh.attributes.shape.value).toBe("package");
      expect(mesh.attributes.layout.value).toBe("cycle");
      expect(mesh.attributes.cycle).toEqual({ center: "H", start });
      const position = (id) => diagram.shapes.find((s) => s.id === "mesh." + id).pos;
      expect(position("A").x < position("H").x).toBe(start === "left");
      expect(diagram.hasCycleLayout).toBe(true);
      expect(diagram.connections).toHaveLength(9);
      expect(diagram.connections.filter((c) => c.isCurve)).toHaveLength(4);
      const svg = await d2.render(JSON.parse(JSON.stringify(diagram)), renderOptions);
      expect(svg).toContain("connection-junction");
      expect(svg).not.toMatch(/NaN|Infinity/);
      const text = await d2.render(diagram, { ascii: true });
      expect(text.match(/[▲▶▼◀]/g)).toHaveLength(9);
      expect(text).toContain("●");
    }
    const invalid = await d2.validate("layout: cycle {center: H}\nA -> B");
    expect(invalid.valid).toBe(false);
    expect(invalid.diagnostics[0].message).toContain("direct child");
  } finally {
    await d2.dispose();
  }
}, 20000);
