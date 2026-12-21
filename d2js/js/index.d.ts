export interface D2Options {
  /** Browser module worker script URL. Defaults to the embedded worker. */
  workerURL?: string | { readonly href: string };
}

export class D2 {
  constructor(options?: D2Options);

  /** Formats one D2 source file without resolving imports or running layout. */
  format(source: string): Promise<string>;

  /** Validates source and its imports without rendering. Source errors are returned in the report. */
  validate(
    input: string | ValidationRequest,
    options?: ValidationOptions
  ): Promise<ValidationReport>;

  /** Compiles and renders SVG in one worker call. Rejects if the effective options set ascii to true. */
  renderSVG(input: string | CompileRequest, options?: CompileOptions): Promise<string>;

  /** Options in input.options take precedence over the second argument. */
  compile(
    input: string | CompileRequest,
    options?: CompileOptions
  ): Promise<CompileResponse>;

  render(diagram: Diagram, options?: RenderOptions): Promise<string>;

  /** Encodes D2 source for the Playground's script query parameter. */
  encode(source: string): Promise<string>;

  /** Restores D2 source from the value of the Playground's script query parameter. */
  decode(encoded: string): Promise<string>;

  /** Returns the D2 core version bundled in the WebAssembly module. */
  version(): Promise<string>;

  /** Returns the D2.js package version built into the WebAssembly module. */
  jsVersion(): Promise<string>;

  /** Terminates the backing worker and rejects any pending operations. */
  dispose(): Promise<void>;
}

// Keep manual disposal typed when the consumer's TypeScript libs lack Symbol.asyncDispose.
type AsyncDisposeSymbol = typeof globalThis extends {
  Symbol: { readonly asyncDispose: infer Key };
}
  ? Extract<Key, symbol>
  : never;

/** Calls dispose() when an await using scope exits. */
export interface D2 extends Record<AsyncDisposeSymbol, () => Promise<void>> {}

export interface ThemeOverrides {
  n1?: string | null;
  n2?: string | null;
  n3?: string | null;
  n4?: string | null;
  n5?: string | null;
  n6?: string | null;
  n7?: string | null;
  b1?: string | null;
  b2?: string | null;
  b3?: string | null;
  b4?: string | null;
  b5?: string | null;
  b6?: string | null;
  aa2?: string | null;
  aa4?: string | null;
  aa5?: string | null;
  ab4?: string | null;
  ab5?: string | null;
}

export interface RenderOptions {
  /** Enable sketch mode, including pencil shading for animated solid fills [default: false]. */
  sketch?: boolean;
  /** Theme ID to use [default: 0] */
  themeID?: number;
  /** Theme ID to use when client is in dark mode */
  darkThemeID?: number;
  /** Replace color codes for theme */
  themeOverrides?: ThemeOverrides | null;
  /** Replace color codes for dark theme */
  darkThemeOverrides?: ThemeOverrides | null;
  /** Center the SVG in the containing viewbox [default: false] */
  center?: boolean;
  /** Pixels around the diagram. Defaults to 24 for a standalone or individually targeted sequence-diagram and 100 otherwise. */
  pad?: number;
  /** Overrides vars.d2-config.scale. A positive multiplier sets the SVG dimensions. Use -1 to fit the screen (default). */
  scale?: number;
  /** Adds a numbered SVG appendix for tooltips and links. Overrides vars.d2-config.force-appendix, including false. */
  forceAppendix?: boolean;
  /** Board to render (default: root). Use '*' for all boards or 'layers.x.*' for a board and its children. Multi-board SVG requires a positive animation interval. */
  target?: string;
  /** Minimum milliseconds per board in a multiboard SVG. A positive interval loops through all exported boards, including linked layers. Overrides vars.d2-config.animate-interval. Set to 0 to disable animation. */
  animateInterval?: number;
  /** Show a thin playback track with gaps at board changes. Defaults to the diagram's animate-progress setting, or true when a positive animation interval is configured. */
  animateProgress?: boolean;
  /** Fill color for elapsed playback time. Accepts an opaque named color, #RGB, or #RRGGBB. Overrides the diagram's animate-progress-color setting. The unplayed track uses the automatic color. */
  animateProgressColor?: string;
  /** Sets the SVG accessible name via <title>. Overrides vars.d2-config.title. */
  title?: string;
  /** Sets the SVG description via <desc>. Without a title, this text supplies the accessible name. Overrides vars.d2-config.description. */
  description?: string;
  /** Use a different salt for each inline SVG on the same page. The salt is mixed into the diagram hash used for generated IDs and styles. */
  salt?: string;
  /** Omit XML tag (<?xml ...?>) from output SVG files. Useful when generating SVGs for direct HTML embedding. */
  noXMLTag?: boolean;
  /** Omit the data-d2-version attribute from static and animated SVGs. */
  omitVersion?: boolean;
  /** Render as ASCII instead of SVG [default: false] */
  ascii?: boolean;
  /** ASCII rendering mode for text outputs. Options: 'standard' (basic ASCII chars) or 'extended' (Unicode chars) [default: 'extended'] */
  asciiMode?: "standard" | "extended";
}

