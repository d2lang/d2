// Package boardpath resolves render targets in both compiler and renderer trees.
package boardpath

import "strings"

// Resolve finds a board and its fully qualified path. Unqualified names prefer
// layers, then scenarios, then steps. A board may itself be named "layers",
// "scenarios" or "steps", so namespace lookup can fall back to a name.
func Resolve[T any](board *T, path []string, fields func(*T) (name string, layers, scenarios, steps []*T)) (*T, []string) {
	var resolved []string
	for len(path) > 0 {
		name, layers, scenarios, steps := fields(board)
		child := func(kind, name string) (*T, string) {
			for _, group := range [...]struct {
				kind   string
				boards []*T
			}{{"layers", layers}, {"scenarios", scenarios}, {"steps", steps}} {
				if kind != "" && kind != group.kind {
					continue
				}
				for _, b := range group.boards {
					if n, _, _, _ := fields(b); strings.EqualFold(n, name) {
						return b, group.kind
					}
				}
			}
			return nil, ""
		}
		var next *T
		var kind string
		consumed := 1
		if len(path) >= 2 {
			switch namespace := strings.ToLower(path[0]); namespace {
			case "layers", "scenarios", "steps":
				next, kind = child(namespace, path[1])
				consumed = 2
			}
		}
		if next == nil {
			next, kind = child("", path[0])
			consumed = 1
		}
		if next == nil {
			// Accept a redundant final name only if it cannot select a child.
			if len(path) == 1 && strings.EqualFold(name, path[0]) {
				break
			}
			return nil, nil
		}
		// Links and output paths use the name as declared, even for an alias.
		declared, _, _, _ := fields(next)
		resolved = append(resolved, kind, declared)
		board, path = next, path[consumed:]
	}
	return board, resolved
}
