package d2ir_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/util-go/assert"
	"github.com/d2lang/util-go/mapfs"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2parser"
)

func compileIR(t testing.TB, text string) *d2ir.Map {
	t.Helper()
	ast, err := d2parser.Parse("index.d2", strings.NewReader(text), nil)
	assert.Success(t, err)
	m, _, err := d2ir.Compile(ast, nil)
	assert.Success(t, err)
	return m
}

func TestDoubleGlobSkipsReservedKeywordSubtrees(t *testing.T) {
	t.Parallel()

	t.Run("shape options", func(t *testing.T) {
		t.Parallel()
		m := compileIR(t, `
**.style.border-radius: 8
shape: sequence-diagram {
  mirrored: true
}
tbl: {
  shape: sql-table {
    primary-key: [a; b]
  }
  a: int
  b: int
}
pic: {
  shape: image {
    src: https://example.com/a.png
    fit: cover
  }
}
alice -> bob: hi
`)
		for _, path := range []string{
			"shape.mirrored",
			"tbl.shape.primary-key",
			"pic.shape.src",
			"pic.shape.fit",
		} {
			n, err := m.Query(path)
			assert.Success(t, err)
			f := n.(*d2ir.Field)
			require.Nil(t, f.Map(), "double glob unexpectedly added map to %s", path)
		}
		for _, path := range []string{"alice.style.border-radius", "bob.style.border-radius", "tbl.style.border-radius", "pic.style.border-radius"} {
			n, err := m.Query(path)
			assert.Success(t, err)
			require.NotNil(t, n, "expected %s to be styled", path)
			require.Equal(t, "8", n.(*d2ir.Field).Primary().Value.ScalarString())
		}
	})

	t.Run("other reserved keyword maps", func(t *testing.T) {
		t.Parallel()
		m := compileIR(t, `
**.style.border-radius: 8
a: {
  icon: https://example.com/i.svg {
    near: top-left
  }
  annotation: note {
    shape: circle
    style.stroke: red
  }
  label: hello {
    near: top-center
  }
  tooltip: tip {
    near: top-right
  }
}
`)
		for _, path := range []string{
			"a.icon.near",
			"a.annotation.shape",
			"a.annotation.style.stroke",
			"a.label.near",
			"a.tooltip.near",
		} {
			n, err := m.Query(path)
			assert.Success(t, err)
			require.Nil(t, n.(*d2ir.Field).Map(), "double glob unexpectedly descended into %s", path)
		}
		n, err := m.Query("a.style.border-radius")
		assert.Success(t, err)
		require.Equal(t, "8", n.(*d2ir.Field).Primary().Value.ScalarString())
	})

	t.Run("quoted shape name still matched", func(t *testing.T) {
		t.Parallel()
		m := compileIR(t, `
**.style.border-radius: 8
"shape": {
  mirrored
}
`)
		n, err := m.Query(`"shape".mirrored.style.border-radius`)
		assert.Success(t, err)
		require.NotNil(t, n)
		require.Equal(t, "8", n.(*d2ir.Field).Primary().Value.ScalarString())
	})

	t.Run("triple glob enters board named after reserved keyword", func(t *testing.T) {
		t.Parallel()
		m := compileIR(t, `
***.style.border-radius: 8
layers: {
  style: {
    shape: sequence-diagram {
      mirrored: true
    }
    alice -> bob
  }
}
`)
		mirrored, err := m.Query("layers.style.shape.mirrored")
		assert.Success(t, err)
		require.Nil(t, mirrored.(*d2ir.Field).Map())

		aliceRadius, err := m.Query("layers.style.alice.style.border-radius")
		assert.Success(t, err)
		require.NotNil(t, aliceRadius)
		require.Equal(t, "8", aliceRadius.(*d2ir.Field).Primary().Value.ScalarString())
	})
}