export interface CompileOptions extends RenderOptions {
  /** Target width in unscaled pixels, including padding, for a standalone or individually targeted sequence-diagram. Wraps plain messages, auto-sized notes and printed footnotes when set. */
  sequenceWidth?: number;
  /** Transition duration in milliseconds (0–600000, default 0). Animates transitions into and out of linked layers during playback or direct navigation, and changes to numeric properties, solid colors, compatible gradients, variables, and grid layouts across steps and adjacent scenarios. Underlines, Markdown strikethroughs, and sketch fill shading can also animate between boards. Overrides vars.d2-config.animate-duration at compile time. */
  animateDuration?: number;
  /** Engine for the whole document. Set placement such as `layout: cycle` in the source. */
  layout?: "dagre" | "elk" | "tala";
  /** Reuse up to four recent TALA layouts for single-board edits in this instance. Disabled by default. */
  layoutCache?: boolean;
  /** A byte array containing .ttf file to use for the regular font. If none provided, Source Sans Pro Regular is used. */
  fontRegular?: Uint8Array;
  /** A byte array containing .ttf file to use for the italic font. If none provided, Source Sans Pro Italic is used. */
  fontItalic?: Uint8Array;
  /** A byte array containing .ttf file to use for the bold font. If none provided, Source Sans Pro Bold is used. */
  fontBold?: Uint8Array;
  /** A byte array containing .ttf file to use for the semibold font. If none provided, Source Sans Pro Semibold is used. */
  fontSemibold?: Uint8Array;
}

export interface ValidationOptions {
  /** Explicit layout engine for engine-specific source checks. */
  layout?: CompileOptions["layout"];
  /** Additional warnings to report alongside the defaults. */
  warn?: ("unmatched-glob" | "overwritten-style")[];
}

export interface ValidationRequest {
  /** Virtual files available for resolving imports. */
  fs: Record<string, string>;
  /** Entry file in fs. Defaults to "index". */
  inputPath?: string;
  /** Takes precedence over the options passed as the second argument. */
  options?: ValidationOptions;
}

/** Source positions are one-based. Columns count UTF-16 code units. */
export interface ValidationDiagnostic {
  severity: "error" | "warning";
  code?: string;
  file?: string;
  line?: number;
  column?: number;
  end_line?: number;
  end_column?: number;
  message: string;
}

export interface ValidationReport {
  format_version: string;
  valid: boolean;
  error_count: number;
  warning_count: number;
  diagnostics: ValidationDiagnostic[];
}

export interface CompileRequest {
  /** A mapping of D2 file paths to their content*/
  fs: Record<string, string>;
  /** The path of the entry D2 file [default: index]*/
  inputPath?: string;
  /** The CompileOptions to pass to the compiler*/
  options?: CompileOptions;
}

export interface CompileResponse {
  /**  Compiled D2 diagram*/
  diagram: Diagram /* d2target.Diagram */;
  /** RenderOptions: Render options merged with configuration set in diagram*/
  renderOptions: RenderOptions;
  fs: Record<string, string>;
  graph: Graph;
  inputPath: string;
}

