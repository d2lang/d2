package d2cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/d2lang/util-go/xmain"
	"github.com/d2lang/util-go/xos"
)

func boardGlobSource(scenarios, shapes int) string {
	var b strings.Builder
	b.WriteString("***: {style.border-radius: 5}\nscenarios: {\n")
	for s := range scenarios {
		fmt.Fprintf(&b, "  s%d: {\n", s)
		for i := range shapes {
			fmt.Fprintf(&b, "    n%d\n", i)
		}
		b.WriteString("  }\n")
	}
	b.WriteString("}\n")
	return b.String()
}

func classApplicationsSource(applications int) string {
	var b strings.Builder
	b.WriteString("classes: {\n")
	for c := range 20 {
		fmt.Fprintf(&b, "  c%d: {style.fill: red; style.stroke: blue; style.opacity: 0.5; style.border-radius: 3; style.stroke-width: 2}\n", c)
	}
	b.WriteString("}\n")
	for i := range applications {
		fmt.Fprintf(&b, "n%d.class: c%d\n", i, i%20)
	}
	return b.String()
}

func connectionArraySource(n int) string {
	var left, right []string
	for i := range n {
		left = append(left, fmt.Sprintf("a%d", i))
		right = append(right, fmt.Sprintf("b%d", i))
	}
	return "[" + strings.Join(left, "; ") + "] -> [" + strings.Join(right, "; ") + "]\n"
}

func doublingVariablesSource(levels int) string {
	var b strings.Builder
	b.WriteString("vars: {\n  v0: {a: 1}\n")
	for k := 1; k <= levels; k++ {
		fmt.Fprintf(&b, "  v%d: {...${v%d}; ...${v%d}}\n", k, k-1, k-1)
	}
	b.WriteString("}\n")
	fmt.Fprintf(&b, "out: ${v%d}\n", levels)
	return b.String()
}

