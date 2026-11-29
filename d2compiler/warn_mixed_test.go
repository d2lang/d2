package d2compiler_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
)

func TestIndependentWarningsOnGraphError(t *testing.T) {
	const contradiction = "*: {&shape: oval; !&shape: oval; style.fill: gold}"
	const graphErr = "bad.style.opacity: 7"
	const overwrite = "a.style.fill: red\na.style.fill: gold"
	for _, tt := range []struct {
		name, source string
		want         []string
	}{
		{"independent contradiction", graphErr + "\n" + contradiction, []string{"contradictory-glob-filters"}},
		{"independent overwritten style", overwrite + "\n" + graphErr, []string{"overwritten-style"}},
		{"invalid replacement", "a.style.fill: red\na.style.fill: potato", nil},
		{"mixed overlapping and independent assignments", "a.style.fill: red\na.style.fill: potato\n" + overwrite + "\nb.style.fill: gold\nb.style.fill: potato", []string{"overwritten-style", "overwritten-style", "overwritten-style"}},
		{"graph-dependent warnings suppressed", "classes.e: {shape: class}\nx.class: e {id: INT}\na -> b: {width: 6}\n" + graphErr, nil},
		{"unmatched glob suppressed", "unused*.style.fill: blue\n" + graphErr, nil},
		{"parse failure", contradiction + "\n{", nil},
		{"IR failure", overwrite + "\nmissing: ${absent}", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { got = append(got, w.Code) })
			_, _, err := d2compiler.Compile("mixed.d2", strings.NewReader(tt.source), &d2compiler.CompileOptions{
				Context: ctx, CheckSourceWarnings: true, WarnOverwrittenStyle: true, WarnUnmatchedGlob: true,
			})
			if err == nil || !slices.Equal(got, tt.want) {
				t.Fatalf("wanted error with %v, got %v and %v", tt.want, err, got)
			}
		})
	}
}