export interface Config
  extends Pick<
      RenderOptions,
      | "animateProgress"
      | "animateProgressColor"
      | "animateInterval"
      | "scale"
      | "forceAppendix"
      | "sketch"
      | "themeID"
      | "darkThemeID"
      | "pad"
      | "center"
      | "title"
      | "description"
      | "themeOverrides"
      | "darkThemeOverrides"
    >,
    Pick<CompileOptions, "animateDuration"> {
  /** Layout engine configured in source (`vars.d2-config.layout-engine`). */
  layoutEngine?: string | null;
  /** User-defined configuration data embedded from `vars.d2-config.data`. */
  data?: { [key: string]: any };
}

export interface Diagram {
  /** Board names for source lookup, starting below the root ([]). Absent on tween samples. */
  boardPath?: string[];
  /** Custom TrueType faces encoded as base64. Retained on the root when serializing a compiled diagram. */
  customFonts?: { regular?: string; italic?: string; bold?: string; semibold?: string };
  config?: Config;
  name: string;
  /**
   * See docs on the same field in d2graph to understand what it means.
   */
  isFolderOnly: boolean;
  description?: string;
  /** Ordered text for a short, titled sequence when no description was supplied. */
  sequenceDescription?: string;
  /** Unscaled column width retained when a sequence can have printed footnotes. */
  sequenceWidth?: number;
  fontFamily?: any /* d2fonts.FontFamily */;
  monoFontFamily?: string /* d2fonts.FontFamily */;
  shapes: Shape[];
  connections: Connection[];
  root: Shape;
  legend?: Legend;
  layers?: (Diagram | undefined)[];
  scenarios?: (Diagram | undefined)[];
  steps?: (Diagram | undefined)[];
  /** Samples of this board's incoming transition. */
  tweenFrames?: Diagram[];
  /** Exclusive millisecond end offsets for nonuniform samples. Omitted for uniform timing. */
  tweenFrameEndsMS?: number[];
  gridMotion?: boolean;
  /** The board contains at least one scope placed on a circle. */
  hasCycleLayout?: boolean;
  layoutContinuity?: boolean;
  tweenDurationMS?: number;
  /** A box the board's bounds always include. Shared by the boards of an annotated animation. */
  canvas?: { x: number; y: number; width: number; height: number };
}

export interface Legend {
  label?: string;
  shapes?: Shape[];
  connections?: Connection[];
}

export type ImageFit = "contain" | "cover" | "fill" | "none" | "scale-down";

export type ImagePosition =
  | "top-left"
  | "top-center"
  | "top-right"
  | "center-left"
  | "center"
  | "center-center"
  | "center-right"
  | "bottom-left"
  | "bottom-center"
  | "bottom-right";

export type PortSide = "auto" | "left" | "right" | "top" | "bottom";
export type PortMarker = "square" | "tab" | "none";

export type Shape = (Class | SQLTable | Text) & ShapeBase;

