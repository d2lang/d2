//go:build tinygo && wasm

package routing

// TinyGo finds the header of an object by scanning forward from each
// interior pointer. A grid has many pointers into the same slab (nodes,
// points, edges and adjacency lists). Keep the scan short even on large
// grids. The pool still retains the same maximum number of intersections.
const ovgSlabSize = 16
