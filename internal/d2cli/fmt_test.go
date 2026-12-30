package d2cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

func assertFmtFile(t *testing.T, root, name, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil || string(got) != want {
		t.Errorf("%s = (%q, %v), want %q", name, got, err, want)
	}
}

func TestFmtDirectory(t *testing.T) {
	root := t.TempDir()
	included := []string{"a.D2", "index.d2", "sub/b.d2", "sub/nested.d2/c.d2"}
	ignored := []string{".hidden.d2", ".git/a.d2", "sub/.cache/x.d2", "sub/a.d2.bak", "notes.txt"}
	const markdown = "```d2\nclient->api\n```\n"
	files := map[string]string{"README.md": markdown, "ready.d2": fmtFormatted}
	for _, name := range append(included, ignored...) {
		files[name] = fmtUnformatted
	}
	writeFmtTree(t, root, files)

	for _, flags := range [][]string{{"--check"}, {"--diff"}, {"--check", "--diff"}} {
		out, err := runFmt(t, root, "", append(flags, ".")...)
		if slices.Contains(flags, "--check") {
			if err == nil || !strings.Contains(err.Error(), "found 4 unformatted files") {
				t.Fatalf("fmt %v returned %v, want four unformatted files", flags, err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(flags, "--diff") {
			var headers []string
			for line := range strings.SplitSeq(out, "\n") {
				if name, ok := strings.CutPrefix(line, "--- a/"); ok {
					headers = append(headers, name)
				}
			}
			if !slices.Equal(headers, included) {
				t.Fatalf("diff headers = %q, want %q", headers, included)
			}
		} else if out != "" {
			t.Fatalf("unexpected stdout %q", out)
		}
		for name, content := range files {
			assertFmtFile(t, root, name, content)
		}
	}

	if out, err := runFmt(t, root, "", "./"); err != nil || out != "" {
		t.Fatalf("format directory = (%q, %v)", out, err)
	}
	for _, name := range included {
		files[name] = fmtFormatted
	}
	for name, content := range files {
		assertFmtFile(t, root, name, content)
	}
	if out, err := runFmt(t, root, "", "--check", "--diff", root); err != nil || out != "" {
		t.Fatalf("recheck = (%q, %v)", out, err)
	}

	// The filters apply only to discovered files. Named inputs keep their
	// normal behavior even when mixed with directories and stdin.
	out, err := runFmt(t, root, fmtUnformatted, ".git", ".hidden.d2", "README.md", "-")
	if err != nil || out != fmtFormatted {
		t.Fatalf("mixed arguments = (%q, %v)", out, err)
	}
	assertFmtFile(t, root, ".git/a.d2", fmtFormatted)
	assertFmtFile(t, root, ".hidden.d2", fmtFormatted)
	assertFmtFile(t, root, "README.md", strings.Replace(markdown, fmtUnformatted, fmtFormatted, 1))
}

func TestFmtDirectoryErrors(t *testing.T) {
	root := t.TempDir()
	writeFmtTree(t, root, map[string]string{"a.d2": fmtUnformatted, "sub/b.d2": fmtUnformatted})
	for _, args := range [][]string{nil, {""}, {"a.d2", ""}, {"--check", ""}, {"--diff", ""}, {"a.d2", "missing"}} {
		out, err := runFmt(t, root, "", args...)
		if err == nil || out != "" || (slices.Contains(args, "") && !strings.Contains(err.Error(), "empty path")) {
			t.Errorf("fmt %q = (%q, %v), want a path error and no output", args, out, err)
		}
		assertFmtFile(t, root, "a.d2", fmtUnformatted)
		assertFmtFile(t, root, "sub/b.d2", fmtUnformatted)
	}
	// A missing intermediate component cannot be cleaned away on POSIX.
	for _, arg := range []string{"missing/../a.d2", "a.d2/"} {
		if _, err := os.Stat(root + string(filepath.Separator) + arg); err == nil {
			continue
		}
		if _, err := runFmt(t, root, "", arg); err == nil {
			t.Errorf("fmt %q succeeded despite a missing or invalid path", arg)
		}
		assertFmtFile(t, root, "a.d2", fmtUnformatted)
	}
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := runFmt(t, root, "", "--check", "empty"); err != nil || out != "" {
		t.Fatalf("empty directory = (%q, %v)", out, err)
	}
	writeFmtTree(t, root, map[string]string{"sub/a.d2": "x ->\n"})
	if _, err := runFmt(t, root, "", "sub"); err == nil || !strings.Contains(err.Error(), "a.d2:1:") {
		t.Fatalf("expected a diagnostic for sub/a.d2, got %v", err)
	}
	assertFmtFile(t, root, "sub/b.d2", fmtUnformatted)
}

func TestFmtDirectorySymlinks(t *testing.T) {
	root := t.TempDir()
	writeFmtTree(t, root, map[string]string{
		"tree/sub/a.d2": fmtUnformatted,
		"outside/b.d2":  fmtUnformatted,
		"guide.txt":     "```d2\nclient->api\n```\n",
	})
	for link, target := range map[string]string{
		"alias":          "tree",
		"absolute":       filepath.Join(root, "tree"),
		"tree/escape":    "../outside",
		"tree/link.d2":   "../outside/b.d2",
		"tree/loop":      ".",
		"guide.md":       "guide.txt",
		"tree/broken.d2": "missing",
	} {
		if err := os.Symlink(filepath.FromSlash(target), filepath.Join(root, link)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	if _, err := runFmt(t, root, "", "guide.md"); err != nil {
		t.Fatal(err)
	}
	assertFmtFile(t, root, "guide.txt", "```d2\nclient -> api\n```\n")
	for _, alias := range []string{"alias", "absolute"} {
		writeFmtTree(t, root, map[string]string{"tree/sub/a.d2": fmtUnformatted})
		out, err := runFmt(t, root, "", "--check", "--diff", alias)
		if err == nil || !strings.Contains(err.Error(), "found 1 unformatted file") ||
			!strings.HasPrefix(out, "--- a/"+alias+"/sub/a.d2\n") {
			t.Fatalf("checking %s = (%q, %v)", alias, out, err)
		}
		assertFmtFile(t, root, "tree/sub/a.d2", fmtUnformatted)
		if _, err := runFmt(t, root, "", alias); err != nil {
			t.Fatal(err)
		}
		assertFmtFile(t, root, "tree/sub/a.d2", fmtFormatted)
		assertFmtFile(t, root, "outside/b.d2", fmtUnformatted)
	}
}

func TestFmtSymlinkBeforeParent(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target, other := "project/docs/a.d2", "docs/a.d2"
	writeFmtTree(t, root, map[string]string{"project/child/keep": "", target: fmtUnformatted, other: fmtFormatted})
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(filepath.Join("project", "child"), alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	// Joining would remove ".." before the filesystem can resolve alias.
	rel := filepath.FromSlash("alias/../docs")
	abs := root + string(filepath.Separator) + rel
	info, err := os.Stat(abs)
	if err != nil {
		t.Fatal(err)
	}
	projectDocs, err := os.Stat(filepath.Join(root, "project", "docs"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(info, projectDocs) {
		// Some platforms resolve ".." before following the link.
		target, other = other, target
	}

	for _, tc := range []struct{ pwd, arg, header string }{
		{root, rel, target},
		{root, abs, target},
		{alias, filepath.FromSlash("../docs"), "../docs/a.d2"},
	} {
		for _, suffix := range []string{"", filepath.FromSlash("/a.d2")} {
			arg := tc.arg + suffix
			writeFmtTree(t, root, map[string]string{target: fmtUnformatted, other: fmtFormatted})
			if _, err := runFmt(t, tc.pwd, "", "--check", arg); err == nil || !strings.Contains(err.Error(), "found 1 unformatted file") {
				t.Fatalf("check %q in %q = %v", arg, tc.pwd, err)
			}
			writeFmtTree(t, root, map[string]string{other: "other->file\n"})
			out, err := runFmt(t, tc.pwd, "", "--diff", arg)
			if err != nil || !strings.HasPrefix(out, "--- a/"+tc.header+"\n+++ b/"+tc.header+"\n") || !strings.Contains(out, "-client->api\n") {
				t.Fatalf("diff %q in %q = (%q, %v)", arg, tc.pwd, out, err)
			}
			assertFmtFile(t, root, target, fmtUnformatted)
			if _, err := runFmt(t, tc.pwd, "", arg); err != nil {
				t.Fatal(err)
			}
			assertFmtFile(t, root, target, fmtFormatted)
			assertFmtFile(t, root, other, "other->file\n")
		}
	}
}
