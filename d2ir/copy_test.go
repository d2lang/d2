package d2ir

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/util-go/assert"
)

func TestCopy(t *testing.T) {
	t.Parallel()

	const scalStr = `Those who claim the dead never return to life haven't ever been around.`
	s := &Scalar{
		Value: d2ast.FlatUnquotedString(scalStr),
	}
	a := &Array{
		Values: []Value{
			&Scalar{
				Value: &d2ast.Boolean{
					Value: true,
				},
			},
		},
	}
	m2 := &Map{
		Fields: []*Field{
			{primary: s},
		},
	}

	const keyStr = `Absence makes the heart grow frantic.`
	f := &Field{
		Name: d2ast.FlatUnquotedString(keyStr),

		primary:   s,
		Composite: a,
	}
	e := &Edge{
		primary: s,
		map_:    m2,
	}
	m := &Map{
		Fields: []*Field{f},
		Edges:  []*Edge{e},
	}

	m = m.Copy(nil).(*Map)
	f.Name = d2ast.FlatUnquotedString(`Many a wife thinks her husband is the world's greatest lover.`)

	assert.Equal(t, m, m.Fields[0].Parent())
	assert.Equal(t, keyStr, m.Fields[0].Name.ScalarString())
	assert.Equal(t, m.Fields[0], m.Fields[0].Primary().Parent())
	assert.Equal(t, m.Fields[0], m.Fields[0].Composite.(*Array).Parent())

	assert.Equal(t,
		m.Fields[0].Composite,
		m.Fields[0].Composite.(*Array).Values[0].(*Scalar).Parent(),
	)

	assert.Equal(t, m, m.Edges[0].Parent())
	assert.Equal(t, m.Edges[0], m.Edges[0].Primary().Parent())
	assert.Equal(t, m.Edges[0], m.Edges[0].Map().Parent())

	assert.Equal(t, m.Edges[0].Map(), m.Edges[0].Map().Fields[0].Parent())
	assert.Equal(t, m.Edges[0].Map().Fields[0], m.Edges[0].Map().Fields[0].Primary().Parent())
}

func TestMarshalJSONUnexportedFields(t *testing.T) {
	t.Parallel()

	f := Field{
		Name:    d2ast.FlatUnquotedString("a"),
		primary: &Scalar{Value: d2ast.FlatUnquotedString("hello")},
		References: []*FieldReference{{
			dueToGlob:     true,
			dueToLazyGlob: true,
		}},
	}
	raw, err := json.Marshal(f)
	assert.Success(t, err)
	for _, key := range []string{`"primary"`, `"due_to_glob":true`, `"due_to_lazy_glob":true`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("Field JSON missing %s: %s", key, raw)
		}
	}

	e := Edge{
		primary: &Scalar{Value: d2ast.FlatUnquotedString("label")},
		map_:    &Map{},
		References: []*EdgeReference{{
			dueToGlob: true,
		}},
	}
	rawEdge, err := json.Marshal(e)
	assert.Success(t, err)
	for _, key := range []string{`"primary"`, `"map"`, `"due_to_glob":true`} {
		if !strings.Contains(string(rawEdge), key) {
			t.Fatalf("Edge JSON missing %s: %s", key, rawEdge)
		}
	}
}
