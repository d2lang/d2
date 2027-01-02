// Package channels arranges explicitly hierarchical TALA graphs.
//
// A scope draws one direction of flow. Its plan works in local coordinates
// with flow going down and transforms the finished boxes and paths back
// to the requested direction. A child's change of direction starts a new
// scope. The two drawings meet at ports projected onto the common frame.
//
// Each real node has a cell. A container owns rows of its children's cells.
// Each wire spans the rows between its endpoints, including those inside
// their containers. A link crosses just one gap between consecutive rows.
// A wire passing through a row has a temporary cell there. This gives it
// a place in the order without adding nodes to the caller's graph.
//
// The stages share a work budget. Ranking orients the wires, then ordering
// minimizes inversions at both ends of each gap. Small ambiguous regions
// can try alternate ranks and orders before any physical routing. Fitting
// proceeds from the leaves out. It assigns the port offsets, aligns related
// cells and reserves tracks for turns. Routing converts those tracks into
// clipped paths and checks the painted labels. A crowded caption can request
// another fitting pass with space reserved between two sets of tracks.
// Finally, parallel shafts on the same wire can share a lane when
// the move clears nearby terminals and leaves each caption readable.
//
// The engine owns the input graph and discards it on a declined attempt.
// No tentative positions or routes reach D2 until the adapter commits them.
package channels