export interface ShapeBase {
  /** Named endpoint on its owner's boundary. Connections reference this shape's id. */
  portMarker?: PortMarker;
  /** Timeline role for an opt-in sequence diagram. */
  sequenceRole?:
    | "container"
    | "actor"
    | "group"
    | "branch"
    | "span"
    | "note"
    | "event"
    | "delete"
    | "repeat";
  /** Participant ID whose tooltip and link footnotes this repeated header reuses. */
  sequenceRepeatOf?: string;
  /** Dock the activation's tooltip and link icons to the left. */
  sequenceAppendixLeft?: boolean;
  /** The Markdown label reflowed to fit its shape or a containing frame. */
  markdownWrapped?: boolean;
  /** Display-only line breaks for a plain sequence note. The label retains the original text. */
  wrappedLabel?: string;
  /** Add to pos for a continuous translation. A zero offset marks a whole-unit sample. */
  motionOffset?: { x: number; y: number };
  motionClip?: MotionClip;
  motionLabelTopLeft?: Point;
  /** Authored body bounds for an anchored label during a node entrance. */
  motionLabelBox?: MotionClip;
  /** Authored table height while appended rows drop into place. */
  rowReveal?: { fullHeight: number };
  /** Length fraction of a rectangular container outline in an incoming step sample. */
  outlineProgress?: number;
  motionScale?: number;
  id: string;
  type: string;
  classes?: string[];
  pos: Point;
  width: number /* int */;
  height: number /* int */;
  opacity: number /* float64 */;
  strokeDash: number /* float64 */;
  strokeWidth: number /* float64 */;
  strokeOpacity?: number /* float64 */;
  borderRadius: number /* int */;
  fill: string;
  fillPattern?: string;
  fillPatternColor?: string;
  sketchFillTransition?: { from: string; to: string; progress: number };
  stroke: string;
  animated: boolean;
  shadow: boolean;
  "3d": boolean;
  multiple: boolean;
  "double-border": boolean;
  tooltip: string;
  link: string;
  prettyLink?: string;
  icon?: IconURL | null;
  iconBorderRadius?: number /* int */;
  iconPosition: string;
  imageFit?: ImageFit;
  imagePosition?: ImagePosition;
  /**
   * Whether the shape should allow shapes behind it to bleed through
   * Currently just used for sequence diagram groups
   */
  blend: boolean;
  contentAspectRatio?: number /* float64 */;
  labelPosition?: string;
  tooltipPosition?: string;
  /** A mark and note drawn over the shape for this board. On a diagram's root, its caption. */
  annotation?: Annotation;
  /** The previous board's annotation while a sampled frame erases it. */
  leavingAnnotation?: Annotation;
  zIndex: number /* int */;
  level: number /* int */;
  /**
   * These are used for special shapes, sql-table and class
   */
  primaryAccentColor?: string;
  secondaryAccentColor?: string;
  neutralAccentColor?: string;
}

/** JSON representation of an icon URL in compiled diagrams and graphs. */
export interface IconURL {
  Scheme?: string;
  Opaque?: string;
  User?: Record<string, never> | null;
  Host?: string;
  Path?: string;
  RawPath?: string;
  OmitHost?: boolean;
  ForceQuery?: boolean;
  RawQuery?: string;
  Fragment?: string;
  RawFragment?: string;
}

export interface Point {
  x: number /* int */;
  y: number /* int */;
}

export interface MotionClip extends Point {
  width: number;
  height: number;
}

export interface Class {
  fields: ClassField[];
  methods: ClassMethod[];
}

export interface ClassField {
  name: string;
  type: string;
  visibility: string;
  underline?: boolean;
}

export interface ClassMethod {
  name: string;
  return: string;
  visibility: string;
  underline?: boolean;
}

export interface SQLTable {
  columns: SQLColumn[];
  /** Zero-based column indices in composite primary key order. */
  primaryKey?: number[];
  primaryKeyLabelWidth?: number /* int */;
}

export interface SQLColumn {
  name: Text;
  type: Text;
  constraint: string[];
  reference: string;
}

export interface Text {
  /** Top-left corner of an endpoint label during a board transition. */
  motionTopLeft?: { x: number; y: number };
  label: string;
  fontSize: number /* int */;
  fontFamily: string;
  language: string;
  color: string;
  codeFontColor?: boolean;
  italic: boolean;
  bold: boolean;
  underline: boolean;
  underlineProgress?: number;
  markdownStrike?: { from: string; progress: number; plainRanges?: [number, number][] };
  labelWidth: number /* int */;
  labelHeight: number /* int */;
  labelFill?: string;
  labelStroke?: string;
  labelStrokeWidth?: number;
  labelBorderRadius?: number;
  labelOpacity?: number;
}

export type SequenceNumberStyle = "paired" | "inline" | "filled" | "tinted";

