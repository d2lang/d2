// Package lazyrand defers seeding a math/rand stream until its first draw.
package lazyrand

import "math/rand"

// New returns a fresh private stream identical to rand.New(rand.NewSource(seed)).
// Many containers never need to break a tie, shuffle a rank or assign an ID.
// In those cases the 607-word generator is never allocated or initialized.
func New(seed int64) *rand.Rand {
	return rand.New(&source{seed: seed})
}

type source struct {
	seed      int64
	generator rand.Source64
}

func (s *source) Seed(seed int64) {
	*s = source{seed: seed}
}

func (s *source) stream() rand.Source64 {
	if s.generator == nil {
		// math/rand.NewSource guarantees the returned Source implements Source64.
		s.generator = rand.NewSource(s.seed).(rand.Source64)
	}
	return s.generator
}

func (s *source) Int63() int64   { return s.stream().Int63() }
func (s *source) Uint64() uint64 { return s.stream().Uint64() }
