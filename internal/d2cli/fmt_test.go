package d2cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/d2lang/util-go/xmain"
)

func TestFmtStdin(t *testing.T) {
	for _, tc := range []struct {
		name, input, output, diagnostic string
		flags                           []string
	}{
		{name: "unchanged", input: "client -> api\n", output: "client -> api\n"},
		{name: "changed", input: "client->api\n", output: "client -> api\n"},
		{name: "replaces dagre layout", input: "vars.d2-config.layout-engine: dagre\nclient -> api\n", output: "vars.d2-config.layout-engine: tala\nclient -> api\n"},
		{name: "check dagre layout", input: "vars.d2-config.layout-engine: dagre\n", flags: []string{"--check"}, diagnostic: "found 1 unformatted file"},
		{name: "empty"},
		{name: "invalid", input: "client ->\n", diagnostic: "connection missing destination"},
		{name: "check unchanged", input: "client -> api\n", flags: []string{"--check"}},
		{name: "check changed", input: "client->api\n", flags: []string{"--check"}, diagnostic: "found 1 unformatted file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string{}, tc.flags...), "-")
			stdout, err := runFmt(t, t.TempDir(), tc.input, args...)
			if tc.diagnostic == "" && err != nil {
				t.Fatal(err)
			}
			if tc.diagnostic != "" && (err == nil || !strings.Contains(err.Error(), tc.diagnostic)) {
				t.Fatalf("error = %v, want %q", err, tc.diagnostic)
			}
			if stdout != tc.output {
				t.Fatalf("stdout = %q, want %q", stdout, tc.output)
			}
		})
	}
}

func TestFmtMarkdownCLI(t *testing.T) {
	const input = "# Diagram\n\n- Request path:\n\n  ```d2\n  client->api\n  ```\n\n```sh\nclient->api\n```\n"
	const formatted = "# Diagram\n\n- Request path:\n\n  ```d2\n  client -> api\n  ```\n\n```sh\nclient->api\n```\n"
	directory := t.TempDir()
	const name = "README.md"
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	assertFile := func(want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("README.md = %q, want %q", got, want)
		}
	}

	preview, err := runFmt(t, directory, "", "--diff", name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(preview, "--- a/README.md\n+++ b/README.md\n@@") ||
		!strings.Contains(preview, "-  client->api\n+  client -> api\n") {
		t.Fatalf("unexpected unified diff:\n%s", preview)
	}
	assertFile(input)

	stdout, err := runFmt(t, directory, "", "--check", "--diff", name)
	if err == nil || !strings.Contains(err.Error(), "found 1 unformatted file") {
		t.Fatalf("error = %v, want an unformatted file error", err)
	}
	if stdout != preview {
		t.Fatalf("--check --diff output = %q, want %q", stdout, preview)
	}
	assertFile(input)

	if stdout, err := runFmt(t, directory, "", name); err != nil || stdout != "" {
		t.Fatalf("format result = (%q, %v), want no output or error", stdout, err)
	}
	assertFile(formatted)

	if stdout, err := runFmt(t, directory, "", "--check", "--diff", name); err != nil || stdout != "" {
		t.Fatalf("post-format check = (%q, %v), want no output or error", stdout, err)
	}

	const invalid = "```d2\na->b\n```\n\n> ```d2\n> client ->\n> ```\n"
	if err := os.WriteFile(path, []byte(invalid), 0o600); err != nil {
		t.Fatal(err)
	}
	if stdout, err := runFmt(t, directory, "", name); err == nil || !strings.Contains(err.Error(), "README.md:6:3: connection missing destination") || stdout != "" {
		t.Fatalf("invalid input result = (%q, %v), want a diagnostic at README.md:6:3", stdout, err)
	}
	assertFile(invalid)
}

func runFmt(t *testing.T, directory, input string, args ...string) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	state := &xmain.TestState{
		Run:    Run,
		Args:   append([]string{"d2", "fmt"}, args...),
		PWD:    directory,
		Stdin:  strings.NewReader(input),
		Stdout: &stdout,
	}
	state.Start(t, t.Context())
	defer state.Cleanup(t)
	waitCtx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	err := state.Wait(waitCtx)
	return stdout.String(), err
}

