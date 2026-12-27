package d2talalayout_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// rankedTrimSource writes a diagram ranked by layout: hierarchical from lines in
// which A, B, C and D stand for the names and L1 and L2 for the labels.
func rankedTrimSource(direction string, lines []string, order []int, names []string, labels [2]string) string {
	quote := func(name string) string {
		if strings.Contains(name, " ") {
			return `"` + name + `"`
		}
		return name
	}
	pairs := []string{"L1", labels[0], "L2", labels[1]}
	for i, name := range names {
		pairs = append(pairs, string(rune('A'+i)), quote(name))
	}
	replacer := strings.NewReplacer(pairs...)
	source := "layout: hierarchical\n"
	if direction != "" {
		source += "direction: " + direction + "\n"
	}
	for _, i := range order {
		source += replacer.Replace(lines[i]) + "\n"
	}
	return source
}

// A shape in a scope ranked by layout: hierarchical whose connections all run to
// the next or the previous rank needs room across the flow only. The prescale
// grows it both ways, and a trim that keeps the general caps can be refused,
// leaving the shape as long along the flow as across it.
func TestRankedScopeTrimsShapesAlongTheFlow(t *testing.T) {
	type diagram struct {
		lines []string
		// check lists the shapes the test checks, as letters.
		check string
		// general marks diagrams whose general trim is admitted in some
		// namings: there the router may leave a face empty, and the test
		// checks only that the shapes are not stretched along the flow.
		general bool
	}
	diagrams := map[string]diagram{
		// A doubled connection, a chain on, and a connection from the
		// first shape to the last.
		"chain": {lines: []string{"A -> B: L1", "A -> B", "B -> C", "C -> D", "A -> D"}, check: "AB"},
		// A doubled connection with labels at its arrowheads, and a chain on.
		"arrowheads": {lines: []string{
			`A -> B: {target-arrowhead: "L1 end note"}`,
			`A -> B: {target-arrowhead: "L2 end note"}`,
			"B -> C",
			`C -> D: {target-arrowhead: "a far end note"; target-arrowhead.shape: circle}`,
		}, check: "AB", general: true},
		// One connection with a label at its arrowhead, then a doubled one.
		"arrowheads_later": {lines: []string{
			`A -> B: {target-arrowhead: "L1 end note"}`,
			`B -> C: {target-arrowhead: "L2 end note"}`,
			`B -> C: {target-arrowhead: "a longer end note"}`,
		}, check: "BC", general: true},
		// A doubled connection and a third from the same shape, all with
		// labels at their arrowheads.
		"arrowhead_fan": {lines: []string{
			`A -> B: {target-arrowhead: "L1 end note"}`,
			`A -> B: {target-arrowhead: "L2 end note"}`,
			`A -> C: {target-arrowhead: "a third end note"}`,
		}, check: "AB", general: true},
		// Two shapes connected three times one way and once back. The
		// first is connected both ways with a third shape, the second to it.
		"both_ways": {lines: []string{"C -> A", "A -> B", "B -> A: L1", "A -> B -> C", "A -> C", "A -> B: L2"}, check: "AB"},
		// The same with one connection each way between the first two.
		"one_back": {lines: []string{"C -> A", "A -> C", "B -> A: L2", "A -> B -> C"}, check: "AB"},
	}
	orders := map[string]map[string][]int{
		"chain":            {"written": {0, 1, 2, 3, 4}},
		"arrowheads":       {"written": {0, 1, 2, 3}, "reversed": {3, 2, 1, 0}, "shuffled": {3, 0, 1, 2}},
		"arrowheads_later": {"written": {0, 1, 2}, "reversed": {2, 1, 0}, "shuffled": {1, 2, 0}},
		"arrowhead_fan":    {"written": {0, 1, 2}, "shuffled": {1, 2, 0}},
		"both_ways":        {"back_first": {0, 1, 2, 3, 4, 5}, "forward_first": {4, 1, 0, 5, 3, 2}},
		"one_back":         {"written": {0, 1, 2, 3}},
	}
	labels := [][2]string{{"spun", "drawn"}, {"batch", "cooled"}}
	type variant struct {
		diagram, order, direction string
		names                     []string
		labels                    int
	}
	letters := []string{"p", "q", "r", "s"}
	others := []string{"f", "g", "h", "i"}
	words := []string{"kiln", "loom", "quay", "fjord"}
	tools := []string{"anvil", "ember", "flint", "moss"}
	spaced := []string{"Wind yarn", "spool", "Fire kiln", "silo"}
	variants := map[string]variant{
		"chain/down":                         {"chain", "written", "down", letters, 0},
		"chain/direction_unwritten":          {"chain", "written", "", letters, 0},
		"chain/down_other_names":             {"chain", "written", "down", others, 1},
		"chain/unwritten_other_names":        {"chain", "written", "", others, 1},
		"arrowheads/down":                    {"arrowheads", "written", "down", others, 1},
		"arrowheads/down_reversed":           {"arrowheads", "reversed", "down", letters, 0},
		"arrowheads/down_shuffled":           {"arrowheads", "shuffled", "down", others, 1},
		"arrowheads/unwritten_spaced_name":   {"arrowheads", "written", "", spaced, 0},
		"arrowheads/down_shuffled_spaced":    {"arrowheads", "shuffled", "down", spaced, 0},
		"arrowheads_later/down":              {"arrowheads_later", "written", "down", letters, 0},
		"arrowheads_later/down_reversed":     {"arrowheads_later", "reversed", "down", others, 1},
		"arrowheads_later/down_shuffled":     {"arrowheads_later", "shuffled", "down", words, 0},
		"arrowheads_later/up":                {"arrowheads_later", "written", "up", others, 1},
		"arrowhead_fan/right":                {"arrowhead_fan", "written", "right", tools, 1},
		"arrowhead_fan/right_shuffled":       {"arrowhead_fan", "shuffled", "right", tools, 1},
		"both_ways/left":                     {"both_ways", "back_first", "left", letters[:3], 0},
		"both_ways/right_words":              {"both_ways", "back_first", "right", words[:3], 0},
		"both_ways/left_spaced_name":         {"both_ways", "back_first", "left", []string{"Mill grain", "hopper", "chute"}, 0},
		"both_ways/right_other_letters":      {"both_ways", "back_first", "right", []string{"u", "v", "w"}, 1},
		"both_ways/left_other_words":         {"both_ways", "back_first", "left", []string{"cairn", "knoll", "tarn"}, 1},
		"both_ways/right_forward_first":      {"both_ways", "forward_first", "right", others[:3], 1},
		"both_ways/left_forward_first_words": {"both_ways", "forward_first", "left", tools[:3], 1},
		"one_back/left_spaced_name":          {"one_back", "written", "left", []string{"Wind yarn", "spool", "silo"}, 0},
		"one_back/right_spaced_name":         {"one_back", "written", "right", []string{"Wind yarn", "spool", "silo"}, 0},
		"general_kept/fan_down":              {"arrowhead_fan", "written", "down", others, 1},
		"general_kept/fan_right_shuffled":    {"arrowhead_fan", "shuffled", "right", others, 1},
		"general_kept/fan_unwritten_spaced":  {"arrowhead_fan", "written", "", spaced, 0},
		"general_kept/fan_down_words":        {"arrowhead_fan", "written", "down", tools, 1},
		"general_kept/later_down_spaced":     {"arrowheads_later", "written", "down", spaced, 0},
		"general_kept/later_reversed_spaced": {"arrowheads_later", "reversed", "down", spaced, 0},
	}

	for name, v := range variants {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := diagrams[v.diagram]
			source := rankedTrimSource(v.direction, d.lines, orders[v.diagram][v.order], v.names, labels[v.labels])
			diagram := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
			shapes := shapeMap(diagram)
			for _, letter := range d.check {
				id := v.names[letter-'A']
				s, ok := shapes[id]
				if !ok {
					t.Fatalf("missing shape %s", id)
				}
				across, along, labelAlong := s.Width, s.Height, s.LabelHeight
				if v.direction == "left" || v.direction == "right" {
					across, along, labelAlong = s.Height, s.Width, s.LabelWidth
				}
				// Two connections share the busier face: room across the flow.
				if !d.general && across < 100 {
					t.Errorf("%s: %dx%d, want room across the flow for two ports", id, s.Width, s.Height)
				}
				if along > labelAlong+40 {
					t.Errorf("%s: %dx%d, stretched along the flow past its label", id, s.Width, s.Height)
				}
				if s.FontSize != 16 {
					t.Errorf("%s: font %d, want the measured 16", id, s.FontSize)
				}
			}
			if t.Failed() {
				t.Logf("source:\n%s", source)
			}
		})
	}
}

