package d2format_test

import (
	"testing"

	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
)

func TestConnectionEndpointFormatting(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"x->(a->b)[ 01 ]:label", "x -> (a -> b)[1]: label"},
		{"net.(a->b)[0]--c", "net.(a -> b)[0] -- c"},
		{"(a->b)[0]->(c->d)[1]", "(a -> b)[0] -> (c -> d)[1]"},
		{"a->(b->c)[0]->d", "a -> (b -> c)[0] -> d"},
		{"((a->b)[0]->(c->d)[1])[2].style.stroke:red", "((a -> b)[0] -> (c -> d)[1])[2].style.stroke: red"},
		{`"(x -> y)[0]"->("a.b" -- send())[0]`, `"(x -> y)[0]" -> ("a.b" -- send())[0]`},
	} {
		t.Run(tc.input, func(t *testing.T) {
			key, err := d2parser.ParseMapKey(tc.input)
			if err != nil {
				t.Fatal(err)
			}
			got := d2format.Format(key)
			if got != tc.want {
				t.Fatalf("formatted %q, want %q", got, tc.want)
			}
			again, err := d2parser.ParseMapKey(got)
			if err != nil || !again.Equals(key) {
				t.Fatalf("did not round-trip: %+v, %v", again, err)
			}
		})
	}
}

func TestConnectionEndpointFamily(t *testing.T) {
	a, _ := d2parser.ParseMapKey("x -> net.(a -> b)[1]")
	for _, tc := range []struct {
		src   string
		match bool
	}{
		{"net.(B <- A)[1] <- X", true},
		{"x -> net.(a -> b)[0]", false},
		{"x -> net.(b -> a)[1]", false},
		{"x -> (a -> b)[1]", false},
		{`x -> net."(a -> b)[1]"`, false},
	} {
		b, err := d2parser.ParseMapKey(tc.src)
		if err != nil {
			t.Fatal(err)
		}
		if a.SameEdgeFamily(b) != tc.match {
			t.Fatalf("wrong match for %s", tc.src)
		}
	}
}
