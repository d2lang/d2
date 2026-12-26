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
	"github.com/d2lang/util-go/xos"
)

func TestValidateCompilesInput(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "child.d2"), []byte("child"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, source, wantError string }{
		{"semantic_error", "a.style.opacity: 7", "opacity"},
		{"annotation_unsupported_html", `a: Box { annotation: "hello <script>alert(1)</script> world" }`, "does not support HTML element <script>"},
		{"legend_image_missing_source", "vars.d2-legend: {\n  pic: My Pic { shape: image }\n}\na", `image shape requires "shape.src" or "icon"`},
		{"legend_image_with_src", "vars.d2-legend: {\n  pic: My Pic { shape: image { src: https://example.com/a.png } }\n}\na", ""},
		{"legend_image_with_icon", "vars.d2-legend: {\n  pic: My Pic { shape: image; icon: https://example.com/a.png }\n}\na", ""},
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
		{"legacy_grid", []string{"--json"}, "grid-columns: 2\na; b", 0, 1, 0},
		{"strict_legacy_grid", []string{"--json", "--max-warnings=0"}, "grid-rows: 1\na; b", 1, 1, 0},
		{"strict_grid", []string{"--json", "--max-warnings=0"}, "layout: grid {columns: 2; gap: 8}\na; b", 0, 0, 0},
		{"legacy_grid_and_error", []string{"--json"}, "grid-columns: 2\na.style.opacity: 7", 1, 1, 1},
		{"legacy_sequence", []string{"--json"}, "shape: sequence_diagram\na -> b", 0, 1, 0},
		{"strict_legacy_sequence", []string{"--json", "--max-warnings=0"}, "shape: sequence_diagram\na -> b", 1, 1, 0},
		{"strict_modern_sequence", []string{"--json", "--max-warnings=0"}, "layout: sequence\na -> b", 0, 0, 0},
		{"deprecated_sql_table_and_constraints", []string{"--json"}, "t: {shape: sql_table; id: int {constraint: primary_key}; ref: int {constraint: foreign_key}}\nb.shape: stored_data", 0, 4, 0},
		{"strict_deprecated_shape", []string{"--json", "--max-warnings=0"}, "b.shape: stored_data", 1, 1, 0},
		{"strict_canonical_shapes_and_constraints", []string{"--json", "--max-warnings=0"}, "t: {shape: sql-table; id: int {constraint: primary-key}; ref: int {constraint: foreign-key}}\nb.shape: stored-data", 0, 0, 0},
		{"deprecated_theme_config_keys", []string{"--json"}, "vars: {d2-config: {theme-id: Terminal; dark-theme-id: 200}}\na -> b", 0, 2, 0},
		{"strict_deprecated_theme_config_key", []string{"--json", "--max-warnings=0"}, "vars.d2-config.theme-id: 200\na -> b", 1, 1, 0},
		{"strict_canonical_theme_config_keys", []string{"--json", "--max-warnings=0"}, "vars: {d2-config: {theme: Terminal; dark-theme: 200}}\na -> b", 0, 0, 0},
		{"cli_layout_override", []string{"--json", "--layout=elk"}, "vars.d2-config.layout-engine: tala\na.elk-layer-constraint: first\na -> b", 0, 0, 0},
		{"cli_layout_only", []string{"--json", "--layout=tala"}, "a.elk-layer-constraint: first\na -> b", 0, 1, 0},
		{"source_error", []string{"--json"}, "a.style.opacity: 7", 1, 0, 1},
		{"annotation_html_error", []string{"--json"}, `a: Box { annotation: "hello <script>alert(1)</script> world" }`, 1, 0, 1},
		{"legend_image_error", []string{"--json"}, "vars.d2-legend: {\n  pic: My Pic { shape: image }\n}\na", 1, 0, 1},
		{"source_warning_and_error", []string{"--json"}, "bad.style.opacity: 7\n*: {&shape: oval; !&shape: oval; style.fill: gold}", 1, 1, 1},
		{"optional_off", []string{"--json"}, "a.style.fill: red\na.style.fill: gold\nnever*.style.stroke: red", 0, 0, 0},
		{"two_optional", []string{"--json", "--warn", "unmatched-glob", "--warn=overwritten-style"}, "a.style.fill: red\na.style.fill: gold\nnever*.style.stroke: red", 0, 2, 0},
		{"quiet", []string{"--json", "--max-warnings=0"}, "a -> b: docs {style.font-color: red}", 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "cli_layout_override" && !elkEnabled {
				t.Skip("elk layout disabled")
			}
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

func TestValidateLayoutOptions(t *testing.T) {
	const (
		elkSource   = "vars.d2-config.layout-engine: elk\na.elk-layer-constraint: first\na -> b"
		talaSource  = "vars.d2-config.layout-engine: tala\na.elk-layer-constraint: first\na -> b"
		plainSource = "a.elk-layer-constraint: first\na -> b"
	)
	for _, tc := range []struct {
		name     string
		args     []string
		env      []string
		input    string
		wantWarn int
		enabled  bool
		wantBad  string
	}{
		{"flag_elk", []string{"validate", "--json", "--layout=elk"}, nil, talaSource, 0, elkEnabled, "elk"},
		{"flag_elk_upper", []string{"validate", "--json", "--layout=ELK"}, nil, talaSource, 0, elkEnabled, "ELK"},
		{"flag_tala", []string{"validate", "--json", "--layout=tala"}, nil, talaSource, 1, true, ""},
		{"flag_tala_mixed", []string{"validate", "--json", "--layout=TaLa"}, nil, talaSource, 1, true, ""},
		{"flag_before_validate_tala", []string{"--layout=tala", "validate", "--json"}, nil, talaSource, 1, true, ""},
		{"env_elk_upper", []string{"validate", "--json"}, []string{"D2_LAYOUT=ELK"}, talaSource, 0, elkEnabled, "ELK"},
		{"env_tala", []string{"validate", "--json"}, []string{"D2_LAYOUT=tala"}, talaSource, 1, true, ""},
		{"flag_overrides_invalid_env", []string{"validate", "--json", "--layout=tala"}, []string{"D2_LAYOUT=dagree"}, talaSource, 1, true, ""},
		{"empty_env_uses_source_tala", []string{"validate", "--json"}, []string{"D2_LAYOUT="}, talaSource, 1, true, ""},
		{"empty_env_omitted_source", []string{"validate", "--json"}, []string{"D2_LAYOUT="}, plainSource, 1, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout bytes.Buffer
			args := append([]string{"d2"}, tc.args...)
			state := &xmain.TestState{
				Run:    Run,
				Env:    xos.NewEnv(tc.env),
				Args:   append(args, "-"),
				PWD:    t.TempDir(),
				Stdin:  strings.NewReader(tc.input),
				Stdout: &stdout,
			}
			state.Start(t, t.Context())
			defer state.Cleanup(t)
			err := state.Wait(t.Context())
			if !tc.enabled {
				var usage xmain.UsageError
				if !errors.As(err, &usage) {
					t.Fatalf("expected usage error for disabled layout, got %v", err)
				}
				want := `D2_LAYOUT "` + tc.wantBad + `" is not a supported built-in layout engine`
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %q, want substring %q", err.Error(), want)
				}
				if stdout.Len() != 0 {
					t.Fatalf("expected empty stdout for disabled layout, got %q", stdout.String())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			var report d2compiler.ValidationReport
			if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			if !report.Valid || report.WarningCount != tc.wantWarn {
				t.Fatalf("got valid=%v warnings=%d, want valid=true warnings=%d (report: %s)", report.Valid, report.WarningCount, tc.wantWarn, stdout.Bytes())
			}
			if tc.wantWarn == 1 && (len(report.Diagnostics) != 1 || report.Diagnostics[0].Code != "elk-constraint-with-tala") {
				t.Fatalf("expected elk-constraint-with-tala diagnostic, got %+v", report.Diagnostics)
			}
		})
	}
}

func TestValidateInvalidLayout(t *testing.T) {
	const input = "a.elk-layer-constraint: first\na -> b"
	for _, tc := range []struct {
		name    string
		args    []string
		env     []string
		wantBad string
	}{
		{"flag_typo", []string{"validate", "--layout=dagree"}, nil, "dagree"},
		{"flag_before_validate_typo", []string{"--layout=dagree", "validate"}, nil, "dagree"},
		{"short_flag_typo", []string{"validate", "-l", "dagree"}, nil, "dagree"},
		{"json_flag_typo", []string{"validate", "--json", "--layout=dagree"}, nil, "dagree"},
		{"flag_empty", []string{"validate", "--layout="}, nil, ""},
		{"flag_whitespace", []string{"validate", "--layout= dagre "}, nil, " dagre "},
		{"flag_external", []string{"validate", "--layout=external"}, nil, "external"},
		{"env_typo", []string{"validate"}, []string{"D2_LAYOUT=dagree"}, "dagree"},
		{"env_whitespace_only", []string{"validate"}, []string{"D2_LAYOUT= "}, " "},
		{"env_whitespace_padded", []string{"validate"}, []string{"D2_LAYOUT= dagre "}, " dagre "},
		{"json_env_typo", []string{"validate", "--json"}, []string{"D2_LAYOUT=dagree"}, "dagree"},
		{"flag_typo_overrides_valid_env", []string{"validate", "--layout=dagree"}, []string{"D2_LAYOUT=tala"}, "dagree"},
		{"flag_empty_overrides_valid_env", []string{"validate", "--layout="}, []string{"D2_LAYOUT=tala"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout bytes.Buffer
			args := append([]string{"d2"}, tc.args...)
			state := &xmain.TestState{
				Run:    Run,
				Env:    xos.NewEnv(tc.env),
				Args:   append(args, "-"),
				PWD:    t.TempDir(),
				Stdin:  strings.NewReader(input),
				Stdout: &stdout,
			}
			state.Start(t, t.Context())
			defer state.Cleanup(t)
			err := state.Wait(t.Context())
			var usage xmain.UsageError
			if !errors.As(err, &usage) {
				t.Fatalf("expected usage error, got %v", err)
			}
			want := `D2_LAYOUT "` + tc.wantBad + `" is not a supported built-in layout engine`
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), want)
			}
			if stdout.Len() != 0 {
				t.Fatalf("expected empty stdout on invalid layout, got %q", stdout.String())
			}
		})
	}
}

