package routing

import (
	"errors"
	"fmt"
	"testing"
)

func TestIsResourceLimit(t *testing.T) {
	// As a layout reports it: every seed's error, joined.
	seeds := func(err error) error {
		return fmt.Errorf("all TALA seed attempts failed: %w", errors.Join(fmt.Errorf("seed 1: %w", err), fmt.Errorf("seed 2: %w", err)))
	}
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"OVG size", seeds(fmt.Errorf("%w: node count %d exceeds limit %d", errOVGResourceLimit, maxOVGNodes+1, maxOVGNodes)), true},
		{"route search", seeds(fmt.Errorf("%w: TALA EdgeRouting flavor TopDownLeftRight work exceeds limit %d", errRouteSearchWorkLimit, maxRouteSearchWorkUnits)), true},
		{"route stage", seeds(fmt.Errorf("%w: TALA sibling fans work exceeds limit 1", errRouteStageWorkLimit)), true},
		{"something else", seeds(errors.New("TALA seed layout failed due to an internal invariant")), false},
		{"no error", nil, false},
	} {
		if got := IsResourceLimit(tc.err); got != tc.want {
			t.Errorf("%s: IsResourceLimit = %v, want %v", tc.name, got, tc.want)
		}
	}
}
