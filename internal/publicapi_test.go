package internal_test

import (
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// approvedPublicPackages is the explicit allowlist of non-internal Go library
// packages exported by github.com/d2lang/d2 ahead of v1.0.0. Adding a new
// public package requires updating this list intentionally; internal packages
// must live under internal/.
var approvedPublicPackages = []string{
	"d2ast",
	"d2compiler",
	"d2exporter",
	"d2format",
	"d2graph",
	"d2ir",
	"d2layouts/d2dagrelayout",
	"d2layouts/d2elklayout",
	"d2layouts/d2talalayout",
	"d2lib",
	"d2lint",
	"d2lsp",
	"d2oracle",
	"d2parser",
	"d2renderers/d2animate",
	"d2renderers/d2ascii",
	"d2renderers/d2fonts",
	"d2renderers/d2raster",
	"d2renderers/d2svg",
	"d2target",
	"d2themes",
	"d2themes/d2themescatalog",
	"lib/geo",
	"lib/label",
	"lib/localfile",
	"lib/shape",
	"lib/textmeasure",
	"lib/version",
}

func TestPublicGoPackageAllowlist(t *testing.T) {
	t.Parallel()

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(file), ".."))

	pkgDirs := make(map[string]bool)
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != repoRoot && (name == ".git" || name == "internal" || name == "testdata" || name == "vendor" || name == "node_modules") {
				return filepath.SkipDir
			}
			rel, err := filepath.Rel(repoRoot, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			// Skip CI tooling, JS package directory, and runnable examples.
			if rel == "ci" || rel == "docs" || rel == "d2js/js" {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		dir, err := filepath.Rel(repoRoot, filepath.Dir(path))
		if err != nil {
			return err
		}
		dir = filepath.ToSlash(dir)
		if dir == "." || dir == "d2js" {
			return nil // package main
		}
		pkgDirs[dir] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	got := make([]string, 0, len(pkgDirs))
	for dir := range pkgDirs {
		got = append(got, dir)
	}
	slices.Sort(got)

	want := slices.Clone(approvedPublicPackages)
	slices.Sort(want)

	if !slices.Equal(got, want) {
		var unexpected, missing []string
		for _, p := range got {
			if !slices.Contains(want, p) {
				unexpected = append(unexpected, p)
			}
		}
		for _, p := range want {
			if !slices.Contains(got, p) {
				missing = append(missing, p)
			}
		}
		t.Fatalf("public Go package surface changed (move internal packages under internal/ or update approvedPublicPackages):\nunexpected: %v\nmissing: %v", unexpected, missing)
	}
}
