package d2cli

import (
	"context"
	"fmt"
	"runtime/debug"

	"github.com/d2lang/util-go/xmain"
)

// IssueURL is where users can report bugs in D2.
const IssueURL = "https://github.com/d2lang/d2/issues"

// RunWithCrashReport runs run and reports a panic with a stack trace and a
// link to the D2 issue tracker. The returned error makes the CLI exit
// non-zero after the report is printed.
func RunWithCrashReport(ctx context.Context, ms *xmain.State, run func(context.Context, *xmain.State) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(ms.Stderr, "d2: internal error: %v\n\nThis is a bug in D2. Please report it at %s\n\n%s\n", r, IssueURL, debug.Stack())
			err = xmain.ExitError{Code: 1}
		}
	}()
	return run(ctx, ms)
}
