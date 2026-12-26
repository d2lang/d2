package lspserver

type keywordDoc struct {
	group string
	text  string
}

var keywordDocs = map[string]keywordDoc{
	"label":                {"attribute", "Text shown on the shape or connection. Also holds `label.near` to position it."},
	"shape":                {"attribute", "Choose the node's appearance, such as `package`, `person`, `image`, or `sql-table`. The default is `rectangle`. Images accept `shape.src`, `shape.fit`, and `shape.position`. Tables accept `shape.primary-key`. A sequence `edge-group` accepts `shape.branched` and `shape.numbered`. Use `shape: port` on a child to name a connection point such as `orders.submit`. Configure it with `shape.side` and `shape.icon`. For D2 1.0, replace `shape: hierarchy` with `layout: hierarchical` and `shape: sequence-diagram` with `layout: sequence`. The legacy `sequence_diagram` uses different rules."},
	"icon":                 {"attribute", "URL or local path of an image on a shape or connection. Use `icon.near` to position it. On a connection, `icon.shape` accepts `circle`, `square`, `triangle`, or `diamond`. Use `icon.style.animated` to send icons along its route."},
	"style":                {"attribute", "Holds style keywords such as `fill`, `stroke`, `opacity` and `font-size`."},
	"class":                {"attribute", "Name of a class from `classes` to apply, or an array of names."},
	"classes":              {"board", "Map of reusable sets of attributes. Apply one with `class`."},
	"vars":                 {"board", "Map of variables. Use one with `${name}`. Also holds `d2-config`."},
	"link":                 {"attribute", "URL, relative file path, or board path to open when clicked. Use `_.steps.name` for a sibling step, `steps.name` for a child step, and `./name` for an extensionless file."},
	"tooltip":              {"attribute", "Text shown on hover."},
	"annotation":           {"attribute", "A mark and a Markdown note drawn over the shape or connection for this board only. On a board's root it is the caption. Also holds `annotation.shape` (`circle`, `box`, `underline`, `brace`, `cross`, `highlight`, `arrow`, `lasso`, or `trace` on a connection), `annotation.near`, `annotation.style.stroke`, the color of the pen, and `annotation.style.font-color`, the color of the text alone."},
	"near":                 {"attribute", "Position: a constant such as `top-center` on a top-level shape, or another shape's name."},
	"width":                {"attribute", "Width in whole pixels. On a grid cell, use fit to keep its measured width and center it in the cell."},
	"height":               {"attribute", "Height in whole pixels. On a grid cell, use fit to keep its measured height and center it in the cell."},
	"top":                  {"attribute", "Fixed distance from the top in pixels. Supported by the TALA layout engine."},
	"left":                 {"attribute", "Fixed distance from the left in pixels. Supported by the TALA layout engine."},
	"layout":               {"attribute", "Arrange the children of a board or container. Choose `auto` (default), `hierarchical`, `orthogonal`, `grid`, `cycle`, or `sequence`. Use `layout: cycle {center: bus}` to arrange peers around the child named bus. Set options in a block such as `layout: grid {columns: 3}` or with a dotted key such as `layout.columns: 3`. To show actors and messages, explicitly set `layout: sequence`. Use `layout.numbered` for message numbering and `layout.mirrored` to repeat actors at the bottom."},
	"direction":            {"attribute", "Flow of the layout: `up`, `down`, `right` or `left`."},
	"constraint":           {"attribute", "Constraint on an `sql-table` column, such as `primary-key`, `foreign-key` or `unique`."},
	"grid-map":             {"attribute", "Deprecated. For D2 1.0, use `layout: grid {map: | a b |}`. Repeat a name to span a rectangle. Use _ for an empty cell."},
	"grid-rows":            {"attribute", "Deprecated. For D2 1.0, set `layout.rows` with `layout: grid`. The new layout aligns cells even when you specify only rows."},
	"grid-columns":         {"attribute", "Deprecated. For D2 1.0, set `layout.columns` with `layout: grid`. If you set both dimensions and columns came first, add `flow: column`."},
	"grid-gap":             {"attribute", "Spacing in pixels along both axes. On grids, this key is deprecated. Use `layout.gap` with `layout: grid`."},
	"vertical-gap":         {"attribute", "On a sequence message, this sets the spacing to the next event. On grids, this key is deprecated. Use `layout.vertical-gap` with `layout: grid` to space rows."},
	"horizontal-gap":       {"attribute", "Spacing in pixels between columns or sequence actors. On grids, this key is deprecated. Use `layout.horizontal-gap` with `layout: grid`."},
	"source-arrowhead":     {"connection", "Label and shape of the arrowhead at the source end."},
	"target-arrowhead":     {"connection", "Label and shape of the arrowhead at the target end."},
	"elk-layer-constraint": {"attribute", "Asks a custom layout engine to place the shape in the first or last layer. TALA ignores it."},
	"layers":               {"board", "Boards that start empty. Open one with `link: layers.name`."},
	"scenarios":            {"board", "Boards that start as a copy of the board they are declared in."},
	"steps":                {"board", "Boards where each starts as a copy of the previous step."},
	"opacity":              {"style", "Transparency. Number from 0 to 1."},
	"stroke":               {"style", "Line or border color. Use a CSS color name, a quoted hex code, or a gradient."},
	"fill":                 {"style", "Background color: a CSS color name, a quoted hex code, or a gradient."},
	"fill-pattern":         {"style", "Background pattern: `none`, `dots`, `lines`, `grain` or `paper`. Supports `fill-pattern.color` to customize the color of `dots` and `lines`."},
	"stroke-width":         {"style", "Line width. Number from 0 to 15."},
	"stroke-dash":          {"style", "Dash length. Integer from 0 to 10. 0 is solid."},
	"border-radius":        {"style", "Corner rounding. Integer, 0 or greater."},
	"font":                 {"style", "Font family. `mono` for monospace."},
	"font-size":            {"style", "Text size. Integer from 8 to 100."},
	"font-color":           {"style", "Text color. Use a CSS color name, a quoted hex code, or a gradient."},
	"bold":                 {"style", "`true` or `false`."},
	"italic":               {"style", "`true` or `false`."},
	"underline":            {"style", "`true` or `false`."},
	"text-transform":       {"style", "`none`, `uppercase`, `lowercase` or `capitalize`."},
	"shadow":               {"style", "Drop shadow. `true` or `false`. Shapes only."},
	"multiple":             {"style", "Draws the shape as a stack. `true` or `false`. Shapes only."},
	"double-border":        {"style", "`true` or `false`. Rectangles and ovals. `shape: hierarchy` counts as a rectangle."},
	"3d":                   {"style", "`true` or `false`. Rectangles, squares and hexagons. `shape: hierarchy` counts as a rectangle."},
	"animated":             {"style", "`style.animated: true` makes a shape float or animates the dashes on a connection. Use `icon.style.animated: true` to loop one icon, `2/s` to launch two per second, `0/s` to stop launching, or `200ms` to loop one icon every 200 milliseconds."},
	"filled":               {"style", "Fills the arrowhead. `true` or `false`. Arrowheads only."},
}

