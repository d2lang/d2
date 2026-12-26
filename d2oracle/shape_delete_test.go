package d2oracle_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2oracle"
	"github.com/d2lang/d2/d2target"
)

func TestDeleteShape(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		boardPath []string
		source    string
		fs        fstest.MapFS
		key       string
		wantAST   string
		check     func(t *testing.T, g *d2graph.Graph)
	}{
		{
			name:    "nested_shape",
			source:  "a: {\n  shape: circle\n}\n",
			key:     "a.shape",
			wantAST: "a: {}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Shape.Value != d2target.ShapeRectangle {
					t.Fatalf("got %+v, want rectangle", obj)
				}
			},
		},
		{
			name:    "singular_flat_shape",
			source:  "a.shape: circle\n",
			key:     "a.shape",
			wantAST: "a\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Shape.Value != d2target.ShapeRectangle || obj.Label.Value != "a" {
					t.Fatalf("got %+v, want bare rectangle a", obj)
				}
			},
		},
		{
			name:    "flat_shape_with_existing_obj",
			source:  "a\na.shape: cylinder\n",
			key:     "a.shape",
			wantAST: "a\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Shape.Value != d2target.ShapeRectangle {
					t.Fatalf("got %+v, want rectangle", obj)
				}
			},
		},
		{
			name:    "flat_image_block_clears_primary",
			source:  "a.shape: image {\n  src: ./a.png\n  fit: cover\n  position: top-left\n}\n",
			key:     "a.shape",
			wantAST: "a\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Shape.Value != d2target.ShapeRectangle || obj.Label.Value != "a" ||
					obj.Icon != nil || obj.ImageFit != "" || obj.ImagePosition != "" {
					t.Fatalf("unexpected object after deleting image shape: %+v", obj)
				}
			},
		},
		{
			name:    "split_flat_image_options",
			source:  "a.shape: image\na.shape.src: ./a.png\na.shape.fit: cover\n",
			key:     "a.shape",
			wantAST: "a\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Shape.Value != d2target.ShapeRectangle || obj.Icon != nil || obj.ImageFit != "" {
					t.Fatalf("unexpected object: %+v", obj)
				}
			},
		},
		{
			name:    "split_flat_image_options_reversed",
			source:  "a.shape.src: ./a.png\na.shape: image\n",
			key:     "a.shape",
			wantAST: "a\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Shape.Value != d2target.ShapeRectangle || obj.Icon != nil {
					t.Fatalf("unexpected object: %+v", obj)
				}
			},
		},
		{
			name:    "nested_image_options",
			source:  "a: {\n  shape: image\n  shape.src: ./a.png\n  shape.fit: cover\n}\n",
			key:     "a.shape",
			wantAST: "a: {}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Shape.Value != d2target.ShapeRectangle || obj.Icon != nil || obj.ImageFit != "" {
					t.Fatalf("unexpected object: %+v", obj)
				}
			},
		},
		{
			name:    "sql_table_shape_and_primary_key",
			source:  "t: {\n  shape: sql_table {primary-key: [tenant_id; project_id]}\n  tenant_id: uuid\n  project_id: uuid\n}\n",
			key:     "t.shape",
			wantAST: "t: {\n  tenant_id: uuid\n  project_id: uuid\n}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "t")
				if obj == nil || obj.Shape.Value != d2target.ShapeRectangle || obj.SQLTable != nil {
					t.Fatalf("unexpected object: %+v", obj)
				}
			},
		},
		{
			name:    "root_shape",
			source:  "shape: sequence-diagram {numbered: true}\na -> b\n",
			key:     "shape",
			wantAST: "a -> b\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if g.Root.Shape.Value != "" {
					t.Fatalf("expected cleared root shape, got %q", g.Root.Shape.Value)
				}
			},
		},
		{
			name:    "imported_shape",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a.shape: circle\n")}},
			key:     "a.shape",
			wantAST: "...@base\na.shape: null\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Shape.Value != d2target.ShapeRectangle {
					t.Fatalf("got %+v, want rectangle", obj)
				}
			},
		},
		{
			name:      "layer_preserves_bare_object_when_root_has_same_id",
			boardPath: []string{"detail"},
			source:    "a\nlayers: {\n  detail: {\n    a.shape: circle\n  }\n}\n",
			key:       "a.shape",
			wantAST:   "a\n\nlayers: {\n  detail: {\n    a\n  }\n}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, []string{"detail"}, "a")
				if obj == nil || obj.Shape.Value != d2target.ShapeRectangle {
					t.Fatalf("expected bare rectangle a in layer, got %+v", obj)
				}
			},
		},
		{
			name:      "scenario_delete_local_override_clears_inherited_shape",
			boardPath: []string{"alt"},
			source:    "a.shape: cylinder\nscenarios: {\n  alt: {\n    a.shape: circle\n  }\n}\n",
			key:       "a.shape",
			wantAST:   "a.shape: cylinder\n\nscenarios: {\n  alt: {\n    a.shape: null\n  }\n}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if root := d2oracle.GetObj(g, nil, "a"); root == nil || root.Shape.Value != d2target.ShapeCylinder {
					t.Fatalf("root shape changed: %+v", root)
				}
				if alt := d2oracle.GetObj(g, []string{"alt"}, "a"); alt == nil || alt.Shape.Value != d2target.ShapeRectangle {
					t.Fatalf("scenario shape = %+v, want default rectangle", alt)
				}
			},
		},
		{
			name:      "scenario_delete_local_shape_without_inherited_shape_omits_null",
			boardPath: []string{"alt"},
			source:    "a\nscenarios: {\n  alt: {\n    a.shape: circle\n  }\n}\n",
			key:       "a.shape",
			wantAST:   "a\n\nscenarios: {\n  alt: {}\n}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if alt := d2oracle.GetObj(g, []string{"alt"}, "a"); alt == nil || alt.Shape.Value != d2target.ShapeRectangle {
					t.Fatalf("scenario shape = %+v, want default rectangle", alt)
				}
			},
		},
		{
			name:      "scenario_delete_inherited_shape_with_local_option_override",
			boardPath: []string{"alt"},
			source:    "a: {shape: image {src: ./a.png}}\nscenarios: {\n  alt: {\n    a.shape.fit: cover\n  }\n}\n",
			key:       "a.shape",
			wantAST:   "a: {shape: image {src: ./a.png}}\n\nscenarios: {\n  alt: {\n    a.shape: null\n  }\n}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if root := d2oracle.GetObj(g, nil, "a"); root == nil || root.Shape.Value != d2target.ShapeImage {
					t.Fatalf("root shape changed: %+v", root)
				}
				if alt := d2oracle.GetObj(g, []string{"alt"}, "a"); alt == nil || alt.Shape.Value != d2target.ShapeRectangle || alt.Icon != nil || alt.ImageFit != "" {
					t.Fatalf("scenario shape = %+v, want cleared rectangle", alt)
				}
			},
		},
		{
			name:    "imported_image_with_local_option_override",
			source:  "...@base\na.shape.fit: cover\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a: {shape: image {src: ./a.png}}\n")}},
			key:     "a.shape",
			wantAST: "...@base\na.shape: null\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if obj := d2oracle.GetObj(g, nil, "a"); obj == nil || obj.Shape.Value != d2target.ShapeRectangle || obj.Icon != nil || obj.ImageFit != "" {
					t.Fatalf("got %+v, want cleared rectangle", obj)
				}
			},
		},
		{
			name:    "imported_image_without_src_with_local_src",
			source:  "...@base\na.shape.src: ./a.png\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a: {shape: image {fit: cover}}\n")}},
			key:     "a.shape",
			wantAST: "...@base\na.shape: null\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if obj := d2oracle.GetObj(g, nil, "a"); obj == nil || obj.Shape.Value != d2target.ShapeRectangle || obj.Icon != nil || obj.ImageFit != "" {
					t.Fatalf("got %+v, want cleared rectangle", obj)
				}
			},
		},
		{
			name:    "imported_circle_overridden_with_local_image",
			source:  "...@base\na.shape: image {src: ./a.png}\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a.shape: circle\n")}},
			key:     "a.shape",
			wantAST: "...@base\na.shape: null\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if obj := d2oracle.GetObj(g, nil, "a"); obj == nil || obj.Shape.Value != d2target.ShapeRectangle {
					t.Fatalf("got %+v, want cleared rectangle", obj)
				}
			},
		},
		{
			name:      "scenario_delete_inherited_root_shape",
			boardPath: []string{"alt"},
			source:    "shape: sequence-diagram {numbered: true}\na -> b\nscenarios: {\n  alt: {}\n}\n",
			key:       "shape",
			wantAST:   "shape: sequence-diagram {numbered: true}\na -> b\n\nscenarios: {\n  alt: {shape: null}\n}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if g.Root.Shape.Value != d2target.ShapeSequenceDiagramV2 {
					t.Fatalf("root shape changed: %q", g.Root.Shape.Value)
				}
				alt := d2oracle.GetBoardGraph(g, []string{"alt"})
				if alt == nil || alt.Root.Shape.Value != "" {
					t.Fatalf("scenario root shape = %q, want empty", alt.Root.Shape.Value)
				}
			},
		},
		{
			name:    "imported_root_shape",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("shape: sequence-diagram\na -> b\n")}},
			key:     "shape",
			wantAST: "...@base\nshape: null\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if g.Root.Shape.Value != "" {
					t.Fatalf("root shape = %q, want empty", g.Root.Shape.Value)
				}
			},
		},
		{
			name:      "scenario_delete_unset_root_shape_is_noop",
			boardPath: []string{"alt"},
			source:    "a -> b\nscenarios: {\n  alt: {}\n}\n",
			key:       "shape",
			wantAST:   "a -> b\n\nscenarios: {\n  alt: {}\n}\n",
		},
		{
			name:      "layer_edge_object_shape_delete_is_noop",
			boardPath: []string{"detail"},
			source:    "layers: {\n  detail: {\n    a -> b\n  }\n}\n",
			key:       "a.shape",
			wantAST:   "layers: {\n  detail: {\n    a -> b\n  }\n}\n",
		},
		{
			name:      "layer_edge_object_tooltip_delete_is_noop",
			boardPath: []string{"detail"},
			source:    "layers: {\n  detail: {\n    a -> b\n  }\n}\n",
			key:       "a.tooltip",
			wantAST:   "layers: {\n  detail: {\n    a -> b\n  }\n}\n",
		},
		{
			name:      "scenario_delete_inherited_shape_appends_null",
			boardPath: []string{"alt"},
			source:    "a.shape: cylinder\nscenarios: {\n  alt: {}\n}\n",
			key:       "a.shape",
			wantAST:   "a.shape: cylinder\n\nscenarios: {\n  alt: {\n    a.shape: null\n  }\n}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if root := d2oracle.GetObj(g, nil, "a"); root == nil || root.Shape.Value != d2target.ShapeCylinder {
					t.Fatalf("root shape changed: %+v", root)
				}
				if alt := d2oracle.GetObj(g, []string{"alt"}, "a"); alt == nil || alt.Shape.Value != d2target.ShapeRectangle {
					t.Fatalf("scenario shape = %+v, want rectangle", alt)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var opts *d2compiler.CompileOptions
			if tc.fs != nil {
				opts = &d2compiler.CompileOptions{FS: tc.fs}
			}
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), opts)
			if err != nil {
				t.Fatal(err)
			}
			g, err = d2oracle.Delete(g, tc.boardPath, tc.key)
			if err != nil {
				t.Fatalf("Delete(%q): %v", tc.key, err)
			}
			if got := d2format.Format(g.AST); got != tc.wantAST {
				t.Fatalf("AST mismatch:\nwant:\n%s\ngot:\n%s", tc.wantAST, got)
			}
			if tc.check != nil {
				tc.check(t, g)
			}
		})
	}
}