// The ranked trim reroutes and finishes the layout a second time, so graphs
// past 120 shapes and connections together do not get it. This graph's
// general trim is refused, so its prescaled shapes keep their size.
func TestRankedScopeTrimIsNotTriedOnLargeGraphs(t *testing.T) {
	var source strings.Builder
	source.WriteString("layout: hierarchical\ndirection: down\n")
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&source, "p%[1]d -> q%[1]d: spun\np%[1]d -> q%[1]d\nq%[1]d -> r%[1]d\nr%[1]d -> s%[1]d\np%[1]d -> s%[1]d\n", i)
	}
	shapes := shapeMap(compileRoutingDiagram(t, testLogCtx(t), source.String(), 1, nil))
	for i := 0; i < 20; i++ {
		for _, id := range []string{fmt.Sprintf("p%d", i), fmt.Sprintf("q%d", i)} {
			if s := shapes[id]; s.Width != 120 || s.Height != 120 {
				t.Errorf("%s: %dx%d, want the prescaled 120x120", id, s.Width, s.Height)
			}
		}
	}
}

// The ranked trim goes through the general trim's port check, applied to the
// shapes the ranked caps trim. Two shapes joined by four labeled connections
// have their ends in the router's lanes, 20 px apart (ovgPadding). Narrowing
// both shapes to the room the prescale gives four ports would squeeze
// neighboring lanes closer, and the check refuses that.
func TestRankedScopeTrimKeepsConnectionLanesApart(t *testing.T) {
	four := []string{"A -> B: L1", "A -> B: L2", "A -> B: L3", "A -> B"}
	oneBack := []string{"A -> B: L1", "B -> A: L2", "A -> B: L3", "A -> B: L4"}
	labels := map[string][4]string{
		"tray":     {"fetches the cached schedule", "weighs each tray in turn", "reports the stock level"},
		"settings": {"saves the new settings", "sends the settings back", "writes"},
		"warm_up":  {"asks for the warm-up settings", "reads", "sends the settings back", "keeps the final copy"},
		"job":      {"queues a slow job", "replies when the job is done", "checks the stock level"},
	}
	variants := map[string]struct {
		lines    []string
		labels   string
		reversed bool
		names    [2]string
	}{
		"four/tray":                 {four, "tray", false, [2]string{"Hopper", "Funnel"}},
		"four/tray_reversed":        {four, "tray", true, [2]string{"a", "b"}},
		"four/settings_reversed":    {four, "settings", true, [2]string{"Hopper unit", "Kettle unit"}},
		"four/warm_up":              {four, "warm_up", false, [2]string{"Sieve", "Trough"}},
		"four/job":                  {four, "job", false, [2]string{"Spindle room", "Bobbin line"}},
		"four/tray_other_names":     {four, "tray", false, [2]string{"Ladle", "Kiln"}},
		"one_back/warm_up":          {oneBack, "warm_up", false, [2]string{"x", "y"}},
		"one_back/warm_up_reversed": {oneBack, "warm_up", true, [2]string{"Weir", "Sluice"}},
	}
	quote := func(name string) string {
		if strings.Contains(name, " ") {
			return `"` + name + `"`
		}
		return name
	}
	for name, v := range variants {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := labels[v.labels]
			replacer := strings.NewReplacer("A", quote(v.names[0]), "B", quote(v.names[1]),
				"L1", l[0], "L2", l[1], "L3", l[2], "L4", l[3])
			lines := slices.Clone(v.lines)
			if v.reversed {
				slices.Reverse(lines)
			}
			source := "layout: hierarchical\ndirection: down\n"
			for _, line := range lines {
				source += replacer.Replace(line) + "\n"
			}
			diagram := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
			shapes := shapeMap(diagram)
			ends := map[string][]float64{}
			for _, c := range diagram.Connections {
				if len(c.Route) < 2 {
					continue
				}
				for i, id := range []string{c.Src, c.Dst} {
					at := c.Route[0]
					if i == 1 {
						at = c.Route[len(c.Route)-1]
					}
					s := shapes[id]
					left, top := float64(s.Pos.X), float64(s.Pos.Y)
					switch {
					case math.Abs(at.Y-top) <= 1:
						ends[id+" top"] = append(ends[id+" top"], at.X)
					case math.Abs(at.Y-top-float64(s.Height)) <= 1:
						ends[id+" bottom"] = append(ends[id+" bottom"], at.X)
					case math.Abs(at.X-left) <= 1:
						ends[id+" left"] = append(ends[id+" left"], at.Y)
					case math.Abs(at.X-left-float64(s.Width)) <= 1:
						ends[id+" right"] = append(ends[id+" right"], at.Y)
					}
				}
			}
			for face, at := range ends {
				slices.Sort(at)
				for i := 1; i < len(at); i++ {
					if gap := at[i] - at[i-1]; gap < 20 {
						t.Errorf("%s face: connection ends %.0f px apart, want the router's 20 px lanes", face, gap)
					}
				}
			}
			if t.Failed() {
				t.Logf("source:\n%s", source)
			}
		})
	}
}
