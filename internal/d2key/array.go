package d2key

import (
	"fmt"
	"iter"

	"github.com/d2lang/d2/d2ast"
)

// Filter comments once, even for a destination list reused by many sources.
func endpointItems(kp *d2ast.KeyPath) []*d2ast.KeyPath {
	if kp == nil { // incomplete connection in a partial editor tree
		return nil
	}
	if kp.Array == nil {
		return []*d2ast.KeyPath{kp}
	}
	var items []*d2ast.KeyPath
	for _, n := range kp.Array.Nodes {
		if n.KeyPath != nil {
			items = append(items, n.KeyPath)
		}
	}
	return items
}

// EdgePairs yields the written segment and each concrete connection it
// denotes, in source-major order. Expand adjacent pairs independently so
// a -> [b; c] -> d produces four edges. Callers can stop at their limit
// without allocating the product.
func EdgePairs(k *d2ast.Key) iter.Seq2[*d2ast.Edge, *d2ast.Edge] {
	return func(yield func(*d2ast.Edge, *d2ast.Edge) bool) {
		for _, segment := range k.Edges {
			if !segment.HasEndpointArray() {
				if !yield(segment, segment) {
					return
				}
				continue
			}
			src, dst := endpointItems(segment.Src), endpointItems(segment.Dst)
			for _, from := range src {
				for _, to := range dst {
					pair := *segment
					pair.Src, pair.Dst = from, to
					if !yield(segment, &pair) {
						return
					}
				}
			}
		}
	}
}

// QueryKey gives lookup tools one edge per ID. They operate on parsed
// keys without a compiler, so enforce a bound here as well.
func QueryKey(k *d2ast.Key, limit int64) (*d2ast.Key, error) {
	if !k.HasEndpointArray() {
		return k, nil
	}
	flat := k.Copy()
	flat.Edges = nil
	remaining := limit
	for segment, pair := range EdgePairs(k) {
		if segment.HasEndpointArray() {
			if remaining == 0 {
				return nil, fmt.Errorf("connection array expansion exceeds limit of %d endpoint pairs", limit)
			}
			remaining--
		}
		flat.Edges = append(flat.Edges, pair)
	}
	return flat, nil
}
