package xsort

import "sort"

// SharedFunc has the ordering of Func but shares package sort's algorithm
// across element types even in native builds. Use it for infrequent sorts
// of distinct record types where a specialized sorter costs more binary
// space than the speedup warrants.
func SharedFunc[S ~[]E, E any](s S, compare func(a, b E) int) {
	if len(s) > 1 {
		sort.Slice(s, func(i, j int) bool { return compare(s[i], s[j]) < 0 })
	}
}

// SharedStableFunc is the stable counterpart of SharedFunc.
func SharedStableFunc[S ~[]E, E any](s S, compare func(a, b E) int) {
	if len(s) > 1 {
		sort.SliceStable(s, func(i, j int) bool { return compare(s[i], s[j]) < 0 })
	}
}