// Gap options have different meanings in grids and sequences.
var layoutGapDocs = map[string]string{
	"gap":            "Spacing in pixels along both axes, between grid cells or between sequence actors and timeline events.",
	"horizontal-gap": "Spacing in pixels between grid columns or between sequence actors.",
	"vertical-gap":   "Spacing in pixels between grid rows or between timeline events.",
}

var shapeOptionDocs = map[string]keywordDoc{
	"orthogonal":  {"shape option", "Route hierarchy connections at right angles. For D2 1.0, move this setting to `layout: hierarchical {orthogonal: true}`."},
	"side":        {"shape option", "Place a port on its parent's `left`, `right`, `top` or `bottom` side. With `auto` (default), inputs face upstream and outputs face downstream."},
	"icon":        {"shape option", "Draw a port as a `square` (default) or a labeled `tab` across the border. Use `none` to show only the label. An explicitly empty label defaults to `none`."},
	"src":         {"shape option", "Image URL or file path for `shape: image`. Takes precedence over `icon`."},
	"fit":         {"shape option", "How an `image` shape fits its box: `contain` (default), `cover`, `fill`, `none`, or `scale-down`."},
	"position":    {"shape option", "Anchor position for a fitted `image` shape: `center` (default), `top-left`, `top-center`, `top-right`, `center-left`, `center-center`, `center-right`, `bottom-left`, `bottom-center`, or `bottom-right`."},
	"primary-key": {"shape option", "Composite primary key for `shape: sql-table`: an array of at least two column names, such as `[tenant_id; project_id]`, or `[]` to clear an inherited key."},
	"numbered":    {"shape option", "On a branched `edge-group`, `true` starts alternatives at the same step with letters such as `2a` and `2b`. For D2 1.0, move the `numbered` option on `shape: sequence-diagram` to `layout: sequence`. Use `paired` (default), `inline`, `filled`, or `tinted`. `true` selects `paired` and `false` hides numbers."},
	"mirrored":    {"shape option", "Repeat actors at the bottom of `shape: sequence-diagram`. For D2 1.0, use `layout: sequence {mirrored: true}`."},
	"branched":    {"shape option", "Divide a sequence `edge-group` into named branches. `true` or `false`."},
}
