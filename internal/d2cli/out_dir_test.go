package d2cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/d2lang/util-go/xmain"
	"github.com/d2lang/util-go/xos"
)

func writeOutDirInputs(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, source := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func runOutDirCLI(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	state := &xmain.TestState{
		Run:    Run,
		Args:   append([]string{"d2"}, args...),
		PWD:    dir,
		Stdout: &stdout,
		Stderr: &stderr,
		Env:    xos.NewEnv([]string{"PATH="}),
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	state.Start(t, ctx)
	defer state.Cleanup(t)
	err := state.Wait(ctx)
	return stderr.String(), err
}

func readOutput(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOutDirCompilesEveryInput(t *testing.T) {
	dir := t.TempDir()
	writeOutDirInputs(t, dir, map[string]string{
		"a.d2":           "a -> b\n",
		"nested/b.d2":    "b -> c\n",
		"board/index.d2": "x -> y\n",
	})
	if _, err := runOutDirCLI(t, dir, "--out-dir=gen/out", "a.d2", "nested/b.d2", "board"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.svg", "b.svg", "board.svg"} {
		if out := readOutput(t, filepath.Join(dir, "gen", "out", name)); !strings.Contains(out, "<svg") {
			t.Fatalf("%s is not an SVG", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "a.svg")); !os.IsNotExist(err) {
		t.Fatalf("--out-dir also wrote next to the input: %v", err)
	}
}

func TestOutDirOutFormat(t *testing.T) {
	dir := t.TempDir()
	writeOutDirInputs(t, dir, map[string]string{"a.d2": "alpha -> beta\n", "b.d2": "gamma\n"})
	if _, err := runOutDirCLI(t, dir, "--out-dir", "out", "--out-format", "TXT", "a.d2", "b.d2"); err != nil {
		t.Fatal(err)
	}
	if out := readOutput(t, filepath.Join(dir, "out", "a.txt")); !strings.Contains(out, "alpha") || strings.Contains(out, "<svg") {
		t.Fatalf("unexpected a.txt:\n%s", out)
	}
	if out := readOutput(t, filepath.Join(dir, "out", "b.txt")); !strings.Contains(out, "gamma") {
		t.Fatalf("unexpected b.txt:\n%s", out)
	}
}

func TestOutDirKeepsConfigPerFile(t *testing.T) {
	dir := t.TempDir()
	writeOutDirInputs(t, dir, map[string]string{
		"a.d2": "vars: {\n  d2-config: {\n    title: Alpha config title\n  }\n}\na -> b\n",
		"b.d2": "c -> d\n",
	})
	if _, err := runOutDirCLI(t, dir, "--out-dir=out", "a.d2", "b.d2"); err != nil {
		t.Fatal(err)
	}
	if out := readOutput(t, filepath.Join(dir, "out", "a.svg")); !strings.Contains(out, "Alpha config title") {
		t.Fatal("a.svg is missing its own d2-config title")
	}
	if out := readOutput(t, filepath.Join(dir, "out", "b.svg")); strings.Contains(out, "Alpha config title") {
		t.Fatal("b.svg inherited the d2-config title of a.d2")
	}
}

func TestOutDirCompilesRemainingFilesAfterError(t *testing.T) {
	dir := t.TempDir()
	writeOutDirInputs(t, dir, map[string]string{"bad.d2": "a: {\n", "good.d2": "a -> b\n"})
	stderr, err := runOutDirCLI(t, dir, "--out-dir=out", "bad.d2", "good.d2")
	if err == nil || !strings.Contains(err.Error(), "failed to compile 1 of 2 files") {
		t.Fatalf("Run() error = %v", err)
	}
	if !strings.Contains(stderr, "failed to compile bad.d2") {
		t.Fatalf("stderr does not name the failing file:\n%s", stderr)
	}
	if out := readOutput(t, filepath.Join(dir, "out", "good.svg")); !strings.Contains(out, "<svg") {
		t.Fatal("good.svg was not written")
	}
	if _, err := os.Stat(filepath.Join(dir, "out", "bad.svg")); !os.IsNotExist(err) {
		t.Fatalf("bad.svg was written: %v", err)
	}
}

func TestOutDirUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "no_inputs", args: []string{"--out-dir=out"}, want: "--out-dir requires at least one input file"},
		{name: "empty_dir", args: []string{"--out-dir=", "a.d2"}, want: "--out-dir requires a directory"},
		{name: "duplicate_names", args: []string{"--out-dir=out", "x/a.d2", "y/a.d2"}, want: "would both be written to"},
		{name: "stdin", args: []string{"--out-dir=out", "-"}, want: "--out-dir cannot read input from stdin"},
		{name: "unsupported_format", args: []string{"--out-dir=out", "--out-format=bmp", "a.d2"}, want: "bmp is not a supported format"},
		{name: "out_format_without_out_dir", args: []string{"--out-format=png", "a.d2"}, want: "--out-format requires --out-dir"},
		{name: "stdout_format", args: []string{"--out-dir=out", "--stdout-format=png", "a.d2"}, want: "use --out-format"},
		{name: "watch", args: []string{"--out-dir=out", "--watch", "a.d2"}, want: "cannot be combined with --out-dir"},
		{name: "dir_is_a_file", args: []string{"--out-dir=x/a.d2", "a.d2"}, want: "is not a directory"},
		{name: "same_file", args: []string{"--out-dir=.", "--out-format=svg", "a.svg"}, want: "input and output refer to the same file"},
		{name: "storyboard", args: []string{"--out-dir=out", "storyboard", "a.d2"}, want: "cannot be combined with d2 storyboard"},
		{name: "too_many_args_without_out_dir", args: []string{"a.d2", "x/a.d2", "y/a.d2"}, want: "too many arguments passed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeOutDirInputs(t, dir, map[string]string{"a.d2": "a\n", "a.svg": "a\n", "x/a.d2": "a\n", "y/a.d2": "a\n"})
			_, err := runOutDirCLI(t, dir, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Run() error = %v, want %q", err, tc.want)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "out")); !os.IsNotExist(statErr) {
				t.Fatalf("usage error created the output directory: %v", statErr)
			}
		})
	}
}
