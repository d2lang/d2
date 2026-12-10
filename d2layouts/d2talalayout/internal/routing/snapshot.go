package routing

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

type pointerSnapshot[T any] struct {
	pointer *T
	value   T
}

func snapshotPointer[T any](pointer *T) pointerSnapshot[T] {
	if pointer == nil {
		return pointerSnapshot[T]{}
	}
	return pointerSnapshot[T]{pointer: pointer, value: *pointer}
}

func (snapshot pointerSnapshot[T]) restore() *T {
	if snapshot.pointer == nil {
		return nil
	}
	*snapshot.pointer = snapshot.value
	return snapshot.pointer
}

type exactSliceSnapshot[S ~[]V, V any] struct {
	original S
	backing  []V
}

func (snapshot exactSliceSnapshot[S, V]) restore() S {
	if snapshot.original == nil {
		return nil
	}
	copy(snapshot.original[:cap(snapshot.original)], snapshot.backing)
	return snapshot.original
}

type edgeSnapshot struct {
	value layoutgraph.Edge

	d2ID                 pointerSnapshot[string]
	pointValues          []pointerSnapshot[geo.Point]
	label                pointerSnapshot[layoutgraph.Label]
	sourceArrowheadLabel pointerSnapshot[layoutgraph.Label]
	targetArrowheadLabel pointerSnapshot[layoutgraph.Label]
	fromTableColumnIndex pointerSnapshot[int]
	toTableColumnIndex   pointerSnapshot[int]
}

func (snapshot edgeSnapshot) restore(edge *layoutgraph.Edge) {
	snapshot.d2ID.restore()
	snapshot.label.restore()
	snapshot.sourceArrowheadLabel.restore()
	snapshot.targetArrowheadLabel.restore()
	snapshot.fromTableColumnIndex.restore()
	snapshot.toTableColumnIndex.restore()
	// The saved edge already holds the original slice header. Each point
	// snapshot holds both its pointer and its value, including spare capacity.
	points := snapshot.value.Points
	backing := points[:cap(points)]
	for i, point := range snapshot.pointValues {
		backing[i] = point.restore()
	}

	*edge = snapshot.value
	edge.D2ID = snapshot.d2ID.pointer
	edge.Label = snapshot.label.pointer
	edge.SourceArrowheadLabel = snapshot.sourceArrowheadLabel.pointer
	edge.TargetArrowheadLabel = snapshot.targetArrowheadLabel.pointer
	edge.FromTableColumnIndex = snapshot.fromTableColumnIndex.pointer
	edge.ToTableColumnIndex = snapshot.toTableColumnIndex.pointer
}
