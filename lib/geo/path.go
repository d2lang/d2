package geo

// PathCommandKind identifies one of the renderer-neutral path operations.
// Horizontal and vertical SVG commands are normalized to PathCommandLine so
// consumers only need to handle absolute move, line, cubic, and close
// operations.
type PathCommandKind uint8

const (
	PathCommandMove PathCommandKind = iota
	PathCommandLine
	PathCommandCubic
	PathCommandClose
)

// PathCommand contains absolute path geometry. End is used by move, line, and
// cubic commands. Control1 and Control2 are additionally used by cubic commands.
type PathCommand struct {
	Kind     PathCommandKind
	Control1 Point
	Control2 Point
	End      Point
}
