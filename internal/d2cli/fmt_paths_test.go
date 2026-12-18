package d2cli

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExpandFmtPathRecursesDirectories(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}

	top := filepath.Join(root, "top.d2")
	deep := filepath.Join(nested, "deep.D2")
	ignored := filepath.Join(root, "README.md")
	for _, path := range []string{top, deep, ignored} {
		if err := os.WriteFile(path, []byte("x -> y\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got, err := expandFmtPath(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{deep, top}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expanded paths = %v, want %v", got, want)
	}
}

func TestExpandFmtPathLeavesFilesAndMissingPathsUnchanged(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "input.md")
	if err := os.WriteFile(file, []byte("```d2\na->b\n```\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(root, "missing.d2")

	for _, path := range []string{file, missing} {
		got, err := expandFmtPath(path)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{path}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("expandFmtPath(%q) = %v, want %v", path, got, want)
		}
	}
}
