package d2lib

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
)

func TestApplyCompileConfigThemeOverridePrecedence(t *testing.T) {
	t.Parallel()

	configLight := "#abcdef"
	configDark := "#fedcba"
	callerLight := "#112233"
	callerDark := "#332211"

	t.Run("caller options win", func(t *testing.T) {
		config := &d2target.Config{
			ThemeOverrides:     &d2target.ThemeOverrides{B1: &configLight},
			DarkThemeOverrides: &d2target.ThemeOverrides{B1: &configDark},
		}
		compileOpts := &CompileOptions{
			ThemeOverrides:     &d2target.ThemeOverrides{B1: &callerLight},
			DarkThemeOverrides: &d2target.ThemeOverrides{B1: &callerDark},
		}
		applyCompileConfig(config, compileOpts)

		if got := *config.ThemeOverrides.B1; got != callerLight {
			t.Fatalf("light theme override = %q, want caller value %q", got, callerLight)
		}
		if got := *config.DarkThemeOverrides.B1; got != callerDark {
			t.Fatalf("dark theme override = %q, want caller value %q", got, callerDark)
		}
	})

	t.Run("config fills absent options", func(t *testing.T) {
		config := &d2target.Config{
			ThemeOverrides:     &d2target.ThemeOverrides{B1: &configLight},
			DarkThemeOverrides: &d2target.ThemeOverrides{B1: &configDark},
		}
		applyCompileConfig(config, &CompileOptions{})

		if got := *config.ThemeOverrides.B1; got != configLight {
			t.Fatalf("light theme override = %q, want config value %q", got, configLight)
		}
		if got := *config.DarkThemeOverrides.B1; got != configDark {
			t.Fatalf("dark theme override = %q, want config value %q", got, configDark)
		}
	})
}

func TestCompileMinimalDefaults(t *testing.T) {
	t.Parallel()

	diagram, graph, err := Compile(context.Background(), "a -> b", &CompileOptions{
		LayoutFunc: d2dagrelayout.DefaultLayout,
	})
	if err != nil {
		t.Fatalf("Compile() with minimal defaults failed: %v", err)
	}
	if len(diagram.Shapes) != 2 || len(diagram.Connections) != 1 || graph == nil {
		t.Fatalf("unexpected compiled diagram: shapes=%d conns=%d", len(diagram.Shapes), len(diagram.Connections))
	}
}

func TestReusedCompileOptions(t *testing.T) {
	t.Parallel()

	const plain, ranked = "a -> b", "layout: hierarchical\na -> b"
	for _, tc := range []struct {
		name, first, second string
		layout, change      string
		engine, font        string // "" wants an engine conflict.
	}{
		{name: "default engine", first: plain, second: ranked, engine: "tala", font: "SourceSansPro"},
		{name: "forced engine", first: ranked, second: plain, engine: "dagre", font: "SourceSansPro"},
		{name: "source engine", first: "vars.d2-config.layout-engine: tala\na -> b", second: plain, engine: "dagre", font: "SourceSansPro"},
		{name: "sketch", first: "vars.d2-config.sketch: true\na -> b", second: plain, engine: "dagre", font: "SourceSansPro"},
		{name: "caller's engine", first: plain, second: ranked, layout: "dagre"},
		{name: "changed engine", first: plain, second: plain, change: "tala", engine: "tala", font: "SourceSansPro"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var engine string
			opts := &CompileOptions{LayoutResolver: func(name string) (d2graph.LayoutGraph, error) {
				engine = name
				if name == "tala" {
					return d2talalayout.DefaultLayout, nil
				}
				return d2dagrelayout.DefaultLayout, nil
			}}
			if tc.layout != "" {
				opts.Layout = &tc.layout
			}
			if _, _, err := Compile(t.Context(), tc.first, opts); err != nil {
				t.Fatal(err)
			}
			if *opts.Layout != engine {
				t.Fatalf("reported engine %q, used %q", *opts.Layout, engine)
			}
			if tc.change != "" {
				*opts.Layout = tc.change
			}
			d, _, err := Compile(t.Context(), tc.second, opts)
			if tc.engine == "" {
				if err == nil {
					t.Fatal("expected an engine conflict")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if engine != tc.engine || *opts.Layout != tc.engine || string(*d.FontFamily) != tc.font {
				t.Fatalf("used engine %q, reported %q, font %q", engine, *opts.Layout, *d.FontFamily)
			}
		})
	}
}

func TestSharedCompileOptions(t *testing.T) {
	t.Parallel()

	opts := &CompileOptions{LayoutFunc: d2dagrelayout.DefaultLayout}
	if _, _, err := Compile(t.Context(), "a -> b", opts); err != nil {
		t.Fatal(err)
	}
	if opts.Ruler != nil {
		t.Error("Compile left its own ruler, which is not safe to share, in the options")
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			source := fmt.Sprintf("a -> b: hello {style.font-size: %d}", 20+i)
			if _, _, err := Compile(t.Context(), source, opts); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}