func TestDeleteShapeOptions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		boardPath []string
		source    string
		fs        fstest.MapFS
		key       string
		wantAST   string
		check     func(t *testing.T, g *d2graph.Graph)
	}{
		{
			name: "image_block_fit",
			source: `a: {
  shape: image {
    src: ./a.png
    fit: cover
    position: top-left
  }
}
`,
			key: "a.shape.fit",
			wantAST: `a: {
  shape: image {
    src: ./a.png

    position: top-left
  }
}
`,
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Icon == nil || obj.Icon.Path != "./a.png" || obj.ImageFit != "" || obj.ImagePosition != "top-left" {
					t.Fatalf("unexpected image object: %+v", obj)
				}
			},
		},
		{
			name: "image_block_last_option_prunes_empty_map",
			source: `a: {
  shape: image {
    fit: cover
  }
  icon: ./fallback.png
}
`,
			key: "a.shape.fit",
			wantAST: `a: {
  shape: image
  icon: ./fallback.png
}
`,
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Shape.Value != d2target.ShapeImage || obj.Icon.Path != "./fallback.png" || obj.ImageFit != "" {
					t.Fatalf("unexpected image object: %+v", obj)
				}
			},
		},
		{
			name:    "image_flat_block_last_option_prunes_empty_map",
			source:  "a.shape: image {position: bottom-right}\na.icon: ./fallback.png\n",
			key:     "a.shape.position",
			wantAST: "a.shape: image\na.icon: ./fallback.png\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Shape.Value != d2target.ShapeImage || obj.ImagePosition != "" {
					t.Fatalf("unexpected image object: %+v", obj)
				}
			},
		},
		{
			name:    "image_dotted_src_falls_back_to_icon",
			source:  "a.shape: image\na.shape.src: ./a.png\na.shape.fit: scale-down\na.icon: ./fallback.png\n",
			key:     "a.shape.src",
			wantAST: "a.shape: image\n\na.shape.fit: scale-down\na.icon: ./fallback.png\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Icon == nil || obj.Icon.Path != "./fallback.png" || obj.ImageFit != d2target.ImageScaleDown {
					t.Fatalf("unexpected image object: %+v", obj)
				}
			},
		},
		{
			name: "image_nested_dotted_position",
			source: `a: {
  shape: image
  shape.src: ./a.png
  shape.position: center-right
}
`,
			key: "a.shape.position",
			wantAST: `a: {
  shape: image
  shape.src: ./a.png
}
`,
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Icon.Path != "./a.png" || obj.ImagePosition != "" {
					t.Fatalf("unexpected image object: %+v", obj)
				}
			},
		},
		{
			name: "sql_table_block_primary_key",
			source: `projects: {
  shape: sql_table {
    primary-key: [tenant_id; project_id]
  }
  tenant_id: uuid
  project_id: uuid
}
`,
			key: "projects.shape.primary-key",
			wantAST: `projects: {
  shape: sql_table
  tenant_id: uuid
  project_id: uuid
}
`,
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "projects")
				if obj == nil || obj.Shape.Value != d2target.ShapeSQLTable || len(obj.SQLTable.PrimaryKey) != 0 {
					t.Fatalf("unexpected sql_table: %+v", obj)
				}
			},
		},
		{
			name: "sql_table_nested_dotted_primary_key",
			source: `projects: {
  shape: sql_table
  shape.primary-key: [tenant_id; project_id]
  tenant_id: uuid
  project_id: uuid
}
`,
			key: "projects.shape.primary-key",
			wantAST: `projects: {
  shape: sql_table

  tenant_id: uuid
  project_id: uuid
}
`,
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "projects")
				if obj == nil || obj.Shape.Value != d2target.ShapeSQLTable || len(obj.SQLTable.PrimaryKey) != 0 {
					t.Fatalf("unexpected sql_table: %+v", obj)
				}
			},
		},
		{
			name:    "sql_table_flat_dotted_primary_key",
			source:  "projects.shape: sql_table\nprojects.shape.primary-key: [tenant_id; project_id]\nprojects.tenant_id: uuid\nprojects.project_id: uuid\n",
			key:     "projects.shape.primary-key",
			wantAST: "projects.shape: sql_table\n\nprojects.tenant_id: uuid\nprojects.project_id: uuid\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "projects")
				if obj == nil || len(obj.SQLTable.PrimaryKey) != 0 {
					t.Fatalf("unexpected sql_table: %+v", obj)
				}
			},
		},
		{
			name:    "imported_image_fit_appends_null",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a: {shape: image {src: ./a.png; fit: cover; position: top-left}}\n")}},
			key:     "a.shape.fit",
			wantAST: "...@base\na.shape.fit: null\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.ImageFit != "" || obj.ImagePosition != "top-left" {
					t.Fatalf("unexpected imported image: %+v", obj)
				}
			},
		},
		{
			name:    "imported_sql_table_primary_key_appends_null",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("t: {shape: sql_table {primary-key: [a; b]}; a: uuid; b: uuid}\n")}},
			key:     "t.shape.primary-key",
			wantAST: "...@base\nt.shape.primary-key: null\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "t")
				if obj == nil || len(obj.SQLTable.PrimaryKey) != 0 {
					t.Fatalf("unexpected imported sql_table: %+v", obj)
				}
			},
		},
		{
			name:      "scenario_delete_local_image_fit_override",
			boardPath: []string{"alt"},
			source:    "a: {shape: image {src: ./a.png; fit: cover}}\nscenarios: {\n  alt: {\n    a.shape.fit: contain\n  }\n}\n",
			key:       "a.shape.fit",
			wantAST:   "a: {shape: image {src: ./a.png; fit: cover}}\n\nscenarios: {\n  alt: {}\n}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if root := d2oracle.GetObj(g, nil, "a"); root == nil || root.ImageFit != d2target.ImageCover {
					t.Fatalf("root image changed: %+v", root)
				}
				if alt := d2oracle.GetObj(g, []string{"alt"}, "a"); alt == nil || alt.ImageFit != d2target.ImageCover {
					t.Fatalf("scenario image = %+v, want inherited cover", alt)
				}
			},
		},
		{
			name:      "scenario_delete_inherited_image_fit",
			boardPath: []string{"alt"},
			source:    "a: {shape: image {src: ./a.png; fit: cover}}\nscenarios: {\n  alt: {}\n}\n",
			key:       "a.shape.fit",
			wantAST:   "a: {shape: image {src: ./a.png; fit: cover}}\n\nscenarios: {\n  alt: {\n    a.shape.fit: null\n  }\n}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if root := d2oracle.GetObj(g, nil, "a"); root == nil || root.ImageFit != d2target.ImageCover {
					t.Fatalf("root image changed: %+v", root)
				}
				if alt := d2oracle.GetObj(g, []string{"alt"}, "a"); alt == nil || alt.ImageFit != "" {
					t.Fatalf("scenario image = %+v, want cleared fit", alt)
				}
			},
		},
		{
			name: "sql_table_column_named_primary_key_preserved_when_deleting_option",
			source: `projects: {
  shape: sql_table {primary-key: [tenant_id; project_id]}
  tenant_id: uuid
  project_id: uuid
  primary-key: text
}
`,
			key: "projects.shape.primary-key",
			wantAST: `projects: {
  shape: sql_table
  tenant_id: uuid
  project_id: uuid
  primary-key: text
}
`,
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "projects")
				if obj == nil || len(obj.SQLTable.PrimaryKey) != 0 || len(obj.SQLTable.Columns) != 3 {
					t.Fatalf("unexpected sql_table: %+v", obj)
				}
			},
		},
		{
			name:    "ordinary_child_named_src_deletes_object_not_sibling_image_option",
			source:  "a: {\n  src: child\n}\nb: {\n  shape: image {src: ./a.png}\n}\n",
			key:     "a.src",
			wantAST: "a: {}\nb: {\n  shape: image {src: ./a.png}\n}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				b := d2oracle.GetObj(g, nil, "b")
				if d2oracle.GetObj(g, nil, "a.src") != nil || b == nil || b.Icon == nil || b.Icon.Path != "./a.png" {
					t.Fatalf("unexpected state: b=%+v", b)
				}
			},
		},
		{
			name:    "quoted_shape_child_deletes_object",
			source:  "a: {\n  \"shape\": {\n    src: child\n  }\n}\n",
			key:     `a."shape".src`,
			wantAST: "a: {\n  \"shape\": {}\n}\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				if d2oracle.GetObj(g, nil, `a."shape"`) == nil || d2oracle.GetObj(g, nil, `a."shape".src`) != nil {
					t.Fatalf("expected only a.\"shape\".src object to be deleted")
				}
			},
		},
		{
			name:      "layer_edge_object_shape_fit_is_noop",
			boardPath: []string{"detail"},
			source:    "layers: {\n  detail: {\n    a -> b\n  }\n}\n",
			key:       "a.shape.fit",
			wantAST:   "layers: {\n  detail: {\n    a -> b\n  }\n}\n",
		},
		{
			name:    "imported_circle_mismatched_fit_is_noop",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a: {shape: circle}\n")}},
			key:     "a.shape.fit",
			wantAST: "...@base\n",
		},
		{
			name:    "imported_circle_mismatched_primary_key_is_noop",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a: {shape: circle}\n")}},
			key:     "a.shape.primary-key",
			wantAST: "...@base\n",
		},
		{
			name:    "imported_circle_mismatched_numbered_is_noop",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a: {shape: circle}\n")}},
			key:     "a.shape.numbered",
			wantAST: "...@base\n",
		},
		{
			name:      "scenario_inherited_circle_mismatched_fit_is_noop",
			boardPath: []string{"alt"},
			source:    "a: {shape: circle}\nscenarios: {\n  alt: {}\n}\n",
			key:       "a.shape.fit",
			wantAST:   "a: {shape: circle}\n\nscenarios: {\n  alt: {}\n}\n",
		},
		{
			name:    "imported_rectangle_mismatched_fit_is_noop",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a\n")}},
			key:     "a.shape.fit",
			wantAST: "...@base\n",
		},
		{
			name:    "imported_sql_table_mismatched_fit_is_noop",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("t: {shape: sql_table; id: uuid}\n")}},
			key:     "t.shape.fit",
			wantAST: "...@base\n",
		},
		{
			name:    "imported_sql_table_unset_primary_key_is_noop",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("t: {shape: sql_table; id: uuid}\n")}},
			key:     "t.shape.primary-key",
			wantAST: "...@base\n",
		},
		{
			name:    "imported_image_mismatched_primary_key_is_noop",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a: {shape: image; icon: ./fallback.png}\n")}},
			key:     "a.shape.primary-key",
			wantAST: "...@base\n",
		},
		{
			name:    "imported_image_unset_src_with_icon_is_noop",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a: {shape: image; icon: ./fallback.png}\n")}},
			key:     "a.shape.src",
			wantAST: "...@base\n",
		},
		{
			name:    "imported_image_unset_fit_is_noop",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a: {shape: image {src: ./a.png}}\n")}},
			key:     "a.shape.fit",
			wantAST: "...@base\n",
		},
		{
			name:    "imported_image_unset_position_is_noop",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a: {shape: image {src: ./a.png; fit: cover}}\n")}},
			key:     "a.shape.position",
			wantAST: "...@base\n",
		},
		{
			name:    "imported_image_set_src_falls_back_to_icon",
			source:  "...@base\n",
			fs:      fstest.MapFS{"base.d2": {Data: []byte("a: {shape: image {src: ./a.png}; icon: ./fallback.png}\n")}},
			key:     "a.shape.src",
			wantAST: "...@base\na.shape.src: null\n",
			check: func(t *testing.T, g *d2graph.Graph) {
				obj := d2oracle.GetObj(g, nil, "a")
				if obj == nil || obj.Icon == nil || obj.Icon.Path != "fallback.png" {
					t.Fatalf("unexpected imported image: %+v", obj)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var opts *d2compiler.CompileOptions
			if tc.fs != nil {
				opts = &d2compiler.CompileOptions{FS: tc.fs}
			}
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), opts)
			if err != nil {
				t.Fatal(err)
			}
			g, err = d2oracle.Delete(g, tc.boardPath, tc.key)
			if err != nil {
				t.Fatalf("Delete(%q): %v", tc.key, err)
			}
			if got := d2format.Format(g.AST); got != tc.wantAST {
				t.Fatalf("AST mismatch:\nwant:\n%s\ngot:\n%s", tc.wantAST, got)
			}
			if tc.check != nil {
				tc.check(t, g)
			}
		})
	}
}

