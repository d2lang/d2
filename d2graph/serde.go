package d2graph

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/util-go/go2"
)

type SerializedGraph struct {
	Theme     *d2themes.Theme    `json:"theme,omitempty"`
	Root      SerializedObject   `json:"root"`
	Edges     []SerializedEdge   `json:"edges"`
	Objects   []SerializedObject `json:"objects"`
	RootLevel int                `json:"rootLevel"`
	Data      map[string]any     `json:"data,omitempty"`

	IsPartialLayout bool `json:"isPartialLayout,omitempty"`
}

type SerializedObject map[string]any

type SerializedEdge map[string]any

func DeserializeGraph(bytes []byte, g *Graph) error {
	var sg *SerializedGraph
	err := json.Unmarshal(bytes, &sg)
	if err != nil {
		return err
	}

	g.Data = sg.Data
	// Older payloads omit the theme and may rely on a configured receiver.
	if sg.Theme != nil {
		g.Theme = sg.Theme
	}
	var root Object
	Convert(sg.Root, &root)
	g.Root = &root
	root.Graph = g
	g.IsPartialLayout = sg.IsPartialLayout
	g.RootLevel = sg.RootLevel

	idToObj := make(map[string]*Object)
	idToObj[""] = g.Root
	var objects []*Object
	for _, so := range sg.Objects {
		var o Object
		if err := Convert(so, &o); err != nil {
			return err
		}
		o.Graph = g
		objects = append(objects, &o)
		idToObj[so["AbsID"].(string)] = &o
	}

	for _, so := range append(sg.Objects, sg.Root) {
		if id, ok := so["sequenceFrame"].(string); ok {
			objID, _ := so["AbsID"].(string)
			obj := idToObj[objID]
			if i := obj.SequenceDeclarationIndex; i >= 0 && i < len(obj.References) {
				obj.References[i].ScopeObj = idToObj[id]
			}
		}
		if size, ok := so["layoutFontSize"].(string); ok {
			id, _ := so["AbsID"].(string)
			if obj := idToObj[id]; obj != nil && obj.Style.FontSize != nil && obj.Style.FontSize.Value == size {
				obj.MarkLayoutFontSize()
			}
		}
		if so["ChildrenArray"] != nil {
			children := make(map[string]*Object)
			var childrenArray []*Object

			for _, id := range so["ChildrenArray"].([]any) {
				o := idToObj[id.(string)]
				childrenArray = append(childrenArray, o)
				key := o.ID
				if o.SequencePath != nil {
					key = o.AbsID()
				}
				children[strings.ToLower(key)] = o

				o.Parent = idToObj[so["AbsID"].(string)]
			}

			idToObj[so["AbsID"].(string)].Children = children
			idToObj[so["AbsID"].(string)].ChildrenArray = childrenArray
		}
	}

	g.edgeEndpoints = nil
	var edges []*Edge
	var branches []int
	for _, se := range sg.Edges {
		var e Edge
		if err := Convert(se, &e); err != nil {
			return err
		}

		if id, ok := se["sequenceKey"].(string); ok {
			key, err := d2parser.ParseMapKey(id)
			if err != nil || len(key.Edges) != 1 || key.EdgeIndex == nil || key.EdgeIndex.Int == nil {
				return fmt.Errorf("invalid sequence message address %q", id)
			}
			if legacy, _ := se["legacySequence"].(bool); legacy {
				e.LegacySequenceKey = key
			} else {
				e.SequenceKey = key
			}
		}
		if id, ok := se["sequenceFrame"].(string); ok {
			if i := e.SequenceDeclarationIndex; i >= 0 && i < len(e.References) {
				e.References[i].ScopeObj = idToObj[id]
			}
		}
		if se["Src"] != nil {
			id, ok := se["Src"].(string)
			if !ok || se["SrcEdge"] != nil {
				return fmt.Errorf("invalid source endpoint on edge %d", len(edges))
			}
			e.Src = idToObj[id]
		}
		if se["Dst"] != nil {
			id, ok := se["Dst"].(string)
			if !ok || se["DstEdge"] != nil {
				return fmt.Errorf("invalid destination endpoint on edge %d", len(edges))
			}
			e.Dst = idToObj[id]
		}
		if se["SrcEdge"] != nil || se["DstEdge"] != nil {
			if se["sequenceKey"] != nil || se["sequenceFrame"] != nil {
				return fmt.Errorf("sequence edge %d cannot reference a connection", len(edges))
			}
			branches = append(branches, len(edges))
		}
		edges = append(edges, &e)
	}

	// Source order can put a branch before either referenced wire. Bind
	// by the full scoped ID only after both endpoints of every host exist.
	if len(branches) > 0 {
		hosts := make(map[string]*Edge)
		for i, e := range edges {
			if sg.Edges[i]["SrcEdge"] != nil || sg.Edges[i]["DstEdge"] != nil {
				continue
			}
			if e.Src != nil && e.Dst != nil && e.SequenceKey == nil && e.Src.OuterSequenceDiagram() == nil && e.Dst.OuterSequenceDiagram() == nil {
				id := e.AbsID()
				if _, duplicate := hosts[id]; duplicate {
					hosts[id] = nil
				} else {
					hosts[id] = e
				}
			}
		}
		for _, i := range branches {
			e, se := edges[i], sg.Edges[i]
			for _, key := range []string{"SrcEdge", "DstEdge"} {
				if se[key] == nil {
					continue
				}
				id, ok := se[key].(string)
				if !ok || hosts[id] == nil {
					return fmt.Errorf("invalid or ambiguous %s reference %q", key, id)
				}
				if key == "SrcEdge" {
					e.SrcEdge, e.Src = hosts[id], g.edgeEndpoint(hosts[id])
				} else {
					e.DstEdge, e.Dst = hosts[id], g.edgeEndpoint(hosts[id])
				}
			}
			if e.Src == nil || e.Dst == nil || e.SrcEdge == e.DstEdge ||
				e.Src.OuterSequenceDiagram() != nil || e.Dst.OuterSequenceDiagram() != nil ||
				e.SrcEdgePosition < 0 || e.SrcEdgePosition > 1 ||
				e.DstEdgePosition < 0 || e.DstEdgePosition > 1 {
				return fmt.Errorf("invalid endpoints of branch %d", i)
			}
		}
	}
	g.Objects = objects
	g.Edges = edges

	return nil
}