func TestFmtHonorsCanceledContextBeforeWriting(t *testing.T) {
	directory := t.TempDir()
	inputPath := filepath.Join(directory, "input.d2")
	input := []byte("x:{y}\n")
	if err := os.WriteFile(inputPath, input, 0o600); err != nil {
		t.Fatal(err)
	}

	runCtx, cancel := context.WithCancel(context.Background())
	cancel()
	state := &xmain.TestState{
		Run:  Run,
		Args: []string{"d2", "fmt", inputPath},
		PWD:  directory,
	}
	state.Start(t, runCtx)
	defer state.Cleanup(t)
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer waitCancel()
	if err := state.Wait(waitCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("d2 fmt error = %v, want context.Canceled", err)
	}

	got, err := os.ReadFile(inputPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(input) {
		t.Fatalf("d2 fmt rewrote input after cancellation: got %q, want %q", got, input)
	}
}

const (
	fmtUnformatted = "client->api\n"
	fmtFormatted   = "client -> api\n"
)

func writeFmtTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func readFmtTree(t *testing.T, root string, names []string) map[string]string {
	t.Helper()
	got := make(map[string]string, len(names))
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		got[name] = string(b)
	}
	return got
}

func TestFmtDirectory(t *testing.T) {
	// Every file here needs formatting, so a file that is left alone was
	// skipped on purpose.
	tree := map[string]string{
		"a.d2":                  fmtUnformatted,
		"B.D2":                  fmtUnformatted,
		"sub/c.d2":              fmtUnformatted,
		"sub/deep/er/d.d2":      fmtUnformatted,
		"notes.txt":             fmtUnformatted,
		"README.md":             "```d2\nclient->api\n```\n",
		"sub/data.d2.bak":       fmtUnformatted,
		".hidden.d2":            fmtUnformatted,
		".hidden/e.d2":          fmtUnformatted,
		"sub/.cache/f.d2":       fmtUnformatted,
		"sub/deep/.dot/g.d2":    fmtUnformatted,
		"sub/not-a-dir.d2/h.d2": fmtUnformatted,
	}
	formatted := []string{"a.d2", "B.D2", "sub/c.d2", "sub/deep/er/d.d2", "sub/not-a-dir.d2/h.d2"}
	untouched := []string{"notes.txt", "README.md", "sub/data.d2.bak", ".hidden.d2", ".hidden/e.d2", "sub/.cache/f.d2", "sub/deep/.dot/g.d2"}

	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "dot", args: []string{"."}},
		{name: "relative", args: []string{"./"}},
	} {
		t.Run("format "+tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFmtTree(t, root, tree)
			if stdout, err := runFmt(t, root, "", tc.args...); err != nil || stdout != "" {
				t.Fatalf("result = (%q, %v), want no output or error", stdout, err)
			}
			got := readFmtTree(t, root, append(append([]string{}, formatted...), untouched...))
			for _, name := range formatted {
				if got[name] != fmtFormatted {
					t.Errorf("%s = %q, want it formatted", name, got[name])
				}
			}
			for _, name := range untouched {
				if got[name] != tree[name] {
					t.Errorf("%s = %q, want it left alone", name, got[name])
				}
			}
		})
	}

	t.Run("subdirectory only", func(t *testing.T) {
		root := t.TempDir()
		writeFmtTree(t, root, tree)
		if _, err := runFmt(t, root, "", "sub"); err != nil {
			t.Fatal(err)
		}
		got := readFmtTree(t, root, []string{"a.d2", "sub/c.d2", "sub/deep/er/d.d2"})
		if got["a.d2"] != fmtUnformatted {
			t.Errorf("a.d2 = %q, want it outside of sub and left alone", got["a.d2"])
		}
		if got["sub/c.d2"] != fmtFormatted || got["sub/deep/er/d.d2"] != fmtFormatted {
			t.Errorf("files under sub = %q, want them formatted", got)
		}
	})

	t.Run("check counts every file and writes nothing", func(t *testing.T) {
		root := t.TempDir()
		writeFmtTree(t, root, tree)
		stdout, err := runFmt(t, root, "", "--check", ".")
		want := "found 5 unformatted files"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want %q", err, want)
		}
		if stdout != "" {
			t.Fatalf("stdout = %q, want no output", stdout)
		}
		for name, content := range readFmtTree(t, root, formatted) {
			if content != fmtUnformatted {
				t.Errorf("%s = %q, --check must not write", name, content)
			}
		}
	})

	t.Run("check passes once formatted", func(t *testing.T) {
		root := t.TempDir()
		writeFmtTree(t, root, tree)
		if _, err := runFmt(t, root, "", "."); err != nil {
			t.Fatal(err)
		}
		if stdout, err := runFmt(t, root, "", "--check", "."); err != nil || stdout != "" {
			t.Fatalf("--check after formatting = (%q, %v), want no output or error", stdout, err)
		}
	})

	t.Run("diff lists files in lexical order", func(t *testing.T) {
		root := t.TempDir()
		writeFmtTree(t, root, tree)
		stdout, err := runFmt(t, root, "", "--diff", ".")
		if err != nil {
			t.Fatal(err)
		}
		var headers []string
		for _, line := range strings.Split(stdout, "\n") {
			if strings.HasPrefix(line, "--- a/") {
				headers = append(headers, strings.TrimPrefix(line, "--- a/"))
			}
		}
		want := []string{"B.D2", "a.d2", "sub/c.d2", "sub/deep/er/d.d2", "sub/not-a-dir.d2/h.d2"}
		if strings.Join(headers, ",") != strings.Join(want, ",") {
			t.Fatalf("diffed files = %v, want %v", headers, want)
		}
	})
}

