package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
)

// The path that an import adds to a near key, or takes from it, must lead to
// the shape that the imported file names.
func TestImportedNearKeyPaths(t *testing.T) {
	t.Parallel()

	const (
		pair   = "x\ny: {near: x}\n"
		boards = "db: {\n  db\n  note: {near: db}\n}\n"
		part   = "grp: {\n  foo\n  bar: {near: grp.foo}\n}\nlayers: {\n  l: {\n    foo\n    bar: {near: foo}\n  }\n}\n"
	)
	for _, tc := range []struct {
		name, lib, source string
		// The shape with the near key and the shape that it names.
		shape, near string
	}{
		{name: "variable", lib: pair, source: "vars: {\n  v: @lib\n}\n...${v}\n", shape: "y", near: "x"},
		{name: "classes", lib: "note: {near: db}\ndb: {shape: cylinder}\n", source: "classes: @lib\ndb.class: db\nnote.class: note\n", shape: "note", near: "db"},
		{name: "layers", lib: boards, source: "layers: @lib\n", shape: "note", near: "db"},
		{name: "spread layers", lib: boards, source: "layers: {...@lib}\n", shape: "note", near: "db"},
		{name: "scenarios", lib: boards, source: "scenarios: @lib\n", shape: "note", near: "db"},
		{name: "steps", lib: boards, source: "steps: @lib\n", shape: "note", near: "db"},
		{name: "shape named steps", lib: pair, source: "a: {\n  steps: @lib\n}\n", shape: "a.steps.y", near: "a.steps.x"},
		{name: "near of the file", lib: "near: db\ndb\n", source: "db\na: @lib\n", shape: "a", near: "db"},
		{name: "part", lib: part, source: "a: @lib.grp\n", shape: "a.bar", near: "a.foo"},
		{name: "spread part", lib: part, source: "a: {...@lib.grp}\n", shape: "a.bar", near: "a.foo"},
		{name: "part at the root", lib: part, source: "...@lib.grp\n", shape: "bar", near: "foo"},
		{name: "layer", lib: part, source: "a: @lib.layers.l\n", shape: "a.bar", near: "a.foo"},
		{name: "quoted keyword", lib: "grp: {\n  \"link\"\n  bar: {near: 'grp.\"link\"'}\n}\n", source: "a: @lib.grp\n", shape: "a.bar", near: "a.link"},
		{name: "outside the part", lib: "foo\ngrp: {\n  foo\n  bar: {near: foo}\n}\n", source: "foo\na: {...@lib.grp}\n", shape: "a.bar", near: "foo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := &d2compiler.CompileOptions{FS: fstest.MapFS{"lib.d2": {Data: []byte(tc.lib)}}}
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), opts)
			if err != nil {
				t.Fatal(err)
			}
			for _, boards := range [][]*d2graph.Graph{g.Layers, g.Scenarios, g.Steps} {
				if len(boards) != 0 {
					g = boards[0]
				}
			}
			for _, obj := range g.Objects {
				if obj.AbsID() != tc.shape {
					continue
				}
				if target, ok := obj.NearTarget(); !ok || target.AbsID() != tc.near {
					t.Fatalf("near = %v, want %s", d2graph.Key(obj.NearKey), tc.near)
				}
				if at := obj.NearKey.Range; at.Path != "lib.d2" {
					t.Fatalf("near key is at %v, want its place in lib.d2", at)
				}
				return
			}
			t.Fatalf("missing shape %s", tc.shape)
		})
	}

	// Data that is not the near key of a shape stays as written.
	opts := &d2compiler.CompileOptions{FS: fstest.MapFS{
		"lib.d2": {Data: []byte("vars: {\n  near: b\n}\nb\ntop-left\nc: {\n  label: C\n  label.near: top-left\n}\n")},
	}}
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader("a: {\n  ...@lib\n  d: ${near}\n}\n"), opts)
	if err != nil {
		t.Fatal(err)
	}
	d, ok := g.Root.HasChild([]string{"a", "d"})
	if !ok || d.Label.Value != "b" {
		t.Fatalf("a.d = %+v, want the label b", d)
	}
}