func SerializeGraph(g *Graph) ([]byte, error) {
	sg := SerializedGraph{}

	root, err := toSerializedObject(g.Root)
	if err != nil {
		return nil, err
	}
	sg.Root = root
	sg.IsPartialLayout = g.IsPartialLayout
	sg.RootLevel = g.RootLevel
	sg.Data = g.Data
	sg.Theme = g.Theme

	var sobjects []SerializedObject
	for _, o := range g.Objects {
		so, err := toSerializedObject(o)
		if err != nil {
			return nil, err
		}
		sobjects = append(sobjects, so)
	}
	sg.Objects = sobjects

	var sedges []SerializedEdge
	for _, e := range g.Edges {
		se, err := ToSerializedEdge(e)
		if err != nil {
			return nil, err
		}
		sedges = append(sedges, se)
	}
	sg.Edges = sedges

	return json.Marshal(sg)
}

func toSerializedObject(o *Object) (SerializedObject, error) {
	var so SerializedObject
	if err := Convert(o, &so); err != nil {
		return nil, err
	}

	so["AbsID"] = o.AbsID()
	if o.OuterSequenceDiagram().IsSequenceDiagramV2() {
		if i := o.SequenceDeclarationIndex; i >= 0 && i < len(o.References) {
			if frame := containingFrame(o.References[i].ScopeObj); frame != nil {
				so["sequenceFrame"] = frame.AbsID()
			}
		}
	}
	if o.HasLayoutFontSize() {
		so["layoutFontSize"] = o.Style.FontSize.Value
	}

	if len(o.ChildrenArray) > 0 {
		var children []string
		for _, c := range o.ChildrenArray {
			children = append(children, c.AbsID())
		}
		so["ChildrenArray"] = children
	}

	return so, nil
}

