package d2oracle_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2oracle"
)

// Deleting or moving a shape must leave every other shape with its own label
// and options, under the ID that the deltas promise. The edits are "delete ID",
// "move ID ID", which leaves the children behind, and "moveall ID ID".
func TestEditKeepsOwners(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, board, source, edit, want string
	}{
		{
			name:   "delete_shape_with_dotted_options",
			source: "rack.layout: grid {columns: 2; gap: 5}\nrack.style.fill: red\nrack.api -> rack.db\n",
			edit:   "delete rack",
			want:   "api -> db\n",
		},
		{
			name:   "delete_only_child_with_dotted_options",
			source: "zone.logo.shape: image {src: https://icons.example.com/a.svg}\nzone.logo.width: 64\n",
			edit:   "delete zone.logo",
			want:   "zone\n",
		},
		{
			name:   "delete_leaves_options_of_children",
			source: "zone.x.style.fill: red\nzone.x.p.shape: circle\nzone.y\n",
			edit:   "delete zone.x",
			want:   "zone.p.shape: circle\nzone.y\n",
		},
		{
			name:   "delete_shape_with_several_layout_options",
			source: "rack.layout: grid\nrack.layout.gap: 5\nrack.api -> rack.db\ntitle.near: top-center\n",
			edit:   "delete rack",
			want:   "api -> db\ntitle.near: top-center\n",
		},
		{
			name:   "delete_renames_child_known_by_its_options",
			source: "rack.api.style.fill: red\napi\n",
			edit:   "delete rack",
			want:   "api 2.style.fill: red\napi\n",
		},
		{
			name:   "move_shape_with_dotted_options",
			source: "zone.rack.layout: grid {columns: 2}\nzone.rack.api: API {shape: circle}\ndmz\n",
			edit:   "moveall zone.rack dmz.rack",
			want:   "zone\nzone\ndmz: {\n  rack.layout: grid {columns: 2}\n  rack.api: API {shape: circle}\n}\n",
		},
		{
			name:   "move_dotted_options_without_children",
			source: "rack.layout: grid {columns: 2}\nrack.layout.gap: 5\nrack.api -> rack.db\nzone\n",
			edit:   "move rack zone.rack",
			want:   "api -> db\nzone: {\n  rack.layout: grid {columns: 2}\n  rack.layout.gap: 5\n  rack\n}\n",
		},
		{
			name:   "move_dotted_options_in_two_scopes",
			source: "zone: {rack.layout: grid; rack.api}\nzone.rack.layout.columns: 2\n",
			edit:   "moveall zone.rack rack",
			want:   "zone: {}\nzone\nrack.layout: grid\nrack.api\nrack.layout.columns: 2\n",
		},
		{
			name:   "move_dotted_label",
			source: "zone.rack: Rack {shape: cloud; api}\ndmz\n",
			edit:   "move zone.rack dmz.rack",
			want:   "zone: {api}\ndmz: {\n  rack: Rack {shape: cloud}\n}\n",
		},
		{
			name:   "move_into_shape_with_dotted_options",
			source: "logo.shape: image {src: https://icons.example.com/a.svg}\nrack.layout: grid {columns: 2}\napi\n",
			edit:   "moveall api rack.api",
			want:   "logo.shape: image {src: https://icons.example.com/a.svg}\nrack: {\n  layout: grid {columns: 2}\n  api\n}\n",
		},
		{
			name:   "move_into_shape_with_labeled_child",
			source: "rack.api: API {shape: circle}\ndb\n",
			edit:   "moveall db rack.db",
			want:   "rack: {\n  api: API {shape: circle}\n  db\n}\n",
		},
		{
			name:   "move_into_mapped_cell",
			source: "rack.layout: grid {map: | api  db |}\nrack.api -> rack.db\ncache: Cache {shape: cylinder}\n",
			edit:   "moveall cache rack.api.cache",
			want:   "rack.layout: grid {map: | api  db |}\nrack.api -> rack.db\nrack.api: {\n  cache: Cache {shape: cylinder}\n}\n",
		},
		{
			name:   "move_into_inherited_cell",
			board:  "rush",
			source: "rack.layout: grid {map: | api  db |}\nscenarios.rush: {\n  cache\n}\n",
			edit:   "moveall cache rack.api.cache",
			want:   "rack.layout: grid {map: | api  db |}\nscenarios.rush: {\n  rack.api: {\n    cache\n  }\n}\n",
		},
		{
			name:   "move_labeled_cell",
			source: "rack.layout: grid {map: | api  db |}\nrack.api: API server\nzone\n",
			edit:   "moveall rack.api zone.api",
			want:   "rack.layout: grid {map: | _  db |}\nrack\nzone: {\n  api: API server\n}\n",
		},
		{
			name:   "move_cell_from_block",
			source: "rack: {\n  layout: grid {map: | api  db |}\n  db: DB {shape: cylinder}\n}\nzone\n",
			edit:   "moveall rack.db zone.db",
			want:   "rack: {\n  layout: grid {map: | api  _ |}\n}\nzone: {\n  db: DB {shape: cylinder}\n}\n",
		},
		{
			name:   "move_cell_named_only_in_map",
			source: "rack.layout: grid {map: | api  db |}\n",
			edit:   "moveall rack.db rack.api.db",
			want:   "rack.layout: grid {map: | api  _ |}\nrack.api: {\n  db\n}\n",
		},
		{
			name:   "move_port_owner_out_of_chain",
			source: "svc: {\n  api -> cache -> db\n  p.shape: port\n  p -> api\n}\nclient -> svc.p\nzone\n",
			edit:   "move svc zone.svc",
			want:   "client -> zone.svc.p\nzone: {\n  svc: {\n    _._.api -> _._.cache -> _._.db\n    p.shape: port\n    p -> _._.api\n  }\n}\n",
		},
		{
			name:   "move_port_owner_with_its_name_in_a_path",
			source: "svc: {\n  p -> db.svc\n  p.shape: port\n}\nzone\n",
			edit:   "move svc zone.svc",
			want:   "zone: {\n  svc: {\n    p -> _._.db.svc\n    p.shape: port\n  }\n}\n",
		},
		{
			name:   "move_port_owner_away_from_namesake",
			source: "svc: {\n  svc: Service {api -> db}\n  svc -> cache\n  p.shape: port\n}\nzone\n",
			edit:   "move svc zone.svc",
			want:   "zone: {\n  svc: {\n    _._.svc -> _._.cache\n    p.shape: port\n  }\n}\nsvc: Service {api -> db}\n",
		},
		{
			name:   "delete_container_with_chain_to_outer_shape",
			source: "app: {\n  svc: {api -> _._.queue -> db}\n}\n",
			edit:   "delete app.svc",
			want:   "app: {\n  api -> _.queue -> db\n}\n",
		},
		{
			name:   "delete_on_board_with_new_shape_type",
			board:  "rush",
			source: "box: {width: 200; height: 100}\nold\nscenarios: {\n  rush: {box.shape: circle}\n}\n",
			edit:   "delete old",
			want:   "box: {width: 200; height: 100}\nold\n\nscenarios: {\n  rush: {\n    box.shape: circle\n    old: null\n  }\n}\n",
		},
		{
			name:   "move_near_shape_on_board_with_styled_connection",
			board:  "rush",
			source: "a -> b: {style.stroke: red}\nscenarios.rush: {\n  zone\n  api\n  tip.near: api\n  note: {near: api}\n}\n",
			edit:   "moveall api zone.api",
			want:   "a -> b: {style.stroke: red}\nscenarios.rush: {\n  zone: {\n    api\n  }\n\n  tip.near: zone.api\n  note: {near: zone.api}\n}\n",
		},
		{
			name:   "delete_container_on_board",
			board:  "rush",
			source: "api\nlayers.rush: {\n  rack: {\n    db: DB {shape: cylinder}\n  }\n}\n",
			edit:   "delete rack",
			want:   "api\nlayers.rush: {\n  db: DB {shape: cylinder}\n}\n",
		},
		{
			name:   "move_to_top_of_board",
			board:  "rush",
			source: "api\nlayers.rush: {\n  rack: {\n    db: DB {shape: cylinder}\n  }\n}\n",
			edit:   "moveall rack.db db",
			want:   "api\nlayers.rush: {\n  rack: {}\n  db: DB {shape: cylinder}\n}\n",
		},
		{
			name:   "move_cycle_with_center",
			source: "ring: {\n  layout: cycle {center: hub; start: right}\n  hub\n  a -> b -> a\n}\nzone\n",
			edit:   "move ring zone.ring",
			want:   "hub\na -> b -> a\n\nzone: {\n  ring: {\n    layout: cycle {start: right}\n  }\n}\n",
		},
		{
			name:   "move_cycle_with_center_from_class",
			source: "classes.wheel.layout: cycle {center: hub}\nring: {class: wheel; hub}\nzone\n",
			edit:   "move ring zone.ring",
			want:   "classes.wheel.layout: cycle {center: hub}\nhub\nzone: {\n  ring: {class: wheel}\n  ring.layout.center: null\n}\n",
		},
		{
			name:   "move_onto_shape_named_by_nested_connection",
			source: "app: {api -> _.bank}\nnote\n",
			edit:   "move note bank.note",
			want:   "app: {\n  api -> _.bank\n  _.bank: {\n    note\n  }\n}\n",
		},
		{
			name:   "move_onto_actor_named_in_frame",
			source: "layout: sequence\nnote\nhold: {\n  shape: edge-group\n  shop -> bank: pay\n}\n",
			edit:   "move note bank.note",
			want:   "layout: sequence\n\nhold: {\n  shape: edge-group\n  shop -> bank: pay\n  bank: {\n    note\n  }\n}\n",
		},
		{
			name:   "move_unconnected_actor_group",
			source: "chat: {\n  layout: sequence\n  shop: {shape: actor-group; orders}\n  app -> bank\n}\nlog: {layout: sequence}\n",
			edit:   "moveall chat.shop log.shop",
			want:   "chat: {\n  layout: sequence\n\n  app -> bank\n}\nlog: {\n  layout: sequence\n  shop: {shape: actor-group; orders}\n}\n",
		},
		{
			name:   "delete_grid_with_cells_named_only_in_map",
			source: "rack: {\n  layout: grid {\n    map: |\n      api db\n      web _\n    |\n  }\n  api -> db\n}\nlb -> rack\nweb: Outer\n",
			edit:   "delete rack",
			want:   "api -> db\nweb 2\nlb\n\nweb: Outer\n",
		},
		{
			name:   "delete_grid_on_board",
			board:  "rush",
			source: "api\nlayers.rush: {\n  rack.layout: grid\n  rack.layout.map: |\n    api db\n  |\n  rack.db: DB\n}\n",
			edit:   "delete rack",
			want:   "api\nlayers.rush: {\n  api\n\n  db: DB\n}\n",
		},
		{
			name:   "move_grid_with_cells_named_only_in_map",
			source: "rack: {\n  layout: grid {\n    gap: 10\n    map: |\n      api db\n    |\n  }\n  db: DB {shape: cylinder}\n}\nzone\n",
			edit:   "move rack zone.rack",
			want:   "db: DB {shape: cylinder}\napi\n\nzone: {\n  rack: {\n    layout: grid {\n      gap: 10\n      map: null\n    }\n  }\n}\n",
		},
		{
			name:   "move_up_out_of_dotted_key",
			source: "app.api.db: DB {shape: cylinder; t}\n",
			edit:   "moveall app.api.db app.db",
			want:   "app.api\napp: {\n  db: DB {shape: cylinder; t}\n}\n",
		},
		{
			name:   "move_up_out_of_dotted_option",
			source: "lb -> app.api.db\napp.api.db.shape: cylinder\n",
			edit:   "move app.api.db app.db",
			want:   "lb -> app.db\napp: {\n  db.shape: cylinder\n}\napp.api\n",
		},
		{
			name:   "move_onto_shape_named_by_scoped_connection",
			source: "app.(api -> db)\nnote\n",
			edit:   "move note app.db.note",
			want:   "app.(api -> db)\napp.db: {\n  note\n}\n",
		},
		{
			name:   "move_dotted_shape_with_dotted_option_in_block",
			source: "app.db: {\n  style.opacity: 0.5\n  tables\n}\n",
			edit:   "move app.db db",
			want:   "app: {\n  tables\n}\ndb: {\n  style.opacity: 0.5\n}\n",
		},
		{
			name:   "move_into_shape_named_inside_it",
			source: "app: {api -> _.zone.lb}\n",
			edit:   "moveall app zone.app",
			want:   "zone: {\n  app: {api -> _.lb}\n}\n",
		},
		{
			name:   "delete_on_board_renames_child",
			board:  "rush",
			source: "layers.rush: {\n  rack: {\n    api: API\n    db\n  }\n  api\n}\n",
			edit:   "delete rack",
			want:   "layers.rush: {\n  api 2: API\n  db\n\n  api\n}\n",
		},
		{
			name:   "move_on_board_renames_child",
			board:  "rush",
			source: "api\nscenarios.rush: {\n  rack: {api: API; db}\n  zone\n}\n",
			edit:   "move rack zone.rack",
			want:   "api\nscenarios.rush: {\n  api 2: API\n  db\n  zone: {\n    rack\n  }\n}\n",
		},
		{
			name:   "move_shape_declared_twice",
			source: "app.db: DB\nzone\napp: {\n  db\n}\n",
			edit:   "move app.db zone.db",
			want:   "app\nzone: {\n  db: DB\n  db\n}\napp: {}\n",
		},
		{
			name:   "move_up_shape_declared_twice",
			source: "app.api.db\napp.api: {\n  db\n}\n",
			edit:   "move app.api.db app.db",
			want:   "app.api\napp: {\n  api: {}\n  db\n}\n",
		},
		{
			name:   "move_container_of_styled_connection",
			source: "zone\nrack.app: {\n  api -> db\n}\nrack.app.(api -> db)[0].style.opacity: 0.4\n",
			edit:   "moveall rack.app zone.app",
			want:   "zone: {\n  app: {\n    api -> db\n  }\n}\nrack\nzone.app.(api -> db)[0].style.opacity: 0.4\n",
		},
		{
			name:   "move_container_named_in_connection_path",
			source: "rack.shelf.app.api -> lb\nzone\n",
			edit:   "moveall rack.shelf.app zone.app",
			want:   "zone.app.api -> lb\nzone: {}\nrack.shelf\n",
		},
		{
			name:   "delete_table_connected_to_itself",
			source: "staff: {\n  shape: sql-table\n  id: int\n  lead: int\n}\nstaff.lead -> staff.id\nteams.id -> staff.id\n",
			edit:   "delete staff",
			want:   "teams.id\n",
		},
		{
			name:   "delete_shape_connected_to_itself",
			source: "lb -> web -> app.svc -> app.svc: {style.stroke: red}\n",
			edit:   "delete app.svc",
			want:   "app\nlb -> web: {style.stroke: red}\n",
		},
		{
			name:   "delete_scoped_shape_connected_to_itself",
			source: "app.(svc -> svc)\n",
			edit:   "delete app.svc",
			want:   "app\n",
		},
		{
			name:   "delete_container_connected_to_itself_inside",
			source: "app.svc: {\n  api\n  _.svc -> _.svc: retry\n}\n",
			edit:   "delete app.svc",
			want:   "app: {\n  api\n}\n",
		},
		{
			name:   "delete_container_keeps_paths_inside_it",
			source: "zone: {\n  svc: {\n    api: {in -> _.db; out -> _._.lb}\n  }\n}\n",
			edit:   "delete zone.svc",
			want:   "zone: {\n  api: {in -> _.db; out -> _.lb}\n}\n",
		},
		{
			name:   "delete_dotted_container_with_outer_path",
			source: "zone.svc: {\n  api -> _.lb\n}\nzone.svc.db: {log -> _._.disk}\n",
			edit:   "delete zone.svc",
			want:   "zone: {\n  api -> lb\n}\nzone.db: {log -> _.disk}\n",
		},
		{
			name:   "move_container_with_nested_outer_path",
			source: "svc: {\n  api: {in -> _.db; out -> _._.lb}\n}\nzone\n",
			edit:   "moveall svc zone.svc",
			want:   "zone: {\n  svc: {\n    api: {in -> _.db; out -> _._._.lb}\n  }\n}\n",
		},
		{
			name:   "move_dotted_container_with_outer_path",
			source: "rack.svc: {\n  api -> _.lb\n}\nzone\n",
			edit:   "moveall rack.svc zone.svc",
			want:   "rack\nzone: {\n  svc: {\n    api -> _._.rack.lb\n  }\n}\n",
		},
		{
			name:   "move_container_that_names_itself",
			source: "app: {\n  api -> _.app: calls\n  db: {log -> _._.app; dump -> _._.app.api}\n}\nzone\n",
			edit:   "move app zone.app",
			want:   "api -> zone.app: calls\ndb: {log -> _.zone.app; dump -> _.api}\n\nzone: {\n  app\n}\n",
		},
		{
			name:   "move_container_that_names_itself_with_children",
			source: "app: {\n  api -> _.app: calls\n  db: {log -> _._.app}\n}\nzone\n",
			edit:   "moveall app zone.web",
			want:   "zone: {\n  web: {\n    api -> _.web: calls\n    db: {log -> _._.web}\n  }\n}\n",
		},
		{
			name:   "move_container_into_shape_that_it_names",
			source: "app: {\n  api -> _.bank\n}\nbank\n",
			edit:   "moveall app bank.app",
			want:   "bank: {\n  app: {\n    api -> _._.bank\n  }\n}\n",
		},
		{
			name:   "move_container_with_quoted_outer_path",
			source: "app: {\n  api -> _.\"db.v2\"\n}\nzone\n",
			edit:   "moveall app zone.app",
			want:   "zone: {\n  app: {\n    api -> _._.\"db.v2\"\n  }\n}\n",
		},
		{
			name:   "move_keeps_label_of_second_key",
			source: "api\nzone\napi: Gateway {}\n",
			edit:   "move api zone.api",
			want:   "zone: {\n  api\n  api: Gateway\n}\n",
		},
		{
			name:   "move_keeps_contents_of_second_block",
			source: "zone: {}\nzone: {db -> cache; api: {}}\nzone: {db -> cache; api: {log}}\nhall\n",
			edit:   "moveall zone hall.zone",
			want:   "hall: {\n  zone: {}\n  zone: {db -> cache; api: {}}\n  zone: {db -> cache; api: {log}}\n}\n",
		},
		{
			name:   "delete_renames_child_named_by_outer_path",
			source: "lb: {_.app.api -> in}\napi\n",
			edit:   "delete app",
			want:   "lb: {_.api 2 -> in}\napi\n",
		},
		{
			name:   "delete_container_spelled_in_two_ways",
			source: "Rack: {api}\nrack.api.style.fill: red\n",
			edit:   "delete rack",
			want:   "api\napi.style.fill: red\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), nil)
			require.NoError(t, err)
			var board []string
			if tc.board != "" {
				board = []string{tc.board}
			}
			var deltas map[string]string
			edit := strings.Fields(tc.edit)
			if edit[0] == "delete" {
				deltas, err = d2oracle.DeleteIDDeltas(g, board, edit[1])
				require.NoError(t, err)
				g, err = d2oracle.Delete(g, board, edit[1])
			} else {
				all := edit[0] == "moveall"
				deltas, err = d2oracle.MoveIDDeltas(d2oracle.GetBoardGraph(g, board), edit[1], edit[2], all)
				require.NoError(t, err)
				g, err = d2oracle.Move(g, board, edit[1], edit[2], all)
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, d2format.Format(g.AST))
			for old, id := range deltas {
				if strings.Contains(id, "[") {
					require.NotNil(t, d2oracle.GetEdge(g, board, id), "%s: %s", old, id)
				} else {
					require.NotNil(t, d2oracle.GetObj(g, board, id), "%s: %s", old, id)
				}
			}
		})
	}
}

