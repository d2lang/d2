import { expect, test } from "bun:test";
import { D2 } from "../../dist/node-esm/index.js";

test("source selectors edit the same parallel connection with and without a branch", async () => {
  const d2 = new D2();
  const options = { layout: "tala", layoutCache: true };
  try {
    for (const op of ["null", "suspend"]) {
      for (const branch of ["", "\n(a -> b)[1] -> receipt"]) {
        const source = `a -> b: debit
a -> b: credit
(a -> b)[0]: ${op}
a -> b: bonus${branch}`;
        const { diagram, renderOptions } = await d2.compile(source, options);
        expect(diagram.boardPath).toEqual([]);
        const bonus = diagram.connections.find((c) => c.label === "bonus");
        expect(bonus.sourceID).toBe("(a -> b)[2]");
        expect(bonus.id).toBe(branch ? "(a -> b)[2]" : "(a -> b)[1]");
        const edited = await d2.compile(
          `${source}\n${bonus.sourceID}.style.stroke: red`,
          options
        );
        const red = edited.diagram.connections.filter((c) => c.stroke === "red");
        expect(red.map((c) => c.label)).toEqual(["bonus"]);
        expect(await d2.render(diagram, renderOptions)).toBe(
          await d2.renderSVG(source, options)
        );
      }
    }
  } finally {
    await d2.dispose();
  }
});

test("only addressable connections on authored boards have selectors", async () => {
  const d2 = new D2();
  try {
    const { diagram } = await d2.compile(`layers: {
  "v.2": {
    users: {shape: sql-table; id: int}
    orders: {shape: sql-table; uid: int}
    users.id -> orders.uid
    users -> orders
    steps: {next: {users.id -> orders.uid}}
  }
  flow: {
    layout: sequence
    f: {shape: edge-group; a -> b}
  }
}`);
    const [data, flow] = diagram.layers;
    expect(data.boardPath).toEqual(["v.2"]);
    expect(data.connections.map((c) => c.sourceID)).toEqual([
      "(users.id -> orders.uid)[0]",
      "(users -> orders)[0]",
    ]);
    expect(data.steps[0].boardPath).toEqual(["v.2", "next"]);
    expect(data.steps[0].connections.at(-1).sourceID).toBe("(users.id -> orders.uid)[1]");
    const message = flow.connections.find((c) => c.sequenceRole === "message");
    expect(message.sourceID).toBe("f.(a -> b)[0]");
    const lifelines = flow.connections.filter((c) => c.sequenceRole === "lifeline");
    expect(lifelines.length).toBeGreaterThan(0);
    for (const line of lifelines) expect(line.sourceID).toBeUndefined();

    const vars = await d2.compile("vars: {pair: {a -> b}}\nx: {...${pair}}");
    expect(vars.diagram.connections[0].sourceID).toBeUndefined();
  } finally {
    await d2.dispose();
  }
});

test("an array keeps the surviving parallel connection's source index", async () => {
  const d2 = new D2();
  try {
    const source = "Fruit -> [Apple, Pear, Apple]\n(Fruit -> Apple)[0]: null";
    const { diagram } = await d2.compile(source);
    expect(diagram.connections.map((c) => c.sourceID)).toEqual([
      "(Fruit -> Pear)[0]",
      "(Fruit -> Apple)[1]",
    ]);
    const key = diagram.connections[1].sourceID;
    const edited = await d2.compile(`${source}\n${key}.style.stroke: red`);
    const red = edited.diagram.connections.filter((c) => c.stroke === "red");
    expect(red.map((c) => c.sourceID)).toEqual([key]);
  } finally {
    await d2.dispose();
  }
});

test("commas inside quotes belong to the endpoint", async () => {
  const d2 = new D2();
  try {
    const { diagram } = await d2.compile('Origin -> ["0,1", "1,0"]');
    expect(diagram.connections.map((c) => c.dst)).toEqual(["0,1", "1,0"]);
    const error = await d2.compile("Fruit -> [Apple; Pear]").catch((err) => err);
    expect(error).toBeInstanceOf(Error);
    expect(error.message).toContain("use a comma or newline");
  } finally {
    await d2.dispose();
  }
});