func ToSerializedEdge(e *Edge) (SerializedEdge, error) {
	var se SerializedEdge
	if err := Convert(e, &se); err != nil {
		return nil, err
	}

	if e.SequenceKey != nil {
		se["sequenceKey"] = e.AbsID()
	} else if e.LegacySequenceKey != nil {
		se["sequenceKey"] = d2format.Format(e.LegacySequenceKey)
		se["legacySequence"] = true
	}
	if e.Src.OuterSequenceDiagram().IsSequenceDiagramV2() {
		if i := e.SequenceDeclarationIndex; i >= 0 && i < len(e.References) {
			if frame := containingFrame(e.References[i].ScopeObj); frame != nil {
				se["sequenceFrame"] = frame.AbsID()
			}
		}
	}
	if e.SrcEdge != nil {
		se["SrcEdge"] = e.SrcEdge.AbsID()
	} else if e.Src != nil {
		se["Src"] = go2.Pointer(e.Src.AbsID())
	}
	if e.DstEdge != nil {
		se["DstEdge"] = e.DstEdge.AbsID()
	} else if e.Dst != nil {
		se["Dst"] = go2.Pointer(e.Dst.AbsID())
	}

	return se, nil
}

func Convert[T, Q any](from T, to *Q) error {
	b, err := json.Marshal(from)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, to); err != nil {
		return err
	}
	return nil
}

// CompareSerializedGraph compares the portions of two graphs preserved by
// SerializeGraph and DeserializeGraph.
//
// Deprecated: CompareSerializedGraph is an incomplete, test-only assertion and
// will be removed after one compatibility release. Tests should serialize,
// deserialize, and compare the specific graph invariants they rely on.
func CompareSerializedGraph(g, other *Graph) error {
	return compareSerializedGraph(g, other)
}

func compareSerializedGraph(g, other *Graph) error {
	if len(g.Objects) != len(other.Objects) {
		return fmt.Errorf("object count differs: g=%d, other=%d", len(g.Objects), len(other.Objects))
	}

	if len(g.Edges) != len(other.Edges) {
		return fmt.Errorf("edge count differs: g=%d, other=%d", len(g.Edges), len(other.Edges))
	}

	if err := compareSerializedObject(g.Root, other.Root); err != nil {
		return fmt.Errorf("root differs: %v", err)
	}

	for i := 0; i < len(g.Objects); i++ {
		if err := compareSerializedObject(g.Objects[i], other.Objects[i]); err != nil {
			return fmt.Errorf(
				"objects differ at %d [g=%s, other=%s]: %v",
				i,
				g.Objects[i].ID,
				other.Objects[i].ID,
				err,
			)
		}
	}

	for i := 0; i < len(g.Edges); i++ {
		if err := compareSerializedEdge(g.Edges[i], other.Edges[i]); err != nil {
			return fmt.Errorf(
				"edges differ at %d [g=%s, other=%s]: %v",
				i,
				g.Edges[i].AbsID(),
				other.Edges[i].AbsID(),
				err,
			)
		}
	}

	return nil
}

// CompareSerializedObject compares the portions of two objects preserved by
// SerializeGraph and DeserializeGraph.
//
// Deprecated: CompareSerializedObject is an incomplete, test-only assertion
// and will be removed after one compatibility release. Tests should compare the
// specific object invariants they rely on.
func CompareSerializedObject(obj, other *Object) error {
	return compareSerializedObject(obj, other)
}