export interface Connection extends Text {
  /** Indexed D2 selector within the board. Use this for edits, id for rendering. Absent on generated connections. */
  sourceID?: string;
  /** Label with layout-only line breaks. The original text remains in label. */
  wrappedLabel?: string;
  /** Ordinal of a numbered sequence message, starting at 1. */
  sequenceNumber?: number;
  /** Display ordinal in or after a numbered branch, such as "2b". Defaults to sequenceNumber. */
  sequenceNumberText?: string;
  /** Numbering style for this message. Older diagrams without a style use inline numbers. */
  sequenceNumberStyle?: SequenceNumberStyle;
  /** Width of a number badge or separate rich-label ordinal, including its gap, in pixels. */
  sequenceNumberWidth?: number;
  /** Visual side of endpoint captions. A split turn docks each end away from its adjacent wire. */
  sequenceEndpointSide?: "top" | "bottom" | "split";
  /** Distance in pixels from the shared receipt to the start of the painted reply. */
  sequenceReplyInset?: number;
  sequenceLabelOffsetY?: number;
  sequenceRole?: "message" | "lifeline" | "divider";
  /** The message ends in transit. The intended recipient is still addressable. */
  sequenceLost?: boolean;
  motionClip?: MotionClip;
  motionLabel?: Point & { opacity: number };
  /** Keep terminal corners inside short approach segments. */
  motionCorners?: boolean;
  /** Free end of a partially drawn polyline connection. */
  motionTip?: "source" | "destination";
  motionDashOffset?: number;
  id: string;
  classes?: string[];
  /** When true, src is a connection ID on this board. */
  srcIsConnection?: boolean;
  /** When true, dst is a connection ID on this board. */
  dstIsConnection?: boolean;
  src: string;
  srcArrow: Arrowhead;
  srcLabel?: Text;
  dst: string;
  dstArrow: Arrowhead;
  dstLabel?: Text;
  /** Place arrowhead labels on the opposite side of the route to avoid a collision. */
  flipEndpointLabels?: boolean;
  opacity: number /* float64 */;
  strokeDash: number /* float64 */;
  strokeWidth: number /* float64 */;
  stroke: string;
  fill?: string;
  fillOpacity?: number /* float64 */;
  borderRadius?: number /* float64 */;
  labelPosition: string;
  labelPercentage: number /* float64 */;
  link: string;
  prettyLink?: string;
  route: (any /* geo.Point */ | undefined)[];
  isCurve?: boolean;
  animated: boolean;
  tooltip: string;
  icon?: IconURL | null;
  iconShape?: "circle" | "square" | "triangle" | "diamond";
  iconLabel?: string;
  iconFill?: string;
  iconStroke?: string;
  iconFontColor?: string;
  iconBorderRadius?: number;
  iconAnimation?: {
    /** Predecessor in the previous step when parallel connections are renumbered. */
    previousID?: string;
  } & (
    | {
        /** Departures per second. Zero stops departures. An empty object loops one icon at the default speed. */
        rate?: number;
        durationMs?: never;
      }
    | {
        /** One icon repeatedly crosses the connection in this many milliseconds. */
        durationMs: number;
        rate?: never;
      }
  );
  iconPosition?: string;
  /** A mark and note drawn over the connection for this board. */
  annotation?: Annotation;
  /** The previous board's annotation while a sampled frame erases it. */
  leavingAnnotation?: Annotation;
  zIndex: number /* int */;
}

export type AnnotationShape =
  | "circle"
  | "box"
  | "underline"
  | "brace"
  | "cross"
  | "trace"
  | "highlight"
  | "arrow"
  | "lasso";

export interface Annotation {
  /** Markdown. */
  label?: string;
  labelWidth?: number /* int */;
  labelHeight?: number /* int */;
  /** Absent on a board's caption. */
  shape?: AnnotationShape;
  position?: "top-center" | "center-left" | "center-right" | "bottom-center";
  stroke?: string;
  /** Color of the text alone. Absent, the text is written in the pen. */
  fontColor?: string;
  /** IDs of the other shapes a lasso holds. */
  members?: string[];
  /** IDs of the shapes a caption names, in reading order. */
  cues?: string[];
  /** Top center of a caption that an animation has pinned. */
  anchor?: { x: number; y: number };
  /** The visible part of the mark on a sampled frame, as fractions of its length. */
  drawn?: [number, number];
}

export type Arrowhead =
  | "none"
  | "arrow"
  | "unfilled-triangle"
  | "triangle"
  | "diamond"
  | "filled-diamond"
  | "circle"
  | "filled-circle"
  | "cross"
  | "box"
  | "filled-box"
  | "line"
  | "cf-one"
  | "cf-many"
  | "cf-one-required"
  | "cf-many-required";

