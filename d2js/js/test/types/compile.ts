import {
  D2,
  type CompileOptions,
  type CompileRequest,
  type CompileResponse,
  type RenderOptions,
  type ValidationReport,
} from "../../index.js";

declare const d2: D2;
declare const input: string | CompileRequest;

const source = "x -> y";
new D2();
new D2({ workerURL: "/d2-worker.js" });
new D2({ workerURL: new URL("/d2-worker.js", "https://example.com") });
// @ts-expect-error The worker URL must identify a script.
new D2({ workerURL: 123 });
const request: CompileRequest = { fs: { index: source } };
const options: CompileOptions = {
  layout: "tala",
  sketch: false,
  animateDuration: 200,
  animateProgress: true,
  animateProgressColor: "#e53",
};

const defaults: Promise<CompileResponse> = d2.compile(source);
const configured: Promise<CompileResponse> = d2.compile(source, options);
const imported: Promise<CompileResponse> = d2.compile(request);
const overridden: Promise<CompileResponse> = d2.compile(request, options);
const dynamic: Promise<CompileResponse> = d2.compile(input, options);
const svg: Promise<string> = d2.renderSVG(source);
const importedSVG: Promise<string> = d2.renderSVG(input, options);
const validation: Promise<ValidationReport> = d2.validate(source, {
  warn: ["overwritten-style"],
});
d2.validate({
  fs: { "main.d2": source },
  inputPath: "main.d2",
  options: { layout: "elk" },
});
// @ts-expect-error Only the two opt-in checks are accepted.
d2.validate(source, { warn: ["typo"] });
const formattedSource: Promise<string> = d2.format(source);
const encoded: Promise<string> = d2.encode(source);
const decoded: Promise<string> = encoded.then((value) => d2.decode(value));
// @ts-expect-error The formatter accepts source text.
d2.format(request);

for (const layout of ["dagre", "elk", "tala"] as const) {
  d2.compile(source, { layout });
  d2.compile({ ...request, inputPath: "index", options: { layout } });
}

configured.then((response) => {
  response.diagram.shapes.filter((shape) => shape.sequenceRole === "branch");
  response.diagram.connections.filter((edge) => edge.sequenceRole === "lifeline");
  const numbered: boolean | undefined =
    response.graph.root?.attributes.sequence?.numbered;
  const captionFill: string | undefined = response.graph.objects[0]?.labelFill?.value;

  const renderOptions: RenderOptions = response.renderOptions;
  d2.render(response.diagram, renderOptions);

  const edge = response.diagram.connections[0];
  if (edge) {
    edge.sequenceNumber satisfies number | undefined;
    edge.sequenceNumberWidth satisfies number | undefined;
    edge.codeFontColor satisfies boolean | undefined;
    edge.iconShape satisfies "circle" | "square" | "triangle" | "diamond" | undefined;
    edge.iconAnimation?.rate satisfies number | undefined;
    edge.iconAnimation?.durationMs satisfies number | undefined;
    edge.iconAnimation?.previousID satisfies string | undefined;
    edge.icon?.Path satisfies string | undefined;
    const circle = {
      ...edge,
      icon: null,
      iconShape: "circle" as const,
      iconAnimation: { rate: 2 },
    };
    const image = {
      ...edge,
      icon: { Path: "letter.svg" },
      iconShape: undefined,
      iconAnimation: {},
    };
    for (const iconShape of ["circle", "square", "triangle", "diamond"] as const) {
      d2.render({ ...response.diagram, connections: [{ ...circle, iconShape }] });
    }
    d2.render({ ...response.diagram, connections: [image] });
    d2.render({
      ...response.diagram,
      connections: [{ ...circle, iconAnimation: { durationMs: 200 } }],
    });
    const mixed = { ...circle, iconAnimation: { rate: 2, durationMs: 200 } };
    // @ts-expect-error Choose either a departure rate or a looping trip duration.
    d2.render({ ...response.diagram, connections: [mixed] });
  }
  response.graph.edges[0]?.iconShape?.value satisfies string | undefined;
  response.graph.edges[0]?.attributes?.iconStyle?.animated?.value satisfies
    | string
    | undefined;

  // @ts-expect-error The response exposes renderOptions, not options.
  response.options;
});

// @ts-expect-error Compile options belong directly in the second argument.
d2.compile(source, { options: { layout: "tala" } });
// @ts-expect-error Object input uses the same flat second-argument options.
d2.compile(request, { options: { layout: "tala" } });
// @ts-expect-error Unsupported layout names are rejected.
d2.compile(source, { layout: "unknown" });
// @ts-expect-error An object input must supply its file contents.
d2.compile({ inputPath: "index" });
// @ts-expect-error Layout options belong in input.options, not the request root.
d2.compile({ fs: { index: source }, layout: "tala" });