func compareSerializedObject(obj, other *Object) error {
	if obj != nil && other == nil {
		return fmt.Errorf("other is nil")
	} else if obj == nil && other != nil {
		return fmt.Errorf("obj is nil")
	} else if obj == nil {
		// both are nil
		return nil
	}

	if obj.ID != other.ID {
		return fmt.Errorf("ids differ: obj=%s, other=%s", obj.ID, other.ID)
	}

	if obj.AbsID() != other.AbsID() {
		return fmt.Errorf("absolute ids differ: obj=%s, other=%s", obj.AbsID(), other.AbsID())
	}

	if obj.Box != nil && other.Box == nil {
		return fmt.Errorf("other should have a box")
	} else if obj.Box == nil && other.Box != nil {
		return fmt.Errorf("other should not have a box")
	} else if obj.Box != nil {
		if obj.Width != other.Width {
			return fmt.Errorf("widths differ: obj=%f, other=%f", obj.Width, other.Width)
		}

		if obj.Height != other.Height {
			return fmt.Errorf("heights differ: obj=%f, other=%f", obj.Height, other.Height)
		}
	}

	if obj.Parent != nil && other.Parent == nil {
		return fmt.Errorf("other should have a parent")
	} else if obj.Parent == nil && other.Parent != nil {
		return fmt.Errorf("other should not have a parent")
	} else if obj.Parent != nil && obj.Parent.ID != other.Parent.ID {
		return fmt.Errorf("parent differs: obj=%s, other=%s", obj.Parent.ID, other.Parent.ID)
	}

	if len(obj.Children) != len(other.Children) {
		return fmt.Errorf("children count differs: obj=%d, other=%d", len(obj.Children), len(other.Children))
	}

	for childID, objChild := range obj.Children {
		if otherChild, exists := other.Children[childID]; exists {
			if err := compareSerializedObject(objChild, otherChild); err != nil {
				return fmt.Errorf("children differ at key %s: %v", childID, err)
			}
		} else {
			return fmt.Errorf("child %s does not exist in other", childID)
		}
	}

	if len(obj.ChildrenArray) != len(other.ChildrenArray) {
		return fmt.Errorf("childrenArray count differs: obj=%d, other=%d", len(obj.ChildrenArray), len(other.ChildrenArray))
	}

	for i := 0; i < len(obj.ChildrenArray); i++ {
		if err := compareSerializedObject(obj.ChildrenArray[i], other.ChildrenArray[i]); err != nil {
			return fmt.Errorf("childrenArray differs at %d: %v", i, err)
		}
	}

	if d2target.IsShape(obj.Shape.Value) != d2target.IsShape(other.Shape.Value) {
		return fmt.Errorf(
			"shapes differ: obj=%s, other=%s",
			obj.Shape.Value,
			other.Shape.Value,
		)
	}

	if obj.Icon == nil && other.Icon != nil {
		return fmt.Errorf("other does not have an icon")
	} else if obj.Icon != nil && other.Icon == nil {
		return fmt.Errorf("obj does not have an icon")
	}

	if obj.Direction.Value != other.Direction.Value {
		return fmt.Errorf(
			"directions differ: obj=%s, other=%s",
			obj.Direction.Value,
			other.Direction.Value,
		)
	}

	if obj.Label.Value != other.Label.Value {
		return fmt.Errorf(
			"labels differ: obj=%s, other=%s",
			obj.Label.Value,
			other.Label.Value,
		)
	}

	if obj.NearKey != nil {
		if other.NearKey == nil {
			return fmt.Errorf("other does not have near")
		}
		objKey := strings.Join(Key(obj.NearKey), ".")
		deserKey := strings.Join(Key(other.NearKey), ".")
		if objKey != deserKey {
			return fmt.Errorf(
				"near differs: obj=%s, other=%s",
				objKey,
				deserKey,
			)
		}
	} else if other.NearKey != nil {
		return fmt.Errorf("other should not have near")
	}

	if obj.LabelDimensions.Width != other.LabelDimensions.Width {
		return fmt.Errorf(
			"label width differs: obj=%d, other=%d",
			obj.LabelDimensions.Width,
			other.LabelDimensions.Width,
		)
	}

	if obj.LabelDimensions.Height != other.LabelDimensions.Height {
		return fmt.Errorf(
			"label height differs: obj=%d, other=%d",
			obj.LabelDimensions.Height,
			other.LabelDimensions.Height,
		)
	}

	if obj.SQLTable == nil && other.SQLTable != nil {
		return fmt.Errorf("other is not a sql table")
	} else if obj.SQLTable != nil && other.SQLTable == nil {
		return fmt.Errorf("obj is not a sql table")
	}

	if obj.SQLTable != nil {
		if len(obj.SQLTable.Columns) != len(other.SQLTable.Columns) {
			return fmt.Errorf(
				"table columns count differ: obj=%d, other=%d",
				len(obj.SQLTable.Columns),
				len(other.SQLTable.Columns),
			)
		}
	}

	return nil
}