export interface Graph {
  name: string;
  /**
   * IsFolderOnly indicates a board or scenario itself makes no modifications from its
   * base. Folder only boards do not have a render and are used purely for organizing
   * the board tree.
   */
  isFolderOnly: boolean;
  ast?: any /* d2ast.Map */;
  root?: GraphObject;
  legend?: GraphLegend;
  edges: (Edge | undefined)[];
  objects: (GraphObject | undefined)[];
  layers?: (Graph | undefined)[];
  scenarios?: (Graph | undefined)[];
  steps?: (Graph | undefined)[];
  theme?: any /* d2themes.Theme */;
  /**
   * Object.Level uses the location of a nested graph
   */
  rootLevel?: number /* int */;
  /**
   * Marks a layout input whose surrounding objects or edges were removed for a nested layout.
   */
  isPartialLayout?: boolean;
  /**
   * Data embedded from source configuration variables, including layout options.
   */
  data?: { [key: string]: any };
}

export interface GraphLegend {
  label?: string;
  objects?: (GraphObject | undefined)[];
  edges?: (Edge | undefined)[];
}

export interface ObjectReference {
  key?: any /* d2ast.KeyPath */;
  key_path_index: number /* int */;
  map_key_edge_index: number /* int */;
}

export interface GraphObject {
  id: string;
  id_val: string;
  /** Implicit create or delete endpoint on a v2 sequence timeline. */
  sequenceBoundary?: boolean;
  /** Dock the activation's tooltip and link icons to the left. */
  sequenceAppendixLeft?: boolean;
  /** The Markdown label reflowed to fit its shape or a containing frame. */
  markdownWrapped?: boolean;
  /** Display-only wrapping for a sequence note. */
  wrappedLabel?: string;
  /** This page extends a shared note started on the previous actor. */
  sequenceNoteContinuation?: boolean;
  /** Original path of an imported sequence item before its actor was hoisted. */
  sequencePath?: string[];
  references?: ObjectReference[];
  box?: {
    TopLeft?: { x: number; y: number } | null;
    Width: number;
    Height: number;
  };
  motionOffset?: { x: number; y: number };
  labelPosition?: string;
  labelFill?: Scalar;
  iconPosition?: string;
  contentAspectRatio?: number /* float64 */;
  elkLayerConstraint?: string;
  class?: Class;
  sql_table?: SQLTable;
  attributes: Attributes;
  zIndex?: number /* int */;
}

export interface Edge {
  /** Fraction along the connection at the source or destination of a branch. */
  srcEdgePosition?: number;
  dstEdgePosition?: number;
  /** Member suffixes and source index for a table or class connection used by a branch. */
  memberAddress?: { Src: string; Dst: string; Index: number };
  /** Source address when layout uses a different index or omits a member path. */
  sourceAddress?: { Src: string; Dst: string; Index: number };
  /** Display-only wrapping for a sequence message. */
  wrappedLabel?: string;
  /** Ordinal of a numbered sequence message, starting at 1. */
  sequenceNumber?: number;
  /** Display ordinal in or after a numbered branch, such as "2b". Defaults to sequenceNumber. */
  sequenceNumberText?: string;
  sequenceNumberStyle?: SequenceNumberStyle;
  /** Width of a number badge or separate rich-label ordinal, including its gap, in pixels. */
  sequenceNumberWidth?: number;
  /** Visual side of endpoint captions. A split turn docks each end away from its adjacent wire. */
  sequenceEndpointSide?: "top" | "bottom" | "split";
  /** Distance in pixels from the shared receipt to the start of the painted reply. */
  sequenceReplyInset?: number;
  sequenceLabelOffsetY?: number;
  iconShape?: Scalar;
  iconLabel?: Scalar;
  index: number /* int */;
  srcTableColumnIndex?: number /* int */;
  dstTableColumnIndex?: number /* int */;
  labelPosition?: string;
  labelPercentage?: number /* float64 */;
  isCurve: boolean;
  route?: (any /* geo.Point */ | undefined)[];
  src_arrow: boolean;
  srcArrowhead?: Attributes;
  /**
   * TODO alixander (Mon Sep 12 2022): deprecate SrcArrow and DstArrow and just use SrcArrowhead and DstArrowhead
   */
  dst_arrow: boolean;
  dstArrowhead?: Attributes;
  /** Place arrowhead labels on the opposite side of the route to avoid a collision. */
  flipEndpointLabels?: boolean;
  references?: EdgeReference[];
  attributes?: Attributes;
  zIndex: number /* int */;
}

