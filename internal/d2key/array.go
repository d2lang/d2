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

// ArrayItem locates a declaration in an array of keys, or in the block they
// share. Outer is set when that block belongs to another array's item.
// Declarations in the block have one source position for all of the shapes.
type ArrayItem struct {
	Key   *d2ast.Key
	Outer *ArrayItem
}

// Equal reports whether both are the same item, in the same blocks.
func (i *ArrayItem) Equal(i2 *ArrayItem) bool {
	for i != i2 {
		if i == nil || i2 == nil || i.Key != i2.Key {
			return false
		}
		i, i2 = i.Outer, i2.Outer
	}
	return true
}

// Compare orders two source positions as though each item of an array had
// been declared separately, together with its own copy of the block.
func (i *ArrayItem) Compare(r d2ast.Range, i2 *ArrayItem, r2 d2ast.Range) int {
	a, b := i.positions(r), i2.positions(r2)
	for n := range min(len(a), len(b)) {
		if a[n].Before(b[n]) {
			return -1
		}
		if b[n].Before(a[n]) {
			return 1
		}
	}
	return len(a) - len(b)
}

func (i *ArrayItem) positions(r d2ast.Range) []d2ast.Position {
	if i == nil {
		return []d2ast.Position{r.Start}
	}
	return append(i.Outer.positions(i.Key.Key.Path[0].Unbox().GetRange()), r.Start)
}

// Shapes returns the declaration of each shape in an array of keys, in
// written order, or k itself. They share the written value and range.
func Shapes(k *d2ast.Key) []*d2ast.Key {
	if !k.HasKeyArray() {
		return []*d2ast.Key{k}
	}
	shapes := make([]*d2ast.Key, 0, len(k.Key.Array.Nodes))
	for _, item := range endpointItems(k.Key) {
		shape := k.Copy()
		shape.Key, shape.EdgeKey = item, nil
		if k.EdgeKey != nil {
			shape.Key = item.Copy()
			shape.Key.Path = append(shape.Key.Path, k.EdgeKey.Path...)
			shape.Key.Range.End = k.EdgeKey.Range.End
		}
		shapes = append(shapes, shape)
	}
	return shapes
}

// Nodes returns the map's entries with each array of keys replaced by the
// shapes it declares, for readers that work before compilation.
func Nodes(m *d2ast.Map) []d2ast.MapNodeBox {
	var out []d2ast.MapNodeBox
	start := 0
	for i, n := range m.Nodes {
		if n.MapKey == nil || !n.MapKey.HasKeyArray() {
			continue
		}
		out = append(out, m.Nodes[start:i]...)
		start = i + 1
		for _, shape := range Shapes(n.MapKey) {
			out = append(out, d2ast.MapNodeBox{MapKey: shape})
		}
	}
	if start == 0 {
		return m.Nodes
	}
	return append(out, m.Nodes[start:]...)
}

// FieldPath returns the fields a key assigns: the path after a connection
// or an array of shapes, or else the whole key.
func FieldPath(k *d2ast.Key) *d2ast.KeyPath {
	if len(k.Edges) != 0 || k.HasKeyArray() {
		return k.EdgeKey
	}
	return k.Key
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
	if k.HasKeyArray() {
		return nil, fmt.Errorf("look up the shapes in an array one at a time")
	}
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
