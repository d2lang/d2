import { expect, test } from "bun:test";
import { D2 } from "../../dist/node-esm/index.js";

const payments = `
direction: right
payments: {
  charge.shape: port
  paid: Settled {shape: port {side: right; marker: tab}}
  idle: "" {shape: port {side: bottom}}
  charge -> worker -> paid
}
web -> payments.charge
mobile -> payments.charge
payments.paid -> queue
`;

test("named ports survive layout, serialization and rendering", async () => {
  const d2 = new D2();
  try {
    for (const layout of ["dagre", "elk", "tala"]) {
      const { graph, diagram, renderOptions } = await d2.compile(payments, { layout });
      const port = (id) => graph.objects.find((o) => o.id === id).attributes.port;
      expect(port("charge")).toEqual({ side: "auto", marker: "square" });
      expect(port("paid")).toEqual({ side: "right", marker: "tab" });
      expect(port("idle")).toEqual({ side: "bottom", marker: "none" });

      const shape = (id) => diagram.shapes.find((s) => s.id === id);
      const owner = shape("payments");
      const tab = shape("payments.paid");
      expect(owner.portMarker).toBeUndefined();
      expect(tab.portMarker).toBe("tab");
      expect(
        Math.abs(tab.pos.x + tab.width / 2 - (owner.pos.x + owner.width))
      ).toBeLessThanOrEqual(1);
      expect(shape("payments.charge").portMarker).toBe("square");
      expect(shape("payments.idle")).toMatchObject({
        portMarker: "none",
        width: 0,
        height: 0,
      });
      const incoming = diagram.connections.filter((c) => c.dst === "payments.charge");
      expect(incoming.map((c) => c.src).sort()).toEqual(["mobile", "web"]);
      expect(diagram.connections).toContainEqual(
        expect.objectContaining({ src: "payments.paid", dst: "queue" })
      );

      const copy = JSON.parse(JSON.stringify(diagram));
      const svg = await d2.render(copy, renderOptions);
      expect(svg.match(/>Settled<\/text>/g)).toHaveLength(1);
      expect(svg).not.toContain(">idle</text>");
      const text = await d2.render(copy, { ascii: true });
      expect(text).toContain("Settled");
      expect(text).toContain("□");
    }
  } finally {
    await d2.dispose();
  }
}, 20000);

test("validation reports invalid port declarations before layout", async () => {
  const d2 = new D2();
  try {
    expect((await d2.validate(payments)).valid).toBe(true);
    for (const [source, message] of [
      ["pin.shape: port", "a port must be declared inside a shape"],
      ["svc.pin.shape: port {side: middle}", "port shape.side must be"],
      ["svc.pin.shape: port {marker: dot}", "port shape.marker must be"],
    ]) {
      const report = await d2.validate(source);
      expect(report.valid).toBe(false);
      expect(report.diagnostics[0].message).toContain(message);
    }
  } finally {
    await d2.dispose();
  }
}, 20000);

test("a branch links two connections and preserves the addressed table column", async () => {
  const d2 = new D2();
  try {
    const { graph, diagram } = await d2.compile(
      `orders: {shape: sql-table; customer: int}
orders.customer -> customers
publish -> queue
(orders.customer -> customers)[0] -> (publish -> queue)[0]`,
      { layout: "tala" }
    );
    expect(graph.edges[0].memberAddress).toEqual({ Src: ".customer", Dst: "", Index: 0 });
    const { srcEdgePosition, dstEdgePosition } = graph.edges[2];
    for (const position of [srcEdgePosition, dstEdgePosition]) {
      expect(position).toBeGreaterThan(0);
      expect(position).toBeLessThan(1);
    }
    const [source, destination, branch] = diagram.connections;
    expect(branch).toMatchObject({
      srcIsConnection: true,
      src: source.id,
      dstIsConnection: true,
      dst: destination.id,
    });
  } finally {
    await d2.dispose();
  }
}, 20000);
