package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2parser"
)

func TestSequenceFlightGaps(t *testing.T) {
	t.Parallel()
	const seq = "shape: sequence-diagram\na; b; c; d\n"
	for _, tc := range []struct {
		name, input, want string
		line              int
	}{
		{"flat", "a -> b {vertical-gap: -1}\nc -> d", "positive height", 3},
		{"self", "a -> a {height: 40; vertical-gap: -20}\nc -> d", "one-way", 3},
		{"wait", "a -- b {height: 40; vertical-gap: -20}\nc -> d", "one-way", 3},
		{"both", "a <-> b {height: 40; vertical-gap: -20}\nc -> d", "one-way", 3},
		{"too early", "a -> b {height: 40; vertical-gap: -41}\nc -> d", "before dispatch", 3},
		{"last", "a -> b {height: 40; vertical-gap: -20}", "following item", 3},
		{"next group", "a -> b {height: 40; vertical-gap: -20}\nf: {shape: edge-group; c -> d}", "same sequence frame", 3},
		{"close group", "f: {shape: edge-group; a -> b {height: 40; vertical-gap: -20}}\nc -> d", "same sequence frame", 3},
		{"branch", "f: {shape: edge-group {branched: true}; yes: {a -> b {height: 40; vertical-gap: -20}}; no: {c -> d}}", "same sequence frame", 3},
		{"crossing", "a -> c {height: 40; vertical-gap: -20}\nd -> b {height: 20}", "in flight", 4},
		{"same departure", "a -> b {height: 80; vertical-gap: -80}\na -> b {height: 160}", "in flight", 4},
		{"same delivery", "a -> b {height: 80; vertical-gap: -40}\na -> b {height: 40}", "in flight", 4},
		{"flat simultaneous send", "a -> b {height: 100; vertical-gap: -100}\nb <- a", "in flight", 4},
		{"flat simultaneous receipt", "a -> b {height: 100; vertical-gap: 0}\nb <- a", "shared row", 4},
		{"tie with older receipt", "a -> b {height: 100; vertical-gap: -70}\nb <- a {height: 40; vertical-gap: -20}\na -> b {height: 50}", "in flight", 5},
		{"early flat reply after overtake", "a -> b {height: 100; vertical-gap: -70}\nb <- a {height: 40; vertical-gap: 0}\nb -> a", "in flight", 5},
		{"flat reply to flat send", "a -> b {vertical-gap: 0}\nb -> a", "shared row", 4},
		{"overtake lost", "a -> b {height: 100; vertical-gap: -70}\na -> b {width: 90; target-arrowhead.shape: cross}", "in flight", 4},
		{"overtake different target", "a -> b.x {height: 100; vertical-gap: -70}\na -> b.y {height: 40}", "in flight", 4},
		{"different source", "a.x -> b {height: 100; vertical-gap: -30}\na.y -> b {height: 100}", "in flight", 4},
		{"different target", "a -> b.x {height: 100; vertical-gap: -30}\na -> b.y {height: 100}", "in flight", 4},
		{"undelivered", "a -> b {height: 100; vertical-gap: -30; width: 90; target-arrowhead.shape: cross}\na -> b {height: 100}", "in flight", 4},
		{"reply before last arrival", "a -> b {height: 100; vertical-gap: -30}\na -> b {height: 100; vertical-gap: -30}\nb -> a", "in flight", 5},
		{"same start after independent send", "a -> b {height: 80; vertical-gap: -80}\nc -> d {vertical-gap: 0}\na -> b {height: 160}", "in flight", 5},
		{"simultaneous opposite sends", "a -> b {height: 80; vertical-gap: -80}\nb -> a {height: 120}", "in flight", 4},
		{"simultaneous opposite receipts", "a -> b {height: 80; vertical-gap: -40}\nb -> a {height: 40}", "in flight", 4},
		{"different reverse endpoint", "a -> b.work {height: 80; vertical-gap: -40}\nb.other -> a {height: 100}", "in flight", 4},
		{"event on arrival", "a -> b {height: 80; vertical-gap: 0}\nb.x: Limit {shape: diamond}", "shared row", 4},
		{"event on dispatch", "a -> b {height: 80; vertical-gap: -80}\nb.x: Limit {shape: diamond}", "in flight", 4},
		{"event before creation", "a -> b.create {height: 80; vertical-gap: -40}\nb.x: Limit {shape: diamond}", "in flight", 4},
		{"premature reply", "a -> b {height: 40; vertical-gap: -20}\nb -> a", "in flight", 4},
		{"still in flight", "a -> b {height: 60; vertical-gap: -40}\nc -> d {height: 20; vertical-gap: 0}\nb -> a", "in flight", 5},
		{"create", "a -> b.create {height: 60; vertical-gap: -40}\nb -> c", "in flight", 4},
		{"delete", "a -> b {height: 60; vertical-gap: -40}\nc -> b.delete", "in flight", 4},
		{"retire on dispatch", "b -> a {height: 180; vertical-gap: -180}\nc -> b.delete", "in flight", 4},
		{"retire from same side", "b -> d {height: 180; vertical-gap: -90}\nc -> b.delete", "in flight", 4},
		{"delete receiver at arrival", "a <- b {height: 180; vertical-gap: 0}\na.delete <- c", "shared row", 4},
		{"retire while receiving", "a -> b {height: 180; vertical-gap: -90}\nb.delete <- c", "in flight", 4},
		{"same start keeps earlier wires", "a -> b {vertical-gap: 0}\nc -> d {height: 60; vertical-gap: -60}\na -> b", "shared row", 5},
		{"checkpoint", "a -> b {height: 60; vertical-gap: -40}\nphase: {shape: sequence-diagram-checkpoint}", "in flight", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := d2compiler.Compile("flight.d2", strings.NewReader(seq+tc.input), nil)
			var parseErr *d2parser.ParseError
			require.ErrorAs(t, err, &parseErr)
			require.Len(t, parseErr.Errors, 1)
			require.Contains(t, parseErr.Errors[0].Message, tc.want)
			require.Equal(t, tc.line, parseErr.Errors[0].Range.Start.Line+1)
		})
	}
	for _, input := range []string{
		"a -> b {height: 40; vertical-gap: -30}",
		"shape: sequence_diagram\na -> b {height: 40; vertical-gap: -30}",
		seq + "vertical-gap: -1",
		seq + "a.n: Note {shape: page; vertical-gap: -1}",
		seq + "a -> b {target-arrowhead.vertical-gap: -1}",
		"s: {shape: sequence-diagram; a}\ns.a -> external {height: 40; vertical-gap: -30}",
	} {
		_, _, err := d2compiler.Compile("other.d2", strings.NewReader(input), nil)
		require.ErrorContains(t, err, "vertical-gap must be a non-negative integer", input)
	}
}