func TestFmtDirectoryEdgeCases(t *testing.T) {
	t.Run("empty directory is not an error", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
			t.Fatal(err)
		}
		if stdout, err := runFmt(t, root, "", "empty"); err != nil || stdout != "" {
			t.Fatalf("result = (%q, %v), want no output or error", stdout, err)
		}
		if stdout, err := runFmt(t, root, "", "--check", "empty"); err != nil || stdout != "" {
			t.Fatalf("--check result = (%q, %v), want no output or error", stdout, err)
		}
	})

	t.Run("directory with only index.d2 still formats it", func(t *testing.T) {
		root := t.TempDir()
		writeFmtTree(t, root, map[string]string{"proj/index.d2": fmtUnformatted})
		if _, err := runFmt(t, root, "", "proj"); err != nil {
			t.Fatal(err)
		}
		if got := readFmtTree(t, root, []string{"proj/index.d2"})["proj/index.d2"]; got != fmtFormatted {
			t.Fatalf("index.d2 = %q, want it formatted", got)
		}
	})

	t.Run("hidden directory can be named explicitly", func(t *testing.T) {
		root := t.TempDir()
		writeFmtTree(t, root, map[string]string{".hidden/e.d2": fmtUnformatted, ".hidden/.nested/f.d2": fmtUnformatted})
		if _, err := runFmt(t, root, "", ".hidden"); err != nil {
			t.Fatal(err)
		}
		got := readFmtTree(t, root, []string{".hidden/e.d2", ".hidden/.nested/f.d2"})
		if got[".hidden/e.d2"] != fmtFormatted {
			t.Errorf(".hidden/e.d2 = %q, want it formatted", got[".hidden/e.d2"])
		}
		if got[".hidden/.nested/f.d2"] != fmtUnformatted {
			t.Errorf(".hidden/.nested/f.d2 = %q, want nested hidden directory skipped", got[".hidden/.nested/f.d2"])
		}
	})

	t.Run("hidden file can be named explicitly", func(t *testing.T) {
		root := t.TempDir()
		writeFmtTree(t, root, map[string]string{".x.d2": fmtUnformatted})
		if _, err := runFmt(t, root, "", ".x.d2"); err != nil {
			t.Fatal(err)
		}
		if got := readFmtTree(t, root, []string{".x.d2"})[".x.d2"]; got != fmtFormatted {
			t.Fatalf(".x.d2 = %q, want it formatted", got)
		}
	})

	t.Run("files and directories can be mixed", func(t *testing.T) {
		root := t.TempDir()
		writeFmtTree(t, root, map[string]string{"one.d2": fmtUnformatted, "dir/two.d2": fmtUnformatted, "three.d2": fmtUnformatted})
		if _, err := runFmt(t, root, "", "one.d2", "dir"); err != nil {
			t.Fatal(err)
		}
		got := readFmtTree(t, root, []string{"one.d2", "dir/two.d2", "three.d2"})
		if got["one.d2"] != fmtFormatted || got["dir/two.d2"] != fmtFormatted {
			t.Errorf("named inputs = %q, want them formatted", got)
		}
		if got["three.d2"] != fmtUnformatted {
			t.Errorf("three.d2 = %q, want it left alone", got["three.d2"])
		}
	})

	t.Run("a missing path is still an error", func(t *testing.T) {
		root := t.TempDir()
		if _, err := runFmt(t, root, "", "nope"); err == nil {
			t.Fatal("expected an error for a path that does not exist")
		}
	})

	t.Run("invalid file reports its path and stops", func(t *testing.T) {
		root := t.TempDir()
		writeFmtTree(t, root, map[string]string{"a.d2": "client ->\n", "b.d2": fmtUnformatted})
		stdout, err := runFmt(t, root, "", ".")
		if err == nil || !strings.Contains(err.Error(), "a.d2:1:") || !strings.Contains(err.Error(), "connection missing destination") {
			t.Fatalf("error = %v, want a diagnostic in a.d2", err)
		}
		if stdout != "" {
			t.Fatalf("stdout = %q, want no output", stdout)
		}
	})

	t.Run("symlinks are not followed", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()
		writeFmtTree(t, outside, map[string]string{"linked.d2": fmtUnformatted, "dir/inside.d2": fmtUnformatted})
		writeFmtTree(t, root, map[string]string{"real.d2": fmtUnformatted})
		if err := os.Symlink(filepath.Join(outside, "linked.d2"), filepath.Join(root, "link.d2")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if err := os.Symlink(filepath.Join(outside, "dir"), filepath.Join(root, "linkdir")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if _, err := runFmt(t, root, "", "."); err != nil {
			t.Fatal(err)
		}
		if got := readFmtTree(t, root, []string{"real.d2"})["real.d2"]; got != fmtFormatted {
			t.Errorf("real.d2 = %q, want it formatted", got)
		}
		for name, content := range readFmtTree(t, outside, []string{"linked.d2", "dir/inside.d2"}) {
			if content != fmtUnformatted {
				t.Errorf("%s outside the tree = %q, want it left alone", name, content)
			}
		}
	})
}