func TestGlobSkipsImageAndCheckpointChildren(t *testing.T) {
	t.Parallel()

	m := compileIR(t, `
img: {
  shape: image
  icon: https://example.com/a.png
}
box: {
  shape: rectangle
}
seq: {
  shape: sequence-diagram
  actor_img: {
    shape: image
    icon: https://example.com/a.png
  }
  cp: {
    shape: sequence-diagram-checkpoint
  }
  actor_img -> actor_img
}
*: { extra }
seq.*: { extra }
*.shape.fit: cover
`)

	n, err := m.Query("img.extra")
	assert.Success(t, err)
	require.Nil(t, n, "glob must not create children under top-level image")

	n, err = m.Query("img.shape.fit")
	assert.Success(t, err)
	require.NotNil(t, n, "glob must still set shape options on image")
	require.Equal(t, "cover", n.(*d2ir.Field).Primary().Value.ScalarString())

	n, err = m.Query("box.extra")
	assert.Success(t, err)
	require.NotNil(t, n)

	n, err = m.Query("seq.cp.extra")
	assert.Success(t, err)
	require.Nil(t, n, "glob must not create children under checkpoint")

	n, err = m.Query("seq.actor_img.extra")
	assert.Success(t, err)
	require.NotNil(t, n, "image actors inside sequence diagrams may have children")
}

func TestImplicitProvenance(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"index.d2": `
vars: {
  tpl: {
    style.3d: true
  }
  flag: true
  d2-legend: {
    leg: {
      style.3d: true
    }
  }
}
*.style.3d: true
explicit_after_glob.style.3d: true
glob_only
var_spread: { ...${tpl} }
scalar_var.style.3d: ${flag}
spread_imp: { ...@mixin }
field_imp: @mixin
inherited_base: {
  style.3d: true
}
scenarios: {
  s1: {
    override_in_s1.style.3d: true
  }
}
`,
		"mixin.d2": `
style.3d: true
nested: {
  style.3d: true
}
`,
	}
	ast, err := d2parser.Parse("index.d2", strings.NewReader(files["index.d2"]), nil)
	assert.Success(t, err)
	fs, err := mapfs.New(files)
	assert.Success(t, err)
	t.Cleanup(func() { fs.Close() })
	m, _, err := d2ir.Compile(ast, &d2ir.CompileOptions{FS: fs})
	assert.Success(t, err)

	field := func(path string) *d2ir.Field {
		t.Helper()
		n, err := m.Query(path)
		assert.Success(t, err)
		require.NotNil(t, n, "missing %s", path)
		return n.(*d2ir.Field)
	}

	// Explicit dotted key after lazy glob stays explicit and points to its own line.
	expAfter := field("explicit_after_glob.style.3d")
	require.False(t, expAfter.PrimaryImplicit())
	require.False(t, expAfter.Implicit())
	key := expAfter.PrimarySourceKey()
	require.NotNil(t, key)
	require.Equal(t, "explicit_after_glob", key.Key.Path[0].Unbox().ScalarString())

	// Glob, var spread, non-board imports, and inherited scenario fields are implicit.
	require.True(t, field("glob_only.style.3d").PrimaryImplicit())
	require.True(t, field("glob_only.style.3d").Implicit())
	require.True(t, field("var_spread.style.3d").PrimaryImplicit())
	require.True(t, field("spread_imp.style.3d").PrimaryImplicit())
	require.True(t, field("field_imp.style.3d").PrimaryImplicit())
	require.True(t, field("scenarios.s1.inherited_base.style.3d").PrimaryImplicit())
	require.True(t, field("scenarios.s1.inherited_base.style.3d").Implicit())

	// Inherited field is still Implicit, but NOT ImplicitNonInherited.
	require.False(t, field("scenarios.s1.inherited_base.style.3d").ImplicitNonInherited())
	require.True(t, field("glob_only.style.3d").ImplicitNonInherited())
	require.True(t, field("var_spread.style.3d").ImplicitNonInherited())

	// Scalar var on an explicit key, d2-legend, nested objects inside imports,
	// base board fields, and scenario overrides remain explicit.
	require.False(t, field("scalar_var.style.3d").PrimaryImplicit())
	require.False(t, field("vars.d2-legend.leg.style.3d").PrimaryImplicit())
	require.False(t, field("spread_imp.nested.style.3d").PrimaryImplicit())
	require.False(t, field("field_imp.nested.style.3d").PrimaryImplicit())
	require.False(t, field("inherited_base.style.3d").PrimaryImplicit())
	require.False(t, field("scenarios.s1.override_in_s1.style.3d").PrimaryImplicit())

	// Sanity check board-root field lookup via d2ast.FlatUnquotedString.
	require.NotNil(t, m.GetField(d2ast.FlatUnquotedString("glob_only")))
}