func TestSequenceOvertaking(t *testing.T) {
	t.Parallel()
	for _, input := range []string{
		"a -> b {height: 100; vertical-gap: -70}\nb <- a {height: 60}",
		"a -> b {height: 100; vertical-gap: -70}\na -> b",
		"a.x -> b.y {height: 100; vertical-gap: -70}\nb.y <- a.x",
		"a -> b {height: 100; vertical-gap: -70}\nb <- a {height: 40; vertical-gap: 0}\na -> b {height: 80}",
	} {
		compileSequence(t, "shape: sequence-diagram\n"+input)
	}
}

func TestSequenceSelfCallAdvancesFlights(t *testing.T) {
	t.Parallel()
	const start = "shape: sequence-diagram\nA; B; C\nA -> B: Start {height: 80; vertical-gap: "
	for _, tc := range []struct{ gap, loop, reply string }{
		{"-15", "B -> B: Compute {vertical-gap: 0}", "B -> A: ACK"},
		{"-32", "B <- B: Compute {vertical-gap: 0}", "A <- B: ACK"},
		{"-33", "C -> C: Check {vertical-gap: 2}", "A -> B: Retry"},
		{"-41", "B -> B: Compute {vertical-gap: 0}\nC -> C: Check {vertical-gap: 0}", "B -> A: ACK"},
	} {
		compileSequence(t, start+tc.gap+"}\n"+tc.loop+"\n"+tc.reply)
	}
	for _, tc := range []struct{ gap, reply, want string }{
		{"-33", "B -> A: ACK", "in flight"},
		{"-32", "A -> B: Retry", "overlap on a shared row"},
	} {
		_, _, err := d2compiler.Compile("flight.d2", strings.NewReader(start+tc.gap+"}\nB -> B: Compute {vertical-gap: 0}\n"+tc.reply), nil)
		require.ErrorContains(t, err, tc.want)
	}
}
