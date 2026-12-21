package lspserver

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/util-go/assert"
)

func TestRenameSQLPrimaryKey(t *testing.T) {
	const uri = "untitled:sql"
	t.Run("nested literal", func(t *testing.T) {
		const source = `group: {
  projects: {
    shape: sql-table {primary-key: [tenant_id, project_id]}
    tenant_id: uuid
    project_id: uuid
  }
}
source -> group.projects.tenant_id`
		c := newTestClient(t)
		c.open(uri, source)
		edits := c.rename(posParams(uri, 3, 6), "tenant_key")[uri]
		assert.Equal(t, 3, len(edits))
		want := strings.ReplaceAll(source, "tenant_id", "tenant_key")
		got := applyEdits(t, source, edits)
		assert.Equal(t, want, got)
		_, _, err := d2compiler.Compile("", strings.NewReader(got), nil)
		assert.Success(t, err)
	})
	t.Run("comma in column", func(t *testing.T) {
		const source = `t: {shape: sql-table {primary-key: [a, b]}; a: int; b: int}`
		c := newTestClient(t)
		c.open(uri, source)
		edits := c.rename(posParams(uri, 0, strings.Index(source, "a: int")), "part,id")[uri]
		got := applyEdits(t, source, edits)
		assert.Equal(t, `t: {shape: sql-table {primary-key: ["part,id", b]}; "part,id": int; b: int}`, got)
		_, _, err := d2compiler.Compile("", strings.NewReader(got), nil)
		assert.Success(t, err)
	})
	t.Run("deprecated sql_table spelling", func(t *testing.T) {
		const source = `projects: {
  shape: sql_table {primary-key: [tenant_id, project_id]}
  tenant_id: uuid
  project_id: uuid
}`
		c := newTestClient(t)
		c.open(uri, source)
		edits := c.rename(posParams(uri, 2, 4), "tenant_key")[uri]
		assert.Equal(t, 2, len(edits))
		want := strings.ReplaceAll(source, "tenant_id", "tenant_key")
		assert.Equal(t, want, applyEdits(t, source, edits))
	})
	t.Run("quoted column and dotted option", func(t *testing.T) {
		const source = `group.projects: {
  shape: sql-table
  "project.id": uuid
  tenant_id: uuid
}
group.projects.shape.primary-key: ["project.id", tenant_id]`
		c := newTestClient(t)
		c.open(uri, source)
		edits := c.rename(posParams(uri, 5, 39), "001")[uri]
		assert.Equal(t, 2, len(edits))
		got := applyEdits(t, source, edits)
		assert.True(t, strings.Contains(got, `primary-key: ["001", tenant_id]`))
		_, _, err := d2compiler.Compile("", strings.NewReader(got), nil)
		assert.Success(t, err)
	})
	for _, test := range []struct{ name, input string }{
		{"class", `classes: {projects: {shape: sql-table {primary-key: [tenant_id, project_id]}}}
x: {class: projects; tenant_¦id: uuid; project_id: uuid}`},
		{"glob", `x: {shape: sql-table; tenant_¦id: uuid; project_id: uuid}
*: {&shape: sql-table; shape.primary-key: [tenant_id, project_id]}`},
		{"variable", `vars: {key: [tenant_id, project_id]}
x: {shape: sql-table {primary-key: ${key}}; tenant_¦id: uuid; project_id: uuid}`},
		{"member substitution", `vars: {member: tenant_id}
x: {shape: sql-table {primary-key: [${member}, project_id]}; tenant_¦id: uuid; project_id: uuid}`},
		{"spread map", `vars: {options: {primary-key: [tenant_id, project_id]}}
x: {shape: sql-table {...${options}}; tenant_¦id: uuid; project_id: uuid}`},
	} {
		t.Run("decline "+test.name, func(t *testing.T) {
			_, _, err := d2compiler.Compile("", strings.NewReader(strings.ReplaceAll(test.input, "¦", "")), nil)
			assert.Success(t, err)
			c := newTestClient(t)
			pos := openAtCursor(t, c, uri, test.input)
			rpcErr := c.requestError("textDocument/rename", renameParams{pos, "tenant_key"})
			assert.Equal(t, -32803, rpcErr.Code)
			assert.True(t, strings.Contains(rpcErr.Message, "composite primary key"))
		})
	}
	t.Run("local override of class key", func(t *testing.T) {
		const source = `classes: {projects: {shape: sql-table {primary-key: [a, b]}}}
x: {class: projects; shape.primary-key: [tenant_id, project_id]; tenant_id: uuid; project_id: uuid}`
		c := newTestClient(t)
		c.open(uri, source)
		edits := c.rename(posParams(uri, 1, 45), "tenant_key")[uri]
		assert.Equal(t, 2, len(edits))
		got := applyEdits(t, source, edits)
		assert.Equal(t, strings.ReplaceAll(source, "tenant_id", "tenant_key"), got)
		_, _, err := d2compiler.Compile("", strings.NewReader(got), nil)
		assert.Success(t, err)
	})
	t.Run("unrelated column", func(t *testing.T) {
		const source = `classes: {projects: {shape: sql-table {primary-key: [tenant_id, project_id]}}}
x: {class: projects; tenant_id: uuid; project_id: uuid; title: text}
y: {shape: sql-table; tenant_id: uuid}`
		c := newTestClient(t)
		c.open(uri, source)
		edits := c.rename(posParams(uri, 2, 22), "tenant_key")[uri]
		assert.Equal(t, 1, len(edits))
		got := applyEdits(t, source, edits)
		assert.True(t, strings.Contains(got, "y: {shape: sql-table; tenant_key: uuid}"))
	})
}
