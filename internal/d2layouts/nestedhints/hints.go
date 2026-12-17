// Package nestedhints carries read-only layout hints from d2's layout
// pipeline to core layout engines that support them. Engines that ignore the
// context values behave unchanged.
package nestedhints

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
)

// EndpointAnchor identifies the placeholder host in the parent graph and, when
// the original endpoint is an already-laid-out child inside an extracted nested
// diagram, its child AbsID and bounding box relative to the host's top-left.
type EndpointAnchor struct {
	HostAbsID  string
	ChildAbsID string
	RelBox     *geo.Box
}

// ProxyEdge describes an extracted cross-diagram edge projected onto its
// visible placeholder hosts in the parent graph.
type ProxyEdge struct {
	Src         EndpointAnchor
	Dst         EndpointAnchor
	SrcArrow    bool
	DstArrow    bool
	Label       string
	LabelWidth  int
	LabelHeight int
	IsInvisible bool
}

// LayoutHints describes extracted nested diagram hosts and cross-diagram edges
// for a single parent graph invocation.
type LayoutHints struct {
	Graph      *d2graph.Graph
	RigidHosts map[string]struct{}
	Edges      []ProxyEdge
	// OnlyDetachedNears means the entire board is present apart from isolated
	// constant-near decorations. D2 places them outside the final body bounds.
	OnlyDetachedNears bool
}

type contextKey struct{}

// WithLayoutHints attaches hints for hints.Graph to ctx.
func WithLayoutHints(ctx context.Context, hints *LayoutHints) context.Context {
	if hints == nil || hints.Graph == nil {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, hints)
}

// LayoutHintsFromContext returns the hints attached to ctx when they belong to
// graph g, preventing hints from leaking into recursive nested layout calls.
func LayoutHintsFromContext(ctx context.Context, g *d2graph.Graph) *LayoutHints {
	if ctx == nil || g == nil {
		return nil
	}
	hints, _ := ctx.Value(contextKey{}).(*LayoutHints)
	if hints == nil || hints.Graph != g {
		return nil
	}
	return hints
}

type changedDrawingKey struct{}

// WithChangedDrawing marks ctx for a layout that d2 draws otherwise than the
// board it lays out: d2 puts back a board that d2ports projected and routes
// its wires after the layout; it lays a board out with room for the arrowhead
// labels of all the boards that reuse the layout, which no one board draws; it
// draws the boards of an animation in one frame; or it draws the layout on
// another board too, under other notes, marks, captions, label backgrounds,
// arrowhead-label outlines or 3D or multiple shapes. An engine that compares
// the sizes of its drawings cannot tell from such a layout which one d2 draws
// smaller.
func WithChangedDrawing(ctx context.Context) context.Context {
	return context.WithValue(ctx, changedDrawingKey{}, true)
}

// ChangesDrawing reports whether ctx is marked by WithChangedDrawing.
func ChangesDrawing(ctx context.Context) bool {
	changed, _ := ctx.Value(changedDrawingKey{}).(bool)
	return changed
}

// BoardNote carries a value from the layout of a board to the boards that
// follow it. The engine may set Value as it lays the board out (NoteOf), and
// d2lib passes it on with the board (WithPreviousBoard).
type BoardNote struct{ Value any }

type boardNoteKey struct{}

// WithBoardNote marks ctx for the layout of a board whose engine may leave
// note to the boards that follow it.
func WithBoardNote(ctx context.Context, note *BoardNote) context.Context {
	return context.WithValue(ctx, boardNoteKey{}, note)
}

// NoteOf returns the note that ctx is marked with by WithBoardNote, or nil.
func NoteOf(ctx context.Context) *BoardNote {
	note, _ := ctx.Value(boardNoteKey{}).(*BoardNote)
	return note
}

type previousBoard struct {
	graph *d2graph.Graph
	note  any
}

type previousBoardKey struct{}

// WithPreviousBoard marks ctx for the layout or continuation of a board that
// the engine's continuation (d2lib.CompileOptions.LayoutContinuations) may
// move to follow previous: a step follows the board before it, a scenario its
// parent. note is what the layout drawn on previous left for the boards that
// follow it (WithBoardNote), or nil for the continuation of a board that
// draws the layout of previous again and so follows previous as drawn.
func WithPreviousBoard(ctx context.Context, previous *d2graph.Graph, note any) context.Context {
	return context.WithValue(ctx, previousBoardKey{}, previousBoard{previous, note})
}

// PreviousBoard returns the board, and its note, that ctx is marked with by
// WithPreviousBoard, or nil.
func PreviousBoard(ctx context.Context) (previous *d2graph.Graph, note any) {
	p, _ := ctx.Value(previousBoardKey{}).(previousBoard)
	return p.graph, p.note
}
