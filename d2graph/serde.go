package d2graph

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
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
