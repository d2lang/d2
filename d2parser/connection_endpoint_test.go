package d2parser_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/internal/grammartest"
)

func TestConnectionEndpoint(t *testing.T) {
	const src = `net.(API.in -> DB.out)[ 1 ] -> (get() -- "a.b")[0]: triggers`
	grammar := grammartest.Load(t)
	grammartest.Check(t, grammar, src)
	k, err := d2parser.ParseMapKey(src)
	if err != nil {
		t.Fatal(err)
	}
	if k.Key != nil || k.EdgeIndex != nil || k.EdgeKey != nil || len(k.Edges) != 1 || k.Value.UnquotedString.ScalarString() != "triggers" {
		t.Fatalf("outer assignment %+v", k)
	}
	edge := k.Edges[0]
	for i, endpoint := range []*d2ast.KeyPath{edge.Src, edge.Dst} {
		ref := endpoint.Edge
		if len(endpoint.Path) != 0 || ref == nil || len(ref.Edges) != 1 || *ref.EdgeIndex.Int != 1-i {
			t.Fatalf("endpoint %d %+v", i, endpoint)
		}
		actual := src[ref.Range.Start.Byte:ref.Range.End.Byte]
		if endpoint.Range != ref.Range || actual != []string{"net.(API.in -> DB.out)[ 1 ]", `(get() -- "a.b")[0]`}[i] {
			t.Fatalf("incorrect range for endpoint %d: %q", i, actual)
		}
		if (ref.Key != nil) != (i == 0) || (ref.Key != nil && ref.Key.StringIDA()[0] != "net") {
			t.Fatalf("unexpected scope on endpoint %d: %+v", i, ref.Key)
		}
	}
	var edges int
	d2ast.Walk(k, func(n d2ast.Node) bool {
		if _, ok := n.(*d2ast.Edge); ok {
			edges++
		}
		return true
	})
	if edges != 3 {
		t.Fatalf("walk reached %d edges, want 3", edges)
	}
}

func TestLeftArrowToConnection(t *testing.T) {
	for _, input := range []string{
		"x < (a -> b)[0]", "x<(a <- get())[1]", "x < (a -- b) [0]",
		`x < ("a;b" -> d)[0]`, `x < ('a#b' -> d)[0]`, `x < (a -> "b)[1]")[0]`,
		`x < (get() -> f())[0]`, `x < ("緑:青" -> y)[0]`,
	} {
		if _, err := d2parser.ParseMapKey(input); err == nil || !strings.Contains(err.Error(), "use <-") {
			t.Errorf("%s: expected a correction for the bare arrow, got %v", input, err)
		}
		input = strings.Replace(input, "<", "<-", 1)
		k, err := d2parser.ParseMapKey(input)
		if err != nil || len(k.Edges) != 1 || k.Edges[0].SrcArrow != "<" || k.Edges[0].Dst.Edge == nil {
			t.Errorf("%s did not resolve to a left arrow to a connection: %v", input, err)
		}
	}
	if k, err := d2parser.ParseMapKey("x <- (a -> b)[0] -> y"); err != nil || len(k.Edges) != 2 || k.Edges[0].Dst.Edge == nil || k.Edges[0].Dst != k.Edges[1].Src {
		t.Errorf("lost a chained endpoint: %v", err)
	}
	if k, err := d2parser.ParseMapKey("x < (rate)"); err != nil || len(k.Edges) != 0 {
		t.Errorf("literal comparison changed: %v", err)
	}
}

func TestConnectionEndpointGrammar(t *testing.T) {
	grammar := grammartest.Load(t)
	for _, src := range []string{
		"a -> (b -> c)[0]", "(b -> c)[0] <- x", "(a -- b)[2] <-> (c <- d)[0]",
		"app.((a -> b)[0] -> c)[0].style.stroke: red",
		"x -> net.(a -> b)[1] -> y", "(x -- net.(a -> b)[0])[2].label: tap",
		`(x -> "service".("nested.name" -> 'host')[1])[0].label: test`,
	} {
		t.Run(src, func(t *testing.T) {
			grammartest.Check(t, grammar, src)
		})
	}
}

func TestInvalidConnectionEndpoint(t *testing.T) {
	for _, tc := range []struct{ src, message string }{
		{"a -> (b -> c)", "numeric index"},
		{"a -> (b -> c)[*]", "numeric index"},
		{"(b -> c)[*] -> a", "numeric index"},
		{"a -> (b -> c -> d)[0]", "single connection"},
		{"(b -> c -> d)[0] -> a", "single connection"},
		{"a -> (b -> *)[0]", "wildcard"},
		{"a -> (b -* c)[0]", "wildcard"},
		{"a -> (b --*c)[0]", "wildcard"},
		{"a -> *.(b -> c)[0]", "wildcard"},
		{"a -> (b -> c)[-1]", "nonnegative"},
		{"a -> (b -> (c -> d)[0])[0]", "itself has a connection endpoint"},
		{"((a -> b)[0] -> c)[0] -> d", "itself has a connection endpoint"},
		{"a -> (b -> c)[0].style", "unexpected text"},
	} {
		t.Run(tc.src, func(t *testing.T) {
			tree, err := d2parser.Parse("test.d2", strings.NewReader(tc.src+"; next"), nil)
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("want %q, got %v", tc.message, err)
			}
			last := tree.Nodes[len(tree.Nodes)-1].MapKey
			if last == nil || last.Key == nil || last.Key.StringIDA()[0] != "next" {
				t.Fatal("did not recover at the next entry")
			}
		})
	}
	if _, err := d2parser.ParseMapKey(strings.Repeat("(", 50000)); err == nil {
		t.Fatal("accepted unbounded nested edge references")
	}
}

func TestBareLeftArrowComparisonKey(t *testing.T) {
	for _, tc := range []struct{ input, key string }{
		{"a < (b)[0]", "a < (b)[0]"},
		{"x < (a) < (b)[0]", "x < (a) < (b)[0]"},
		{"p < (limit)[i]", "p < (limit)[i]"},
		{"prod < (rate): f(x)[0]", "prod < (rate)"},
		{"prod < (rate) # f(x)[0]", "prod < (rate)"},
		{"prod < (rate): 10 {style.fill: red}", "prod < (rate)"},
		{"time < (limit) [0]: 12", "time < (limit) [0]"},
		{"x < (a) + (b)[0]", "x < (a) + (b)[0]"},
	} {
		m, err := d2parser.Parse("key.d2", strings.NewReader(tc.input+"\nnext"), nil)
		if err != nil {
			t.Errorf("%s: %v", tc.input, err)
			continue
		}
		k := m.Nodes[0].MapKey
		if len(k.Edges) != 0 || k.Key == nil || len(k.Key.Path) != 1 || k.Key.StringIDA()[0] != tc.key || m.Nodes[len(m.Nodes)-1].MapKey.Key.StringIDA()[0] != "next" {
			t.Errorf("misparsed comparison key %q", tc.input)
		}
	}
}
