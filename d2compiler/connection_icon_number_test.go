package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
)

func TestConnectionNumberedIcon(t *testing.T) {
	const input = `
a -> b: Mix soil {icon: 1}
b -> c: Plant seed {icon: 12}
a -> c: {icon: ./1.svg}
`
	g, _, err := d2compiler.Compile("source.d2", strings.NewReader(input), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, numbered := range []bool{true, true, false} {
		icon := g.Edges[i].Icon
		if icon == nil {
			t.Fatalf("edge %d has no icon", i)
		}
		if got := strings.HasPrefix(icon.String(), "data:image/svg+xml;base64,"); got != numbered {
			t.Fatalf("edge %d: icon %q, numbered=%v", i, icon, numbered)
		}
	}
}
