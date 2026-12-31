package d2oracle_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2oracle"
)

func TestIsLabelKeyID(t *testing.T) {
	t.Parallel()

	assert.Equal(t, true, d2oracle.IsLabelKeyID("x", "x"))
	assert.Equal(t, true, d2oracle.IsLabelKeyID("y.x", "x"))
	assert.Equal(t, true, d2oracle.IsLabelKeyID(`x."y.x"`, "y.x"))

	assert.Equal(t, false, d2oracle.IsLabelKeyID("x", "y"))
	assert.Equal(t, false, d2oracle.IsLabelKeyID("x->y", "y"))
}

func TestGetID(t *testing.T) {
	t.Parallel()

	assert.Equal(t, `"y (z)"`, d2oracle.GetID(`y (z)`))
}

func TestGetObjOrder(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("", strings.NewReader("a: {b}\nc\nlayers.Test: {x: {y}; z}"), nil)
	require.NoError(t, err)
	order, err := d2oracle.GetObjOrder(g, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "c", "a.b"}, order)
	order, err = d2oracle.GetObjOrder(g, []string{"Test"})
	require.NoError(t, err)
	assert.Equal(t, []string{"x", "z", "x.y"}, order)
	_, err = d2oracle.GetObjOrder(g, []string{"missing"})
	assert.Error(t, err)
}