// The children of a deleted container get names that nothing else has, in every
// run the same ones, and the ones that DeleteIDDeltas announces.
func TestDeleteRenamesConflictingChildren(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, text, exp string }{
		{"names_differ_in_case", "job 3\nJob 2\nold: {\n  Job 2\n  job 3\n}\n", "job 3\nJob 2\n\nJob\njob 4\n"},
		{"two_spellings_of_one_child", "job 2\nold: {\n  Job 2: first\n  job 2: second\n}\n", "job 2\n\nJob: first\nJob: second\n"},
		{"container_opened_twice", "job\njob 2\nold: {\n  job\n  job 2\n}\nold: {\n  job 3\n}\n", "job\njob 2\n\njob 4\njob 5\n\njob 3\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 30 {
				g, _, err := d2compiler.Compile("", strings.NewReader(tc.text), nil)
				if err != nil {
					t.Fatal(err)
				}
				objects := len(g.Objects)
				deltas, err := d2oracle.DeleteIDDeltas(g, nil, "old")
				if err != nil {
					t.Fatal(err)
				}
				g, err = d2oracle.Delete(g, nil, "old")
				if err != nil {
					t.Fatal(err)
				}
				if got := d2format.Format(g.AST); got != tc.exp {
					t.Fatalf("got:\n%s\nwant:\n%s", got, tc.exp)
				}
				if len(g.Objects) != objects-1 {
					t.Fatalf("%d of %d shapes left", len(g.Objects), objects)
				}
				for from, to := range deltas {
					if _, ok := g.Root.HasChild([]string{to}); !ok {
						t.Fatalf("%s was to become %s", from, to)
					}
				}
			}
		})
	}
}

func TestDeleteShapeInChain(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ source, key, want string }{
		{"a -> b -> c -> b -> a", "b", "c\na\n"},
		{"a -> b -> a -> a", "b", "a -> a\n"},
		{"x -> a -> b -> c -> a -> x: hi", "b", "x -> a: hi\nc -> a -> x: hi\n"},
		{"a -> b -> b -> c -> a", "b", "c -> a\n"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			g, _, err := d2compiler.Compile("", strings.NewReader(tc.source), nil)
			if err != nil {
				t.Fatal(err)
			}
			g, err = d2oracle.Delete(g, nil, tc.key)
			if err != nil {
				t.Fatal(err)
			}
			if got := d2format.Format(g.AST); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
