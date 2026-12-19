import { expect, test } from "bun:test";
import { D2 } from "../../dist/node-esm/index.js";

const sequence = "layout: sequence\na -> b: call";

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

test("sequenceWidth wraps prose during compilation and preserves the source label", async () => {
  const d2 = new D2();
  try {
    const label =
      "Request an export of the last ninety days of purchases on this account";
    const input = "layout: sequence\nClient -> API: " + label;
    const width = (svg) => Number(svg.match(/viewBox="0 0 (\d+) /)[1]);
    const { diagram, graph, renderOptions } = await d2.compile(input, {
      sequenceWidth: 360,
    });
    const message = diagram.connections.find((c) => c.sequenceRole === "message");
    expect(message.label).toBe(label);
    expect(message.wrappedLabel).toContain("\n");
    expect(graph.edges[0].wrappedLabel).toBe(message.wrappedLabel);
    expect(width(await d2.render(diagram, renderOptions))).toBeLessThanOrEqual(360);
    expect(width(await d2.renderSVG(input))).toBeGreaterThan(360);
    const shared = `layout: sequence
Shop -> Bank: Reserve
Shop.expiry: ${label} {shape: page}
Bank.expiry: {shape: page}`;
    const fitted = await d2.compile(shared, { sequenceWidth: 320 });
    const notes = fitted.diagram.shapes.filter((s) => s.sequenceRole === "note");
    expect(notes).toHaveLength(1);
    expect(notes[0].label).toBe(label);
    expect(notes[0].wrappedLabel).toContain("\n");
    const pages = fitted.graph.objects.filter((obj) => obj.id === "expiry");
    expect(pages[0].wrappedLabel).toBe(notes[0].wrappedLabel);
    expect(pages[1].sequenceNoteContinuation).toBe(true);
    expect(
      width(await d2.render(fitted.diagram, fitted.renderOptions))
    ).toBeLessThanOrEqual(320);
    const tooltip = "Receives a signed payment receipt.";
    const withNotes = await d2.compile(
      `layout: sequence\nClient: {tooltip: ${tooltip}}\nClient -> API: Pay`,
      { sequenceWidth: 280, forceAppendix: true }
    );
    expect(withNotes.diagram.shapes[0].tooltip).toBe(tooltip);
    const printed = await d2.render(withNotes.diagram, withNotes.renderOptions);
    expect(width(printed)).toBeLessThanOrEqual(280);
    expect(printed).toContain(">payment receipt.</tspan>");
    for (const sequenceWidth of [0, -1, 12.5, NaN, Infinity]) {
      const result = await d2.compile(input, { sequenceWidth }).catch((err) => err);
      expect(result.message).toBe("sequenceWidth must be a positive integer");
    }
  } finally {
    await d2.dispose();
  }
}, 20000);

test("a single board target fits at compile time", async () => {
  const d2 = new D2();
  try {
    const input = `layout: sequence
Client -> API: Request an export of every transaction in the last ninety days
scenarios: {
  delayed: {
    Client -- Client: Wait 2 seconds
    API -> Client: Export will be available in the morning
  }
}`;
    const opts = { target: "scenarios.delayed", sequenceWidth: 360, title: "Report" };
    const { diagram, renderOptions } = await d2.compile(input, opts);
    expect(renderOptions.pad).toBe(24);
    expect(diagram.connections[0].wrappedLabel).toBeFalsy();
    expect(diagram.scenarios[0].connections[0].wrappedLabel).toContain("\n");
    for (const svg of [
      await d2.render(diagram, renderOptions),
      await d2.renderSVG(input, opts),
    ]) {
      expect(Number(svg.match(/viewBox="0 0 (\d+) /)[1])).toBeLessThanOrEqual(360);
      expect(svg).toContain("morning");
      expect(svg).toContain("Client waits 2 seconds.");
    }
    const multi = await d2.compile(input, { target: "*", sequenceWidth: 360 });
    expect(multi.renderOptions.pad).toBe(100);
    expect(multi.diagram.scenarios[0].connections[0].wrappedLabel).toBeFalsy();
  } finally {
    await d2.dispose();
  }
}, 20000);

test("sequences default to paired badges and keep the numbering style in the graph", async () => {
  const d2 = new D2();
  try {
    const { diagram, graph } = await d2.compile(
      sequence + "\na -- b: waiting\nb -> a: reply {style.stroke-dash: 3}"
    );
    expect(graph.root.attributes.sequence).toMatchObject({
      numbered: true,
      numberStyle: "paired",
    });
    expect(graph.edges[0].sequenceNumberStyle).toBe("paired");
    const messages = diagram.connections.filter((c) => c.sequenceRole === "message");
    expect(messages.map((c) => c.sequenceNumberStyle)).toEqual([
      "paired",
      undefined,
      "paired",
    ]);
    expect(messages.map((c) => c.sequenceNumber)).toEqual([1, undefined, 2]);
    const svg = await d2.render(diagram);
    expect(svg.match(/<rect [^>]*\bsequence-number\b/g)).toHaveLength(2);
    expect(svg).toContain(">call</text>");
    expect(svg).toContain(">waiting</text>");
    expect(svg).toContain(">reply</text>");
    expect(svg).not.toContain(">1. call</text>");
  } finally {
    await d2.dispose();
  }
}, 20000);

test("Markdown and code share one inline number per message", async () => {
  const d2 = new D2();
  try {
    for (const source of [
      '|json\n  {"id": 42}\n|',
      '|md\n  **Order**\n\n  ```json\n  {"id": 42}\n  ```\n|',
    ]) {
      const input =
        "layout: sequence {numbered: inline}\nApp -> API: " +
        source +
        "\nAPI -> App: Created";
      const svg = await d2.renderSVG(input);
      expect(svg).toContain("fill-N6 stroke-N4");
      expect(svg.match(/>1\.<\/text>/g)).toHaveLength(1);
      expect(svg).toContain(">2. Created</text>");
    }
  } finally {
    await d2.dispose();
  }
}, 20000);

test("create and delete attach to a worker's actual lifetime without a flag", async () => {
  const d2 = new D2();
  try {
    const source = [
      "layout: sequence {mirrored: true}",
      "Queue -> Worker.create: Start",
      "Worker -> Queue: Ready",
      "Queue -> Worker.delete: Stop",
    ].join("\n");
    const { diagram } = await d2.compile(source);
    const worker = diagram.shapes.find((s) => s.id === "Worker");
    const queue = diagram.shapes.find((s) => s.id === "Queue");
    expect(worker.pos.y).toBeGreaterThan(queue.pos.y);
    const end = diagram.shapes.find((s) => s.sequenceRole === "delete");
    expect(end.id).toBe("Worker.delete");
    expect(
      diagram.shapes.some((s) => s.id === "Worker.mirror" || s.id === "Worker.create")
    ).toBe(false);
    expect(diagram.connections.find((e) => e.label === "Start").dst).toBe("Worker");
    expect(diagram.connections.find((e) => e.label === "Stop").dst).toBe(end.id);
  } finally {
    await d2.dispose();
  }
}, 20000);

test("wait markers use the dotted separator style without consuming a number", async () => {
  const d2 = new D2();
  try {
    const source = [
      "layout: sequence {numbered: inline}",
      "Shop -> API.pay: Pay $49",
      "API.pay -> Bank: Authorize",
      "Shop -- Bank: Wait 2 seconds",
      "API.pay -> Bank: Retry with the same key",
      "Bank -> API.pay: Result",
    ].join("\n");
    const { diagram } = await d2.compile(source);
    const wait = diagram.connections.find((c) => c.label === "Wait 2 seconds");
    expect(wait).toMatchObject({
      sequenceRole: "message",
      fontSize: 16,
      bold: true,
      strokeDash: 2,
      strokeWidth: 1,
      labelPosition: "INSIDE_MIDDLE_RIGHT",
    });
    expect(wait.sequenceNumber).toBeUndefined();
    expect(wait.sequenceNumberStyle).toBeUndefined();
    expect(diagram.connections[3].sequenceNumber).toBe(3);
    const svg = await d2.render(diagram);
    expect(svg).toContain(">Wait 2 seconds</text>");
    expect(svg).toContain(">3. Retry with the same key</text>");
  } finally {
    await d2.dispose();
  }
}, 20000);

test("branch numbers preserve the global sequence in the graph and target", async () => {
  const d2 = new D2();
  try {
    const { diagram, graph } = await d2.compile(`${sequence}
result: {
  shape: edge-group {branched: true; numbered: true}
  hit: {b -> a: Found}
  miss: {b -> a: Missing}
}
a -> b: Done`);
    const messages = diagram.connections.filter((c) => c.sequenceRole === "message");
    for (const edges of [graph.edges.filter((e) => e.sequenceNumber), messages]) {
      expect(edges.map((e) => e.sequenceNumber)).toEqual([1, 2, 3, 4]);
      expect(edges.map((e) => e.sequenceNumberText)).toEqual([
        undefined,
        "2a",
        "2b",
        "3",
      ]);
    }
    expect(await d2.render(diagram)).toContain(">2b</text>");
  } finally {
    await d2.dispose();
  }
}, 20000);

test("the ordered SVG description survives serialization and accepts an override", async () => {
  const d2 = new D2();
  try {
    const { diagram } = await d2.compile("layout: sequence\nShop <- Bank: Done", {
      title: "Payment",
    });
    const restored = JSON.parse(JSON.stringify(diagram));
    expect(restored.sequenceDescription).toBe("Bank sends “Done” to Shop.");
    const svg = await d2.render(restored);
    expect(svg).toContain('aria-describedby="');
    expect(svg).toContain(">Bank sends “Done” to Shop.</desc>");
    const custom = await d2.render(restored, { description: "Paid" });
    expect(custom).toContain(">Paid</desc>");
    expect(custom).not.toContain("Bank sends");
  } finally {
    await d2.dispose();
  }
}, 20000);

test("decision titles and visible links survive a sequence round trip", async () => {
  const d2 = new D2();
  try {
    const { diagram, renderOptions } = await d2.compile(
      `layout: sequence
API.hold: Manual review {shape: page; style.opacity: 0; link: https://example.org/audit}
User -> API: Approve {style.opacity: 0; link: https://example.org/approval}
User -- API: "" {icon.shape: diamond; link: https://example.org/status}
API -> User: Receipt {link: https://example.org/receipt; style.font-color: "#ffecb8"}`,
      { themeID: 200 }
    );
    const svg = await d2.render(JSON.parse(JSON.stringify(diagram)), renderOptions);
    expect(svg).not.toContain("https://example.org/audit");
    expect(svg).not.toContain("https://example.org/approval");
    expect(svg).toContain('<a href="https://example.org/status"');
    expect(svg).toContain("https://example.org/receipt");
    expect(svg).toMatch(
      /<text [^>]*fill="#ffecb8"[^>]*text-underline[^>]*>Receipt<\/text>/
    );

    const decision = await d2.compile(
      `layout: sequence
result: Card valid? {
  shape: edge-group {branched: true}
  approved: Yes {Bank -> Shop: Accept}
  declined: No {Bank -> Shop: Decline}
}`,
      { title: "Checkout" }
    );
    expect(decision.diagram.sequenceDescription).toBe(
      "Card valid? If yes, Bank sends “Accept” to Shop. If no, Bank sends “Decline” to Shop."
    );
  } finally {
    await d2.dispose();
  }
}, 20000);

test("overlapping deliveries keep send order and share an exact ACK turnaround", async () => {
  const d2 = new D2();
  try {
    const { diagram, graph } = await d2.compile(`layout: sequence
DB; App; CDN
DB -> App: Fresh {height: 160; vertical-gap: -100}
CDN -> App: Cached {height: 40; vertical-gap: 0}
App -> CDN: ACK
App -> DB: Done`);
    const restored = JSON.parse(JSON.stringify(diagram));
    const messages = restored.connections.filter((c) => c.sequenceRole === "message");
    expect(messages.map((e) => e.sequenceNumber)).toEqual([1, 2, 3, 4]);
    const [fresh, cached, ack, done] = messages.map((e) => e.route);
    expect(cached[0].y).toBe(fresh[1].y - 100);
    expect(cached[1].y).toBe(fresh[1].y - 60);
    expect(ack[0]).toEqual(cached[1]);
    expect(messages[1].sequenceReplyInset).toBeUndefined();
    expect(messages[2].sequenceReplyInset).toBeGreaterThan(0);
    expect(messages[2].sequenceReplyInset).toBe(graph.edges[2].sequenceReplyInset);
    expect(done[0].y).toBeGreaterThan(fresh[1].y);
    expect(await d2.render(restored)).toContain(">Cached</text>");
  } finally {
    await d2.dispose();
  }
}, 20000);

test("pipelined sends keep both endpoints and message numbers through JSON", async () => {
  const d2 = new D2();
  try {
    const { diagram } = await d2.compile(`layout: sequence
App -> Store: Part A {height: 120; vertical-gap: -46}
App -> Store: Part B {height: 120; vertical-gap: -46}
App -> Store: Part C {height: 120}
Store -> App: Saved`);
    const restored = JSON.parse(JSON.stringify(diagram));
    const messages = restored.connections.filter((c) => c.sequenceRole === "message");
    expect(messages.map((e) => e.sequenceNumber)).toEqual([1, 2, 3, 4]);
    const start = messages[0].route[0].y;
    const offsets = messages.slice(0, 3).map((e) => e.route.map((p) => p.y - start));
    expect(offsets).toEqual([
      [0, 120],
      [74, 194],
      [148, 268],
    ]);
    expect(messages[3].route[0].y).toBeGreaterThan(start + 268);
    expect(await d2.render(restored)).toContain(">Part C</text>");
  } finally {
    await d2.dispose();
  }
}, 20000);

test("immediate turns preserve endpoint label placement through JSON", async () => {
  const d2 = new D2();
  try {
    const { diagram } = await d2.compile(`layout: sequence
App -> DB: Send {height: 120; vertical-gap: 0; source-arrowhead: From; target-arrowhead: To}
DB -> App: Reply {height: 120; vertical-gap: 0; source-arrowhead: From; target-arrowhead: To}
App -> DB: Confirm {source-arrowhead: From; target-arrowhead: To}`);
    const saved = JSON.parse(JSON.stringify(diagram));
    const messages = saved.connections.filter((c) => c.sequenceRole === "message");
    expect(messages.map((c) => c.sequenceEndpointSide)).toEqual([
      "top",
      "split",
      "bottom",
    ]);
    expect(await d2.render(saved)).toBe(await d2.render(diagram));

    const { diagram: turn } = await d2.compile(`layout: sequence
App -> DB: Send {height: 14; vertical-gap: 0}
DB -> App: Reply {height: 14; label.near: outside-top-center}`);
    const restored = JSON.parse(JSON.stringify(turn));
    expect(
      restored.connections.find((c) => c.label === "Reply").sequenceLabelOffsetY
    ).toBeLessThan(0);
    expect(await d2.render(restored)).toBe(await d2.render(turn));
  } finally {
    await d2.dispose();
  }
}, 20000);