func TestMoveConnectedActorGroup(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(`chat: {
  layout: sequence
  shop: {shape: actor-group; orders}
  hold: {
    shape: edge-group
    app -> shop.orders
  }
}
`), nil)
	require.NoError(t, err)
	_, err = d2oracle.Move(g, nil, "chat.shop", "shop", true)
	require.ErrorContains(t, err, "cannot move a connected sequence participant outside its diagram")
}

// The scenario writes null for a container that it inherits. The base keeps
// its shapes, also if one would need another name next to the container.
func TestDeleteInheritedContainerKeepsBase(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader("app.db: DB\ndb\nscenarios.rush: {\n  queue\n}\n"), nil)
	require.NoError(t, err)
	g, err = d2oracle.Delete(g, []string{"rush"}, "app")
	require.NoError(t, err)
	require.Equal(t, "app.db: DB\ndb\nscenarios.rush: {\n  queue\n  app: null\n}\n", d2format.Format(g.AST))
}

// The connection from svc.api to svc goes with svc. The one before it shares
// the key of svc.api and stays.
func TestDeleteShapeConnectedToItsChild(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader("lb -> svc.api -> svc\n"), nil)
	require.NoError(t, err)
	g, err = d2oracle.Delete(g, nil, "svc")
	require.NoError(t, err)
	require.Equal(t, "api\nlb -> api\n", d2format.Format(g.AST))
}