export interface Attributes {
  /** Ordered circular placement in TALA. Center names one direct child by ID. */
  cycle?: { center?: string; start?: "auto" | "top" | "right" | "bottom" | "left" };
  /** Declared port options including defaults. An automatically placed port retains "auto". */
  port?: { side: PortSide; marker: PortMarker };
  sequence?: {
    numbered?: boolean;
    /** Selected message numbering style. Defaults to paired and is omitted when disabled. */
    numberStyle?: SequenceNumberStyle;
    mirrored?: boolean;
    branched?: boolean;
  };
  sequenceOrder?: number[];
  sequenceDeclarationIndex?: number;
  label: Scalar;
  labelDimensions: TextDimensions;
  style: Style;
  icon?: IconURL;
  iconStyle?: Style;
  imageFit?: ImageFit;
  imagePosition?: ImagePosition;
  tooltip?: Scalar;
  link?: Scalar;
  annotation?: {
    label: Scalar;
    labelDimensions: TextDimensions;
    shape?: Scalar;
    position?: Scalar;
    stroke?: Scalar;
    fontColor?: Scalar;
    /** The class or glob that gave the shape a lasso. */
    group?: string;
    cues?: string[];
    text?: string;
  };
  width?: Scalar;
  height?: Scalar;
  top?: Scalar;
  left?: Scalar;
  /**
   * TODO consider separate Attributes struct for shape-specific and edge-specific
   * Shapes only
   */
  near_key?: any /* d2ast.KeyPath */;
  language?: string;
  /**
   * TODO: default to ShapeRectangle instead of empty string
   */
  shape: Scalar;
  direction: Scalar;
  constraint: string[];
  /** Placement of this object's children. Omitted layout means auto. */
  layout?: Scalar;
  hierarchy?: { orthogonal: boolean };
  /** Zero-based cell positions and spans keyed by case-folded child ID. */
  gridMap?: Record<
    string,
    { row: number; column: number; rows: number; columns: number }
  >;
  /** A nested grid can specify both track sizing and how it fits its parent cell. */
  gridSizing?: {
    /** Normalized column weights. Zero means fit. A single value applies to all columns. */
    widths?: number[];
    /** Same convention as widths, applied to rows. */
    heights?: number[];
    padding?: number;
    fitWidth?: boolean;
    fitHeight?: boolean;
  };
  gridRows?: Scalar;
  gridColumns?: Scalar;
  gridRowsFirst?: boolean;
  gridGap?: Scalar;
  verticalGap?: Scalar;
  horizontalGap?: Scalar;
  labelPosition?: Scalar;
  iconPosition?: Scalar;
  tooltipPosition?: Scalar;
  /**
   * These names are attached to the rendered elements in SVG
   * so that users can target them however they like outside of D2
   */
  classes?: string[];
}

export interface EdgeReference {
  /** This reference belongs to a variable definition. */
  isVar?: boolean;
  map_key_edge_index: number /* int */;
}

export interface Scalar {
  value: string;
  /** Fractional part retained when a sampled numeric value is rounded. */
  tweenOffset?: number;
  /** True for an interpolated left or top coordinate on a sampled graph. */
  tweenedPin?: boolean;
}

export interface Style {
  opacity?: Scalar;
  stroke?: Scalar;
  fill?: Scalar;
  fillPattern?: Scalar;
  fillPatternColor?: Scalar;
  strokeWidth?: Scalar;
  strokeDash?: Scalar;
  borderRadius?: Scalar;
  shadow?: Scalar;
  "3d"?: Scalar;
  multiple?: Scalar;
  font?: Scalar;
  fontSize?: Scalar;
  fontColor?: Scalar;
  animated?: Scalar;
  bold?: Scalar;
  italic?: Scalar;
  underline?: Scalar;
  filled?: Scalar;
  doubleBorder?: Scalar;
  textTransform?: Scalar;
}

export interface TextDimensions {
  width: number /* int */;
  height: number /* int */;
}