func runCLI(t *testing.T, dir string, env []string, args ...string) error {
	t.Helper()
	state := &xmain.TestState{
		Run:  Run,
		Args: append([]string{"d2"}, args...),
		PWD:  dir,
		Env:  xos.NewEnv(append([]string{"PATH="}, env...)),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	state.Start(t, ctx)
	defer state.Cleanup(t)
	return state.Wait(ctx)
}

func validateCLIWithEnv(t *testing.T, source string, env []string, args ...string) error {
	t.Helper()
	dir := t.TempDir()
	input := filepath.Join(dir, "input.d2")
	if err := os.WriteFile(input, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	state := &xmain.TestState{
		Run:  Run,
		Args: append([]string{"d2", "validate"}, append(args, input)...),
		PWD:  dir,
		Env:  xos.NewEnv(append([]string{"PATH="}, env...)),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	state.Start(t, ctx)
	defer state.Cleanup(t)
	return state.Wait(ctx)
}

func TestExpansionLimitBoardGlobDefaultsAndOverrides(t *testing.T) {
	work := boardGlobSource(40, 100)
	if err := validateCLIWithEnv(t, work, nil); err == nil || !strings.Contains(err.Error(), "glob expansion exceeds limit of 65536 work units") {
		t.Fatalf("default glob limit error = %v, want default work limit", err)
	}
	if err := validateCLIWithEnv(t, work, nil, "--max-glob-expansion=1048576"); err != nil {
		t.Fatalf("--max-glob-expansion override failed: %v", err)
	}
	if err := validateCLIWithEnv(t, work, []string{"D2_MAX_GLOB_EXPANSION=1048576"}); err != nil {
		t.Fatalf("D2_MAX_GLOB_EXPANSION override failed: %v", err)
	}

	fields := boardGlobSource(60, 100)
	if err := validateCLIWithEnv(t, fields, nil, "--max-glob-expansion=16777216"); err == nil || !strings.Contains(err.Error(), "glob expansion exceeds limit of 10000 created fields") {
		t.Fatalf("raised glob work limit error = %v, want created fields limit", err)
	}
	// Boards copy their content for validation, which draws on the variable
	// expansion budget, so this diagram also needs that limit raised.
	if err := validateCLIWithEnv(t, fields, nil, "--max-glob-expansion=16777216", "--max-glob-fields=1048576"); err == nil || !strings.Contains(err.Error(), "board AST expansion exceeds limit of 65536 work units") {
		t.Fatalf("raised glob limits error = %v, want board AST expansion limit", err)
	}
	if err := validateCLIWithEnv(t, fields, nil, "--max-glob-expansion=16777216", "--max-glob-fields=1048576", "--max-variable-expansion=16777216"); err != nil {
		t.Fatalf("--max-glob-fields override failed: %v", err)
	}
	if err := validateCLIWithEnv(t, fields, []string{"D2_MAX_GLOB_EXPANSION=16777216", "D2_MAX_GLOB_FIELDS=1048576", "D2_MAX_VARIABLE_EXPANSION=16777216"}); err != nil {
		t.Fatalf("D2_MAX_GLOB_FIELDS override failed: %v", err)
	}
}

func TestExpansionLimitVariableAndClassBudgets(t *testing.T) {
	subst := doublingVariablesSource(16)
	if err := validateCLIWithEnv(t, subst, nil); err == nil || !strings.Contains(err.Error(), "variable substitution expansion exceeds limit of 65536 work units") {
		t.Fatalf("default substitution limit error = %v, want default limit", err)
	}
	if err := validateCLIWithEnv(t, subst, nil, "--max-variable-expansion=1000000"); err != nil {
		t.Fatalf("--max-variable-expansion override failed: %v", err)
	}
	if err := validateCLIWithEnv(t, subst, []string{"D2_MAX_VARIABLE_EXPANSION=1000000"}); err != nil {
		t.Fatalf("D2_MAX_VARIABLE_EXPANSION override failed: %v", err)
	}

	// A positive value is one shared cap, so it can lower the separate
	// default allowance for class applications.
	classes := classApplicationsSource(2000)
	if err := validateCLIWithEnv(t, classes, nil); err != nil {
		t.Fatalf("default class budget rejected the diagram: %v", err)
	}
	if err := validateCLIWithEnv(t, classes, nil, "--max-variable-expansion=100000"); err == nil || !strings.Contains(err.Error(), "variable substitution expansion exceeds limit of 100000 work units") {
		t.Fatalf("shared limit error = %v, want shared limit of 100000", err)
	}

	many := classApplicationsSource(12000)
	if err := validateCLIWithEnv(t, many, nil); err == nil || !strings.Contains(err.Error(), "import and class expansion exceeds limit of 1048576 work units") {
		t.Fatalf("default import and class limit error = %v, want default limit", err)
	}
	if err := validateCLIWithEnv(t, many, nil, "--max-variable-expansion=2097152"); err != nil {
		t.Fatalf("raised shared limit failed: %v", err)
	}
}

func TestExpansionLimitRenderAndEdgeFlags(t *testing.T) {
	for _, tc := range []struct {
		name    string
		source  string
		env     []string
		args    []string
		wantErr string
	}{
		{"glob flag", "*.style.fill: red\na\n", nil, []string{"--max-glob-expansion=1"}, "glob expansion exceeds limit of 1 work units"},
		{"glob env", "*.style.fill: red\na\n", []string{"D2_MAX_GLOB_EXPANSION=1"}, nil, "glob expansion exceeds limit of 1 work units"},
		{"created fields flag", "***: {a}\ns0: {\n  n0\n  n1\n}\n", nil, []string{"--max-glob-fields=1"}, "glob expansion exceeds limit of 1 created fields"},
		{"variable flag", "vars: {x: \"abcdefghij\"}\nout: ${x}\n", nil, []string{"--max-variable-expansion=5"}, "variable substitution expansion exceeds limit of 5 work units"},
		{"variable env", "vars: {x: \"abcdefghij\"}\nout: ${x}\n", []string{"D2_MAX_VARIABLE_EXPANSION=5"}, nil, "variable substitution expansion exceeds limit of 5 work units"},
		{"edge flag", connectionArraySource(40), nil, []string{"--max-edge-expansion=8"}, "connection array expansion exceeds limit of 8 endpoint pairs"},
		{"edge env", connectionArraySource(40), []string{"D2_MAX_EDGE_EXPANSION=8"}, nil, "connection array expansion exceeds limit of 8 endpoint pairs"},
		{"edge work flag", "(* -> *)[*].style.opacity: 0\na\nb\nc\n", nil, []string{"--max-edge-work=2"}, "endpoint-pair examinations"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string{}, tc.args...), "--stdout-format=svg", "-")
			if _, err := imageCLIWithEnv(t, t.TempDir(), tc.source, tc.env, args...); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
		})
	}

	if _, err := imageCLI(t, t.TempDir(), connectionArraySource(40), "--stdout-format=svg", "-"); err == nil || !strings.Contains(err.Error(), "connection array expansion exceeds limit of 1024 endpoint pairs") {
		t.Fatalf("default connection array error = %v, want default edge limit", err)
	}
	// Rendering still applies the layout engines' own graph limits, so check
	// the compiler override through validate.
	if err := validateCLIWithEnv(t, connectionArraySource(40), nil, "--max-edge-expansion=100000"); err != nil {
		t.Fatalf("--max-edge-expansion override failed: %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "boards.d2"), []byte(boardGlobSource(40, 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runCLI(t, dir, nil, "boards.d2", "boards.svg", "--max-glob-expansion=1048576"); err != nil {
		t.Fatalf("render with --max-glob-expansion failed: %v", err)
	}
}

func TestExpansionLimitFlagsRejectInvalidValues(t *testing.T) {
	var opts expansionLimitOptions
	for _, limit := range opts.limits() {
		t.Run(limit.flag, func(t *testing.T) {
			_, err := imageCLI(t, t.TempDir(), "a", "--"+limit.flag+"=-1", "--stdout-format=svg", "-")
			var usage xmain.UsageError
			if !errors.As(err, &usage) || !strings.Contains(err.Error(), "--"+limit.flag+" must be non-negative") {
				t.Fatalf("error = %v, want usage error for negative --%s", err, limit.flag)
			}
			if err := validateCLIWithEnv(t, "a", nil, "--"+limit.flag+"=-1"); err == nil || !strings.Contains(err.Error(), "--"+limit.flag+" must be non-negative") {
				t.Fatalf("validate error = %v, want usage error for negative --%s", err, limit.flag)
			}
			if err := validateCLIWithEnv(t, "a", []string{limit.env + "=-1"}); err == nil || !strings.Contains(err.Error(), "--"+limit.flag+" must be non-negative") {
				t.Fatalf("validate error = %v, want usage error for negative %s", err, limit.env)
			}
		})
	}
}

func TestExpansionLimitInvalidEnvironment(t *testing.T) {
	for _, raw := range []string{"many", "9223372036854775808"} {
		env := []string{"D2_MAX_EDGE_EXPANSION=" + raw}
		want := fmt.Sprintf("invalid environment variable D2_MAX_EDGE_EXPANSION. Expected int64. Found %q.", raw)
		cliErr := validateCLIWithEnv(t, "a", env)
		_, mcpErr := expansionLimitOptionsFromEnv(&xmain.State{Env: xos.NewEnv(env)})
		for _, err := range []error{cliErr, mcpErr} {
			var usage xmain.UsageError
			if !errors.As(err, &usage) || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want usage error containing %q", err, want)
			}
		}
	}
}

