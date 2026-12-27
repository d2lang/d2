package d2cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/d2lang/util-go/xmain"
	"github.com/d2lang/util-go/xos"

	"github.com/d2lang/d2/d2compiler"
)

func TestLargeDiagram(t *testing.T) {
	t.Parallel()
	// Expand text inside vars so the rendered diagram stays small.
	source := func(copies int) string {
		return "vars: {part: " + strings.Repeat("x", 4096) + "\njoined: " + strings.Repeat("${part}", copies) + "}\nvisible\n"
	}
	for _, tc := range []struct {
		name   string
		copies int
		large  bool
		valid  bool
	}{
		{"default boundary", 256, false, true},
		{"default exceeded", 257, false, false},
		{"large boundary", 1024, true, true},
		{"large exceeded", 1025, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout bytes.Buffer
			args := []string{"d2", "validate", "--json"}
			if tc.large {
				args = append(args, "--large-diagram")
			}
			state := &xmain.TestState{
				Run:    Run,
				Args:   append(args, "-"),
				Env:    xos.NewEnv([]string{"D2_LARGE_DIAGRAM=true"}),
				Stdin:  strings.NewReader(source(tc.copies)),
				Stdout: &stdout,
			}
			state.Start(t, t.Context())
			defer state.Cleanup(t)
			err := state.Wait(t.Context())
			var report d2compiler.ValidationReport
			if e := json.Unmarshal(stdout.Bytes(), &report); e != nil {
				t.Fatalf("decoding validation output: %v (command error %v)", e, err)
			}
			if report.Valid != tc.valid || (err == nil) != tc.valid {
				t.Fatalf("report = %+v, error = %v", report, err)
			}
			if strings.Contains(stdout.String(), "--large-diagram") {
				t.Fatal("local hint leaked into JSON diagnostics")
			}
			if !tc.valid && (len(report.Diagnostics) != 1 || !strings.Contains(report.Diagnostics[0].Message, "variable substitution expansion exceeds limit")) {
				t.Fatalf("unexpected diagnostic: %+v", report.Diagnostics)
			}
		})
	}
	dir := t.TempDir()
	_, err := imageCLI(t, dir, source(257), "-")
	if err == nil || !strings.Contains(err.Error(), "expansion exceeds limit") || !strings.Contains(err.Error(), "--large-diagram") {
		t.Fatalf("default render error = %v", err)
	}
	out, err := imageCLI(t, dir, source(257), "--large-diagram", "-")
	if err != nil || !bytes.Contains(out, []byte("visible")) {
		t.Fatalf("large render returned %d bytes, error = %v", len(out), err)
	}
	_, err = imageCLI(t, dir, source(1025), "--large-diagram", "-")
	if err == nil || !strings.Contains(err.Error(), "4194304") || strings.Contains(err.Error(), "--large-diagram") {
		t.Fatalf("over-limit render suggested the same flag again: %v", err)
	}
}

func TestLargeDiagramKeepsEdgeLimit(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	for i := range 33 {
		fmt.Fprintf(&src, "node%d\n", i)
	}
	src.WriteString("* -> *\n")
	state := &xmain.TestState{
		Run:   Run,
		Args:  []string{"d2", "validate", "--large-diagram", "-"},
		Env:   xos.NewEnv(nil),
		Stdin: strings.NewReader(src.String()),
	}
	state.Start(t, t.Context())
	defer state.Cleanup(t)
	if err := state.Wait(t.Context()); err == nil || !strings.Contains(err.Error(), "edge glob expansion exceeds limit of 1024 endpoint pairs") {
		t.Fatalf("edge limit error = %v", err)
	}
}

func TestLargeDiagramLocalOnly(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"serve", "mcp", "lsp", "play"} {
		t.Run(command, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			state := &xmain.TestState{Run: Run, Args: []string{"d2", command, "--large-diagram"}, Env: xos.NewEnv(nil)}
			state.Start(t, ctx)
			defer state.Cleanup(t)
			err := state.Wait(ctx)
			var usage xmain.UsageError
			if !errors.As(err, &usage) || !strings.Contains(err.Error(), "--large-diagram") {
				t.Fatalf("expected local-only flag rejection, got %v", err)
			}
		})
	}
	_, err := imageCLI(t, t.TempDir(), "vars.d2-config.large-diagram: true\nvisible", "-")
	if err == nil || !strings.Contains(err.Error(), "not a valid config") {
		t.Fatalf("diagram enabled a local-only option: %v", err)
	}
}
