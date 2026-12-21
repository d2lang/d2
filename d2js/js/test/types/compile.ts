import {
  D2,
  type ClassField,
  type ClassMethod,
  type CompileOptions,
  type CompileRequest,
  type CompileResponse,
  type Config,
  type Edge,
  type GraphObject,
  type ImageFit,
  type ImagePosition,
  type PortMarker,
  type PortSide,
  type RenderOptions,
  type SequenceNumberStyle,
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
  layoutCache: true,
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
const d2Version: Promise<string> = d2.version();
const d2JSVersion: Promise<string> = d2.jsVersion();
const disposed: Promise<void> = d2.dispose();
// @ts-expect-error version() takes no arguments.
d2.version("unexpected");
// @ts-expect-error jsVersion() takes no arguments.
d2.jsVersion("unexpected");
// @ts-expect-error The formatter accepts source text.
d2.format(request);

for (const layout of ["dagre", "elk", "tala"] as const) {
  d2.compile(source, { layout });
  d2.compile({ ...request, inputPath: "index", options: { layout } });
}

configured.then((response) => {
  response.diagram.shapes[0]?.portMarker satisfies PortMarker | undefined;
  const cycle = response.graph.objects[0]?.attributes.cycle;
  if (cycle) {
    cycle.center satisfies string | undefined;
    cycle.start = "top";
    // @ts-expect-error Rotation is automatic or fixed to one of four sides.
    cycle.start = "north";
  }
  response.graph.objects[0]?.attributes.layout?.value satisfies string | undefined;
  response.graph.objects[0]?.attributes.hierarchy?.orthogonal satisfies
    | boolean
    | undefined;
  const port = response.graph.objects[0]?.attributes.port;
  if (port) {
    port.side satisfies PortSide;
    port.marker satisfies PortMarker;
    // @ts-expect-error The port must attach to a side or use automatic placement.
    port.side = "center";
  }
  // @ts-expect-error Unsupported marker.
  response.diagram.shapes[0].portMarker = "dot";
  response.diagram.shapes.filter((shape) => shape.sequenceRole === "branch");
  response.diagram.shapes.filter((shape) => shape.sequenceRole === "delete");
  response.diagram.boardPath satisfies string[] | undefined;
  response.diagram.connections[0]?.sourceID satisfies string | undefined;
  response.diagram.connections.filter((edge) => edge.sequenceRole === "lifeline");
  response.diagram.shapes[0]?.sequenceRepeatOf satisfies string | undefined;
  response.diagram.shapes[0]?.sequenceAppendixLeft satisfies boolean | undefined;
  response.graph.objects[0]?.sequenceAppendixLeft satisfies boolean | undefined;
  const numbered: boolean | undefined =
    response.graph.root?.attributes.sequence?.numbered;
  response.graph.root?.attributes.sequence?.numberStyle satisfies
    | SequenceNumberStyle
    | undefined;
  response.graph.edges[0]?.sequenceNumberStyle satisfies SequenceNumberStyle | undefined;
  response.graph.edges[0]?.sequenceReplyInset satisfies number | undefined;
  const captionFill: string | undefined = response.graph.objects[0]?.labelFill?.value;

  const renderOptions: RenderOptions = response.renderOptions;
  d2.render(response.diagram, renderOptions);
  d2.render(response.diagram, { omitVersion: true });
  renderOptions.omitVersion satisfies boolean | undefined;
  response.diagram.shapes[0].fillPatternColor = "white";
  response.diagram.root.fillPatternColor = "#ffffff";
  const shapeStyle = response.graph.edges[0]?.attributes?.style;
  if (shapeStyle) {
    shapeStyle.fillPatternColor = { value: "white" };
  }

  const diagramConfig: Config | undefined = response.diagram.config;
  if (diagramConfig) {
    diagramConfig.animateProgress satisfies boolean | undefined;
    diagramConfig.animateProgressColor satisfies string | undefined;
    diagramConfig.animateInterval satisfies number | undefined;
    diagramConfig.animateDuration satisfies number | undefined;
    diagramConfig.scale satisfies number | undefined;
    diagramConfig.forceAppendix satisfies boolean | undefined;
    diagramConfig.sketch satisfies boolean | undefined;
    diagramConfig.themeID satisfies number | undefined;
    diagramConfig.darkThemeID satisfies number | undefined;
    diagramConfig.pad satisfies number | undefined;
    diagramConfig.center satisfies boolean | undefined;
    diagramConfig.title satisfies string | undefined;
    diagramConfig.description satisfies string | undefined;
    diagramConfig.layoutEngine satisfies string | null | undefined;
    diagramConfig.themeOverrides satisfies RenderOptions["themeOverrides"];
    diagramConfig.darkThemeOverrides satisfies RenderOptions["darkThemeOverrides"];
    diagramConfig.data satisfies { [key: string]: any } | undefined;
    d2.render(response.diagram, diagramConfig);
  }
  d2.render({
    ...response.diagram,
    config: {
      ...diagramConfig,
      layoutEngine: "tala",
      data: { "tala-seeds": [1] },
    },
  });
  d2.render({
    ...response.diagram,
    config: { layoutEngine: null },
  });
  d2.render({
    ...response.diagram,
    // @ts-expect-error Render-only options do not belong on Diagram.config.
    config: { noXMLTag: true },
  });

  response.diagram.monoFontFamily satisfies string | undefined;
  response.diagram.legend?.label satisfies string | undefined;
  response.graph.isPartialLayout satisfies boolean | undefined;
  response.graph.legend?.label satisfies string | undefined;
  response.graph.legend?.objects satisfies (GraphObject | undefined)[] | undefined;
  response.graph.legend?.edges satisfies (Edge | undefined)[] | undefined;

  const shape = response.diagram.shapes[0];
  if (shape) {
    shape.iconBorderRadius satisfies number | undefined;
    shape.imageFit satisfies ImageFit | undefined;
    shape.imagePosition satisfies ImagePosition | undefined;
    shape.tooltipPosition satisfies string | undefined;
    for (const imageFit of ["contain", "cover", "fill", "none", "scale-down"] as const) {
      d2.render({ ...response.diagram, shapes: [{ ...shape, imageFit }] });
    }
    for (const imagePosition of [
      "top-left",
      "top-center",
      "top-right",
      "center-left",
      "center",
      "center-center",
      "center-right",
      "bottom-left",
      "bottom-center",
      "bottom-right",
    ] as const) {
      d2.render({
        ...response.diagram,
        shapes: [
          { ...shape, iconBorderRadius: 6, imagePosition, tooltipPosition: "top-left" },
        ],
      });
    }
    // @ts-expect-error Unsupported image fit values are rejected.
    d2.render({ ...response.diagram, shapes: [{ ...shape, imageFit: "stretch" }] });
    // @ts-expect-error Unsupported image position values are rejected.
    d2.render({ ...response.diagram, shapes: [{ ...shape, imagePosition: "middle" }] });
    if ("columns" in shape) {
      shape.primaryKey satisfies number[] | undefined;
      shape.primaryKeyLabelWidth satisfies number | undefined;
    }
    if ("fields" in shape) {
      shape.fields[0]?.underline satisfies boolean | undefined;
      shape.methods[0]?.underline satisfies boolean | undefined;
    }
  }
  const classField: ClassField = { name: "id", type: "int", visibility: "public" };
  const classMethod: ClassMethod = { name: "run", return: "void", visibility: "public" };
  classField.underline satisfies boolean | undefined;
  classMethod.underline satisfies boolean | undefined;

  const edge = response.diagram.connections[0];
  if (edge) {
    edge.sequenceNumber satisfies number | undefined;
    edge.sequenceNumberStyle satisfies
      | "paired"
      | "inline"
      | "filled"
      | "tinted"
      | undefined;
    edge.sequenceNumberWidth satisfies number | undefined;
    edge.sequenceReplyInset satisfies number | undefined;
    edge.motionTip satisfies "source" | "destination" | undefined;
    edge.codeFontColor satisfies boolean | undefined;
    edge.iconShape satisfies "circle" | "square" | "triangle" | "diamond" | undefined;
    edge.iconLabel satisfies string | undefined;
    edge.iconFill satisfies string | undefined;
    edge.iconStroke satisfies string | undefined;
    edge.iconFontColor satisfies string | undefined;
    edge.iconAnimation?.rate satisfies number | undefined;
    edge.iconAnimation?.durationMs satisfies number | undefined;
    edge.iconAnimation?.previousID satisfies string | undefined;
    edge.icon?.Path satisfies string | undefined;
    edge.srcLabel?.labelStroke satisfies string | undefined;
    edge.srcLabel?.labelStrokeWidth satisfies number | undefined;
    edge.srcLabel?.labelBorderRadius satisfies number | undefined;
    edge.srcLabel?.labelOpacity satisfies number | undefined;
    edge.dstLabel?.labelStroke satisfies string | undefined;
    edge.dstLabel?.labelStrokeWidth satisfies number | undefined;
    edge.dstLabel?.labelBorderRadius satisfies number | undefined;
    edge.dstLabel?.labelOpacity satisfies number | undefined;
    d2.render({
      ...response.diagram,
      connections: [{ ...edge, motionTip: "destination", dstArrow: "cross" }],
    });
    // @ts-expect-error Unsupported trace endpoints are rejected.
    d2.render({ ...response.diagram, connections: [{ ...edge, motionTip: "middle" }] });
    // @ts-expect-error Unsupported arrowheads are rejected.
    d2.render({ ...response.diagram, connections: [{ ...edge, dstArrow: "star" }] });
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
  const obj = response.graph.objects[0];
  if (obj) {
    obj.references?.[0]?.key_path_index satisfies number | undefined;
    obj.box?.TopLeft?.x satisfies number | undefined;
    obj.box?.Width satisfies number | undefined;
    obj.motionOffset?.x satisfies number | undefined;
    obj.labelPosition satisfies string | undefined;
    obj.iconPosition satisfies string | undefined;
    obj.contentAspectRatio satisfies number | undefined;
    obj.elkLayerConstraint satisfies string | undefined;
    obj.class?.fields[0]?.underline satisfies boolean | undefined;
    obj.class?.methods[0]?.underline satisfies boolean | undefined;
    obj.sql_table?.primaryKey satisfies number[] | undefined;
    obj.sql_table?.primaryKeyLabelWidth satisfies number | undefined;
    obj.zIndex satisfies number | undefined;
    obj.attributes.imageFit satisfies ImageFit | undefined;
    obj.attributes.imagePosition satisfies ImagePosition | undefined;
    obj.attributes.gridRowsFirst satisfies boolean | undefined;
    const sizing = obj.attributes.gridSizing;
    sizing?.widths satisfies number[] | undefined;
    sizing?.heights satisfies number[] | undefined;
    sizing?.padding satisfies number | undefined;
    sizing?.fitWidth satisfies boolean | undefined;
    sizing?.fitHeight satisfies boolean | undefined;
    obj.wrappedLabel satisfies string | undefined;
    obj.sequenceNoteContinuation satisfies boolean | undefined;
    obj.sequencePath satisfies string[] | undefined;
    obj.attributes.tooltipPosition?.value satisfies string | undefined;
    // @ts-expect-error imageFit is a string union on Attributes, not a Scalar.
    obj.attributes.imageFit?.value;
  }
  const branch = response.graph.edges[0];
  branch?.wrappedLabel satisfies string | undefined;
  branch?.srcEdgePosition satisfies number | undefined;
  branch?.dstEdgePosition satisfies number | undefined;
  branch?.memberAddress?.Src satisfies string | undefined;
  branch?.memberAddress?.Dst satisfies string | undefined;
  branch?.memberAddress?.Index satisfies number | undefined;
  response.graph.edges[0]?.iconShape?.value satisfies string | undefined;
  response.graph.edges[0]?.iconLabel?.value satisfies string | undefined;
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