func TestValidateRetiredDagreLayout(t *testing.T) {
	const input = "a -> b"
	for _, tc := range []struct {
		name string
		args []string
		env  []string
	}{
		{"flag_dagre", []string{"validate", "--layout=dagre"}, nil},
		{"flag_dagre_mixed_case", []string{"validate", "--layout=DaGrE"}, nil},
		{"env_dagre", []string{"validate"}, []string{"D2_LAYOUT=dagre"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout bytes.Buffer
			args := append([]string{"d2"}, tc.args...)
			state := &xmain.TestState{
				Run:    Run,
				Env:    xos.NewEnv(tc.env),
				Args:   append(args, "-"),
				PWD:    t.TempDir(),
				Stdin:  strings.NewReader(input),
				Stdout: &stdout,
			}
			state.Start(t, t.Context())
			defer state.Cleanup(t)
			err := state.Wait(t.Context())
			var usage xmain.UsageError
			if !errors.As(err, &usage) {
				t.Fatalf("expected usage error, got %v", err)
			}
			if !strings.Contains(err.Error(), "dagre is deprecated, use tala instead") {
				t.Fatalf("error = %q, want deprecated-dagre migration message", err.Error())
			}
			if stdout.Len() != 0 {
				t.Fatalf("expected empty stdout on retired layout, got %q", stdout.String())
			}
		})
	}
}
