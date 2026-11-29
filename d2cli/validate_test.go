package d2cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/util-go/xmain"
)

func TestValidateCompilesInput(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "child.d2"), []byte("child"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, source, wantError string }{
		{"semantic_error", "a.style.opacity: 7", "opacity"},
		{"valid_import", "...@child", ""},
		{"missing_import", "...@missing", "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".d2")
			if err := os.WriteFile(path, []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout bytes.Buffer
			state := &xmain.TestState{Run: Run, Args: []string{"d2", "validate", path}, PWD: dir, Stdout: &stdout}
			state.Start(t, t.Context())
			defer state.Cleanup(t)
			err := state.Wait(t.Context())
			if tc.wantError == "" {
				if err != nil || !strings.Contains(stdout.String(), "is valid D2") {
					t.Fatalf("validation: %v, output %q", err, stdout.String())
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) || stdout.Len() != 0 {
				t.Fatalf("validation: %v, output %q", err, stdout.String())
			}
		})
	}
}

func TestValidateWarningChannel(t *testing.T) {
	const color = "a -> b: docs {link: ./guide; style.font-color: red}"
	for _, tc := range []struct {
		name                   string
		args                   []string
		input                  string
		wantCode               int
		warnings, sourceErrors int
	}{
		{"human", nil, color, 0, 1, 0},
		{"maximum_exceeded", []string{"--max-warnings", "0"}, color, 1, 1, 0},
		{"json_below_limit", []string{"--json", "--max-warnings=1"}, color, 0, 1, 0},
		{"json_above_limit", []string{"--json", "--max-warnings=0"}, color, 1, 1, 0},
		{"legacy_sequence", []string{"--json"}, "shape: sequence_diagram\na -> b", 0, 1, 0},
		{"strict_legacy_sequence", []string{"--json", "--max-warnings=0"}, "shape: sequence_diagram\na -> b", 1, 1, 0},
		{"strict_modern_sequence", []string{"--json", "--max-warnings=0"}, "shape: sequence-diagram\na -> b", 0, 0, 0},
		{"cli_layout_override", []string{"--json", "--layout=elk"}, "vars.d2-config.layout-engine: dagre\na.elk-layer-constraint: first\na -> b", 0, 0, 0},
		{"cli_layout_only", []string{"--json", "--layout=dagre"}, "a.elk-layer-constraint: first\na -> b", 0, 1, 0},
		{"source_error", []string{"--json"}, "a.style.opacity: 7", 1, 0, 1},
		{"source_warning_and_error", []string{"--json"}, "bad.style.opacity: 7\n*: {&shape: oval; !&shape: oval; style.fill: gold}", 1, 1, 1},
		{"optional_off", []string{"--json"}, "a.style.fill: red\na.style.fill: gold\nnever*.style.stroke: red", 0, 0, 0},
		{"two_optional", []string{"--json", "--warn", "unmatched-glob", "--warn=overwritten-style"}, "a.style.fill: red\na.style.fill: gold\nnever*.style.stroke: red", 0, 2, 0},
		{"quiet", []string{"--json", "--max-warnings=0"}, "a -> b: docs {style.font-color: red}", 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"d2", "validate"}, tc.args...)
			state := &xmain.TestState{Run: Run, Args: append(args, "-"), PWD: t.TempDir(),
				Stdin: strings.NewReader(tc.input), Stdout: &stdout, Stderr: &stderr}
			state.Start(t, t.Context())
			defer state.Cleanup(t)
			err := state.Wait(t.Context())
			if tc.wantCode != 0 {
				var exit xmain.ExitError
				if !errors.As(err, &exit) || exit.Code != tc.wantCode {
					t.Fatalf("exit = %v; want status %d", err, tc.wantCode)
				}
			} else if err != nil {
				t.Fatal(err)
			}

			if len(tc.args) == 0 || tc.args[0] != "--json" {
				if !strings.Contains(stderr.String(), "[linked-edge-font-color]") ||
					strings.Contains(stdout.String(), "is valid D2") != (tc.wantCode == 0) {
					t.Fatalf("stdout = %q, stderr = %q", stdout.String(), stderr.String())
				}
				return
			}
			var report d2compiler.ValidationReport
			if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			if report.Version != "1.0" || report.Valid != (tc.sourceErrors == 0) || report.WarningCount != tc.warnings ||
				report.ErrorCount != tc.sourceErrors || len(report.Diagnostics) != tc.warnings+tc.sourceErrors {
				t.Errorf("unexpected report: %s", stdout.Bytes())
			}
			var warnings int
			for _, d := range report.Diagnostics {
				if d.File != "-" || d.Line < 1 || d.Column < 1 || d.EndColumn <= d.Column {
					t.Errorf("bad source location: %+v", d)
				}
				switch d.Severity {
				case "warning":
					warnings++
					if d.Code == "" {
						t.Errorf("missing warning code: %+v", d)
					}
				case "error":
				default:
					t.Errorf("invalid severity: %+v", d)
				}
			}
			if warnings != tc.warnings {
				t.Errorf("got %d warning diagnostics, want %d", warnings, tc.warnings)
			}
		})
	}
}

func TestValidateWarningOptions(t *testing.T) {
	for _, args := range [][]string{
		{"validate", "--warn", "missing-rule", "-"},
		{"validate", "--max-warnings", "-1", "-"},
		{"validate", "one.d2", "two.d2"},
		{"fmt", "--warn", "unmatched-glob", "-"},
	} {
		state := &xmain.TestState{Run: Run, Args: append([]string{"d2"}, args...), PWD: t.TempDir()}
		state.Start(t, t.Context())
		err := state.Wait(t.Context())
		state.Cleanup(t)
		var usage xmain.UsageError
		if !errors.As(err, &usage) {
			t.Errorf("args %v: expected usage error, got %v", args, err)
		}
	}
}