// CompareSerializedEdge compares the portions of two edges preserved by
// SerializeGraph and DeserializeGraph.
//
// Deprecated: CompareSerializedEdge is an incomplete, test-only assertion and
// will be removed after one compatibility release. Tests should compare the
// specific edge invariants they rely on.
func CompareSerializedEdge(edge, other *Edge) error {
	return compareSerializedEdge(edge, other)
}

func compareSerializedEdge(edge, other *Edge) error {
	if edge.AbsID() != other.AbsID() {
		return fmt.Errorf(
			"absolute ids differ: edge=%s, other=%s",
			edge.AbsID(),
			other.AbsID(),
		)
	}

	if edge.Src.AbsID() != other.Src.AbsID() {
		return fmt.Errorf(
			"sources differ: edge=%s, other=%s",
			edge.Src.AbsID(),
			other.Src.AbsID(),
		)
	}

	if edge.Dst.AbsID() != other.Dst.AbsID() {
		return fmt.Errorf(
			"targets differ: edge=%s, other=%s",
			edge.Dst.AbsID(),
			other.Dst.AbsID(),
		)
	}

	if edge.SrcArrow != other.SrcArrow {
		return fmt.Errorf(
			"source arrows differ: edge=%t, other=%t",
			edge.SrcArrow,
			other.SrcArrow,
		)
	}

	if edge.DstArrow != other.DstArrow {
		return fmt.Errorf(
			"target arrows differ: edge=%t, other=%t",
			edge.DstArrow,
			other.DstArrow,
		)
	}

	if edge.Label.Value != other.Label.Value {
		return fmt.Errorf(
			"labels differ: edge=%s, other=%s",
			edge.Label.Value,
			other.Label.Value,
		)
	}

	if edge.LabelDimensions.Width != other.LabelDimensions.Width {
		return fmt.Errorf(
			"label width differs: edge=%d, other=%d",
			edge.LabelDimensions.Width,
			other.LabelDimensions.Width,
		)
	}

	if edge.LabelDimensions.Height != other.LabelDimensions.Height {
		return fmt.Errorf(
			"label height differs: edge=%d, other=%d",
			edge.LabelDimensions.Height,
			other.LabelDimensions.Height,
		)
	}

	if edge.SrcTableColumnIndex != nil && other.SrcTableColumnIndex == nil {
		return fmt.Errorf("other should have src column index")
	} else if other.SrcTableColumnIndex != nil && edge.SrcTableColumnIndex == nil {
		return fmt.Errorf("other should not have src column index")
	} else if other.SrcTableColumnIndex != nil {
		edgeColumn := *edge.SrcTableColumnIndex
		otherColumn := *other.SrcTableColumnIndex
		if edgeColumn != otherColumn {
			return fmt.Errorf("src column differs: edge=%d, other=%d", edgeColumn, otherColumn)
		}
	}

	if edge.DstTableColumnIndex != nil && other.DstTableColumnIndex == nil {
		return fmt.Errorf("other should have dst column index")
	} else if other.DstTableColumnIndex != nil && edge.DstTableColumnIndex == nil {
		return fmt.Errorf("other should not have dst column index")
	} else if other.DstTableColumnIndex != nil {
		edgeColumn := *edge.DstTableColumnIndex
		otherColumn := *other.DstTableColumnIndex
		if edgeColumn != otherColumn {
			return fmt.Errorf("dst column differs: edge=%d, other=%d", edgeColumn, otherColumn)
		}
	}
	return nil
}