// A symlink named on the command line is followed to the directory it points
// to, while symlinks found inside a directory are not.
func TestFmtExplicitDirectorySymlink(t *testing.T) {
	const outsideFile = "outside/other.d2"
	unchanged := []string{"tree/index.d2", "tree/sub/child.d2"}

	for _, link := range []struct {
		name     string
		absolute bool
	}{
		{name: "relative link"},
		{name: "absolute link", absolute: true},
	} {
		for _, mode := range []struct {
			name   string
			args   []string
			verify func(t *testing.T, root, stdout string, err error)
		}{
			{
				name: "check",
				args: []string{"--check", "alias"},
				verify: func(t *testing.T, root, stdout string, err error) {
					want := "found 2 unformatted files"
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Fatalf("error = %v, want %q", err, want)
					}
					if stdout != "" {
						t.Fatalf("stdout = %q, want no output", stdout)
					}
					for name, got := range readFmtTree(t, root, unchanged) {
						if got != fmtUnformatted {
							t.Errorf("%s = %q, --check must not write", name, got)
						}
					}
				},
			},
			{
				name: "diff",
				args: []string{"--diff", "alias"},
				verify: func(t *testing.T, root, stdout string, err error) {
					if err != nil {
						t.Fatal(err)
					}
					var headers []string
					for _, line := range strings.Split(stdout, "\n") {
						if strings.HasPrefix(line, "--- a/") {
							headers = append(headers, strings.TrimPrefix(line, "--- a/"))
						}
					}
					// Paths keep the name the link was given, not its target.
					want := []string{"alias/index.d2", "alias/sub/child.d2"}
					if strings.Join(headers, ",") != strings.Join(want, ",") {
						t.Fatalf("diffed files = %v, want %v", headers, want)
					}
					for name, got := range readFmtTree(t, root, unchanged) {
						if got != fmtUnformatted {
							t.Errorf("%s = %q, --diff must not write", name, got)
						}
					}
				},
			},
			{
				name: "write",
				args: []string{"alias"},
				verify: func(t *testing.T, root, stdout string, err error) {
					if err != nil || stdout != "" {
						t.Fatalf("result = (%q, %v), want no output or error", stdout, err)
					}
					for name, got := range readFmtTree(t, root, unchanged) {
						if got != fmtFormatted {
							t.Errorf("%s = %q, want it formatted through the link", name, got)
						}
					}
				},
			},
		} {
			t.Run(link.name+"/"+mode.name, func(t *testing.T) {
				root := t.TempDir()
				writeFmtTree(t, root, map[string]string{
					"tree/index.d2":     fmtUnformatted,
					"tree/sub/child.d2": fmtUnformatted,
					outsideFile:         fmtUnformatted,
				})
				target := "tree"
				if link.absolute {
					target = filepath.Join(root, "tree")
				}
				if err := os.Symlink(target, filepath.Join(root, "alias")); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
				// A link inside the directory must still be skipped when the directory itself is reached through a link.
				if err := os.Symlink(filepath.Join(root, "outside"), filepath.Join(root, "tree", "escape")); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}

				stdout, err := runFmt(t, root, "", mode.args...)
				mode.verify(t, root, stdout, err)

				if got := readFmtTree(t, root, []string{outsideFile})[outsideFile]; got != fmtUnformatted {
					t.Errorf("%s = %q, want a link inside the directory not followed", outsideFile, got)
				}
			})
		}
	}
}

