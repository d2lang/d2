package d2cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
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

func TestOutDirOutFormatJSON(t *testing.T) {
	dir := t.TempDir()
	writeOutDirInputs(t, dir, map[string]string{"a.d2": "alpha -> beta\n"})
	if _, err := runOutDirCLI(t, dir, "--out-dir=out", "--out-format=json", "a.d2"); err != nil {
		t.Fatal(err)
	}
	if out := readOutput(t, filepath.Join(dir, "out", "a.json")); !json.Valid([]byte(out)) || !strings.Contains(out, "alpha") {
		t.Fatalf("unexpected a.json:\n%s", out)
	}
}

func TestOutDirNamesDirectoryInputsInFull(t *testing.T) {
	dir := t.TempDir()
	writeOutDirInputs(t, dir, map[string]string{
		"site.v1/index.d2": "v1\n",
		"site.v2/index.d2": "v2\n",
	})
	if _, err := runOutDirCLI(t, dir, "--out-dir=out", "site.v1", "site.v2/"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"site.v1.svg", "site.v2.svg"} {
		if out := readOutput(t, filepath.Join(dir, "out", name)); !strings.Contains(out, "<svg") {
			t.Fatalf("%s is not an SVG", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "out", "site.svg")); !os.IsNotExist(err) {
		t.Fatalf("directory input lost its suffix: %v", err)
	}
}

// snapshotTree records every file, directory and symlink under dir.
func snapshotTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	tree := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			tree[rel] = "symlink:" + target
		case d.IsDir():
			tree[rel] = "dir"
		default:
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			tree[rel] = "file:" + string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func TestOutDirRejectsCollidingBatchBeforeWriting(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		links map[string]string
		args  []string
		want  string
	}{
		{
			// Equivalent names on a case-insensitive volume.
			name:  "case_fold",
			files: map[string]string{"x/A.d2": "upper\n", "y/a.d2": "lower\n", "out/a.svg": "existing\n"},
			args:  []string{"--out-dir=out", "x/A.d2", "y/a.d2"},
			want:  "would both be written to",
		},
		{
			// NFC and NFD spellings of the same name.
			name:  "unicode_normalization",
			files: map[string]string{"x/caf\u00e9.d2": "nfc\n", "y/cafe\u0301.d2": "nfd\n"},
			args:  []string{"--out-dir=out", "x/caf\u00e9.d2", "y/cafe\u0301.d2"},
			want:  "would both be written to",
		},
		{
			// A directory keeps its suffix, so site.v1/ and site.v1.d2 both
			// map to site.v1.svg.
			name:  "directory_suffix",
			files: map[string]string{"site.v1/index.d2": "dir\n", "site.v1.d2": "file\n", "out/site.v1.svg": "existing\n"},
			args:  []string{"--out-dir=out", "site.v1.d2", "site.v1"},
			want:  "would both be written to",
		},
		{
			// src/two.d2 is a symlink to out/one.svg, the output of src/one.d2.
			name:  "input_symlink_to_output",
			files: map[string]string{"src/one.d2": "one\n", "out/one.svg": "two -> source\n"},
			links: map[string]string{"src/two.d2": filepath.Join("..", "out", "one.svg")},
			args:  []string{"--out-dir=out", "src/one.d2", "src/two.d2"},
			want:  "would overwrite input",
		},
		{
			// out/two.svg is a symlink to src/one.d2 and the writer follows it.
			name:  "output_symlink_to_input",
			files: map[string]string{"src/one.d2": "one\n", "src/two.d2": "two\n"},
			links: map[string]string{"out/two.svg": filepath.Join("..", "src", "one.d2")},
			args:  []string{"--out-dir=out", "src/one.d2", "src/two.d2"},
			want:  "would overwrite input",
		},
		{
			// out/a.svg is a dangling symlink to out/b.svg, the output of b.d2.
			name:  "output_symlink_to_output",
			files: map[string]string{"a.d2": "a\n", "b.d2": "b\n"},
			links: map[string]string{"out/a.svg": "b.svg"},
			args:  []string{"--out-dir=out", "a.d2", "b.d2"},
			want:  "would both be written to",
		},
		{
			// x.svg.d2 writes multiple boards into out/x.svg/, where x.d2
			// writes its single file.
			name:  "board_directory",
			files: map[string]string{"x.d2": "x\n", "x.svg.d2": "layers: {l: {a}}\n"},
			args:  []string{"--out-dir=out", "x.d2", "x.svg.d2"},
			want:  "would both be written to",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeOutDirInputs(t, dir, tc.files)
			for link, target := range tc.links {
				symlinkOrSkip(t, target, filepath.Join(dir, link))
			}
			before := snapshotTree(t, dir)
			_, err := runOutDirCLI(t, dir, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Run() error = %v, want %q", err, tc.want)
			}
			after := snapshotTree(t, dir)
			for path, entry := range before {
				if after[path] != entry {
					t.Errorf("%s changed: %q -> %q", path, entry, after[path])
				}
			}
			for path, entry := range after {
				if _, ok := before[path]; !ok {
					t.Errorf("rejected batch created %s (%q)", path, entry)
				}
			}
		})
	}
}