func TestExpansionLimitBindings(t *testing.T) {
	env := xos.NewEnv([]string{
		"D2_MAX_VARIABLE_EXPANSION=1", "D2_MAX_GLOB_EXPANSION=2",
		"D2_MAX_GLOB_FIELDS=3", "D2_MAX_EDGE_EXPANSION=4", "D2_MAX_EDGE_WORK=5",
	})
	ms := &xmain.State{Env: env, Opts: xmain.NewOpts(env, nil)}
	want := expansionLimitOptions{
		maxVariableExpansion: 1, maxGlobExpansion: 2, maxGlobCreatedFields: 3,
		maxEdgeExpansion: 4, maxEdgeExpansionWork: 5,
	}
	if got, err := expansionLimitOptionsFromEnv(ms); err != nil || got != want {
		t.Fatalf("environment limits = %+v, %v, want %+v", got, err, want)
	}
	if err := registerExpansionLimitFlags(ms); err != nil {
		t.Fatal(err)
	}
	if err := ms.Opts.Flags.Parse([]string{"--max-glob-fields=0", "--max-edge-work=6"}); err != nil {
		t.Fatal(err)
	}
	want.maxGlobCreatedFields = 0
	want.maxEdgeExpansionWork = 6
	if got, err := expansionLimitOptionsFromState(ms); err != nil || got != want {
		t.Fatalf("CLI limits = %+v, %v, want %+v", got, err, want)
	}
}

func TestExpansionLimitEnvForMCP(t *testing.T) {
	env := xos.NewEnv([]string{"D2_MAX_GLOB_EXPANSION=1048576", "D2_MAX_GLOB_FIELDS=7"})
	ms := &xmain.State{Name: "d2", Env: env}
	limits, err := expansionLimitOptionsFromEnv(ms)
	if err != nil {
		t.Fatal(err)
	}
	if limits.maxGlobExpansion != 1048576 || limits.maxGlobCreatedFields != 7 || limits.maxVariableExpansion != 0 {
		t.Fatalf("limits = %+v, want glob 1048576, created fields 7, variable 0", limits)
	}
	ms.Env = xos.NewEnv([]string{"D2_MAX_EDGE_EXPANSION=-3"})
	if _, err := expansionLimitOptionsFromEnv(ms); err == nil || !strings.Contains(err.Error(), "D2_MAX_EDGE_EXPANSION must be non-negative") {
		t.Fatalf("negative env error = %v", err)
	}
	ms.Env = xos.NewEnv([]string{"D2_MAX_EDGE_EXPANSION=many"})
	if _, err := expansionLimitOptionsFromEnv(ms); err == nil || !strings.Contains(err.Error(), "invalid environment variable D2_MAX_EDGE_EXPANSION") {
		t.Fatalf("invalid env error = %v", err)
	}
}