// A ".." that follows a symlink must be resolved by the filesystem, so it
// means the parent of the link's target. Cleaning it away lexically would
// format a different directory from the one the argument names.
func TestFmtDirectoryDotDotAfterSymlink(t *testing.T) {
	const (
		intended  = "project/docs/a.d2"
		unrelated = "docs/a.d2"
	)

	for _, arg := range []struct {
		name     string
		absolute bool
		dir      string
	}{
		{name: "relative argument", dir: "alias/../docs"},
		{name: "absolute argument", absolute: true, dir: "alias/../docs"},
	} {
		for _, mode := range []struct {
			name  string
			flags []string
			// unrelated is what docs/a.d2 starts as. --check needs it already
			// formatted so that checking the wrong directory would pass.
			unrelated string
			verify    func(t *testing.T, root, stdout string, err error)
		}{
			{
				name:      "check",
				flags:     []string{"--check"},
				unrelated: fmtFormatted,
				verify: func(t *testing.T, root, stdout string, err error) {
					want := "found 1 unformatted file"
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Fatalf("error = %v, want %q", err, want)
					}
					if stdout != "" {
						t.Fatalf("stdout = %q, want no output", stdout)
					}
					got := readFmtTree(t, root, []string{intended, unrelated})
					if got[intended] != fmtUnformatted || got[unrelated] != fmtFormatted {
						t.Errorf("files = %q, --check must not write", got)
					}
				},
			},
			{
				name:      "diff",
				flags:     []string{"--diff"},
				unrelated: fmtUnformatted,
				verify: func(t *testing.T, root, stdout string, err error) {
					if err != nil {
						t.Fatal(err)
					}
					var headers []string
					for _, line := range strings.Split(stdout, "\n") {
						if strings.HasPrefix(line, "--- a/") {
							headers = append(headers, filepath.ToSlash(strings.TrimPrefix(line, "--- a/")))
						}
					}
					// Exactly one file is diffed and it is the intended one. Its header
					// must not name the unrelated docs/a.d2.
					if len(headers) != 1 || !strings.HasSuffix(headers[0], intended) {
						t.Fatalf("diffed files = %v, want only %s", headers, intended)
					}
					got := readFmtTree(t, root, []string{intended, unrelated})
					if got[intended] != fmtUnformatted || got[unrelated] != fmtUnformatted {
						t.Errorf("files = %q, --diff must not write", got)
					}
				},
			},
			{
				name:      "write",
				unrelated: fmtUnformatted,
				verify: func(t *testing.T, root, stdout string, err error) {
					if err != nil || stdout != "" {
						t.Fatalf("result = (%q, %v), want no output or error", stdout, err)
					}
					got := readFmtTree(t, root, []string{intended, unrelated})
					if got[intended] != fmtFormatted {
						t.Errorf("%s = %q, want it formatted", intended, got[intended])
					}
					if got[unrelated] != fmtUnformatted {
						t.Errorf("%s = %q, want it left alone", unrelated, got[unrelated])
					}
				},
			},
		} {
			t.Run(arg.name+"/"+mode.name, func(t *testing.T) {
				root := t.TempDir()
				writeFmtTree(t, root, map[string]string{
					intended:  fmtUnformatted,
					unrelated: mode.unrelated,
				})
				if err := os.MkdirAll(filepath.Join(root, "project", "child"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join("project", "child"), filepath.Join(root, "alias")); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}

				dir := arg.dir
				if arg.absolute {
					// Not filepath.Join, which would clean the ".." away.
					dir = root + string(filepath.Separator) + filepath.FromSlash(dir)
				}
				stdout, err := runFmt(t, root, "", append(mode.flags, dir)...)
				mode.verify(t, root, stdout, err)
			})
		}
	}

	// Without a symlink, ".." is the same lexically and on disk, so the path
	// that was typed is still the one shown.
	t.Run("plain directory keeps the typed name", func(t *testing.T) {
		root := t.TempDir()
		writeFmtTree(t, root, map[string]string{
			"project/child/keep.txt": "",
			intended:                 fmtUnformatted,
		})
		stdout, err := runFmt(t, root, "", "--diff", "project/child/../docs")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stdout, "--- a/project/docs/a.d2\n") {
			t.Fatalf("stdout = %q, want the header to use the typed path", stdout)
		}
	})
}
