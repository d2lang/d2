package hierarchy

import "context"

type medianPlacesKey struct{}

type medianPlaces struct {
	on     bool
	pulled *bool
}

// WithMedianPlaces returns a context under which PlaceBound, when on, moves a
// block whose connections to the ranks on one side ask for different places
// to their median, as far as its row has room (see pavaOptions.median), and
// sets *pulled, unless pulled is nil, when it moves one there.
func WithMedianPlaces(ctx context.Context, on bool, pulled *bool) context.Context {
	return context.WithValue(ctx, medianPlacesKey{}, medianPlaces{on, pulled})
}
