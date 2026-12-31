package d2compiler_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
)

func TestRenderConfigValues(t *testing.T) {
	const source = "vars: {zoom: 0.75; d2-config: {scale: ${zoom}; force-appendix: false}}"
	_, config, err := d2compiler.Compile("scale.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	if config.Scale == nil || *config.Scale != 0.75 || config.ForceAppendix == nil || *config.ForceAppendix {
		t.Fatalf("unexpected render config: %+v", config)
	}
	_, config, err = d2compiler.Compile("auto.d2", strings.NewReader("vars: {d2-config: {scale: -1}}"), nil)
	if err != nil || config == nil || config.Scale != nil {
		t.Fatalf("expected automatic sizing, got config %+v, error %v", config, err)
	}

	const a11ySource = `vars: {
  svc: Payments
  d2-config: {
    title: "${svc} Architecture"
    description: |
      Checkout routes payments through a durable queue
      to workers and Postgres.
    |
  }
}`
	_, config, err = d2compiler.Compile("a11y.d2", strings.NewReader(a11ySource), nil)
	if err != nil || config == nil {
		t.Fatalf("unexpected compile error: config=%+v err=%v", config, err)
	}
	if config.Title != "Payments Architecture" {
		t.Fatalf("config.Title = %q, want %q", config.Title, "Payments Architecture")
	}
	wantDesc := "Checkout routes payments through a durable queue\nto workers and Postgres."
	if config.Description != wantDesc {
		t.Fatalf("config.Description = %q, want %q", config.Description, wantDesc)
	}

	for _, field := range []string{
		"scale: 0", "scale: -2", "scale: NaN", "scale: +Inf", "scale: 1e1000",
		"scale: 2 {subkey: 1}", "force-appendix: yes", "force-appendix: true {subkey: 1}",
		"title: {nested: 1}", "title: [a; b]", `title: "ok" {nested: 1}`,
		"description: {nested: 1}", "description: [a; b]", `description: "ok" {nested: 1}`,
	} {
		t.Run(field, func(t *testing.T) {
			input := "vars: {d2-config: {" + field + "}}"
			key, _, _ := strings.Cut(field, ":")
			_, _, err := d2compiler.Compile("invalid.d2", strings.NewReader(input), nil)
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("expected diagnostic for %s, got %v", key, err)
			}
		})
	}
}

func TestThemeConfig(t *testing.T) {
	for _, keys := range []struct {
		name        string
		light, dark string
		wantWarn    int
	}{
		{"canonical", "theme", "dark-theme", 0},
		{"deprecated", "theme-id", "dark-theme-id", 2},
	} {
		for _, tc := range []struct {
			name        string
			light, dark string
			wantLight   int64
			wantDark    int64
		}{
			{"names", "Terminal", "Dark Mauve", 300, 200},
			{"ids", "300", "200", 300, 200},
			{"case and hyphens", "terminal-grayscale", "dark MAUVE", 301, 200},
			{"quoted and substituted names", `"Neutral Default"`, "${night}", 0, 201},
		} {
			t.Run(keys.name+"/"+tc.name, func(t *testing.T) {
				src := "vars: {night: Dark Flagship Terrastruct; d2-config: {" + keys.light + ": " + tc.light + "; " + keys.dark + ": " + tc.dark + "}}"
				var warnings []d2ast.Error
				ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
				_, config, err := d2compiler.Compile("theme.d2", strings.NewReader(src), &d2compiler.CompileOptions{
					Context:             ctx,
					CheckSourceWarnings: true,
				})
				if err != nil {
					t.Fatal(err)
				}
				if config == nil || config.ThemeID == nil || config.DarkThemeID == nil {
					t.Fatalf("missing theme IDs in config: %+v", config)
				}
				if *config.ThemeID != tc.wantLight || *config.DarkThemeID != tc.wantDark {
					t.Errorf("theme IDs = (%d, %d), want (%d, %d)", *config.ThemeID, *config.DarkThemeID, tc.wantLight, tc.wantDark)
				}
				if len(warnings) != keys.wantWarn {
					t.Errorf("got %d warnings, want %d: %+v", len(warnings), keys.wantWarn, warnings)
				}
			})
		}
	}

	for _, tc := range []struct{ field, value string }{
		{"theme", "Missing Theme"},
		{"dark-theme", "999"},
		{"theme-id", "Missing Theme"},
		{"dark-theme-id", "999"},
	} {
		t.Run("invalid "+tc.field, func(t *testing.T) {
			src := "vars: {d2-config: {" + tc.field + ": " + tc.value + "}}"
			var warnings []d2ast.Error
			ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
			_, _, err := d2compiler.Compile("theme.d2", strings.NewReader(src), &d2compiler.CompileOptions{Context: ctx})
			if err == nil || !strings.Contains(err.Error(), tc.value) {
				t.Fatalf("expected diagnostic for %q, got %v", tc.value, err)
			}
			if len(warnings) != 0 {
				t.Fatalf("invalid config should not emit deprecation warnings, got %+v", warnings)
			}
		})
	}
}

func TestDeprecatedThemeConfigKeys(t *testing.T) {
	t.Parallel()

	t.Run("warnings and ranges with imports and graph error", func(t *testing.T) {
		const base = "vars: {d2-config: {theme-id: Terminal}}\n"
		const main = "...@base\nvars: {d2-config: {dark-theme-id: Dark Mauve}}\nbad.style.opacity: 7\n"
		var warnings []d2ast.Error
		ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
		_, _, err := d2compiler.Compile("main.d2", strings.NewReader(main), &d2compiler.CompileOptions{
			Context: ctx,
			FS:      fstest.MapFS{"base.d2": {Data: []byte(base)}},
		})
		if err == nil {
			t.Fatal("expected opacity error")
		}
		sources := map[string]string{"base.d2": base, "main.d2": main}
		wants := []struct{ file, token, replacement string }{
			{"base.d2", "theme-id", "theme"},
			{"main.d2", "dark-theme-id", "dark-theme"},
		}
		if len(warnings) != len(wants) {
			t.Fatalf("got %d warnings, want %d: %+v", len(warnings), len(wants), warnings)
		}
		for i, want := range wants {
			w := warnings[i]
			gotToken := sources[w.Range.Path][w.Range.Start.Byte:w.Range.End.Byte]
			if w.Code != "deprecated-config-key" || w.Range.Path != want.file || gotToken != want.token ||
				!strings.Contains(w.Message, "D2 1.0") || !strings.Contains(w.Message, want.replacement) {
				t.Errorf("warning[%d] = %+v (token %q), want %+v", i, w, gotToken, want)
			}
		}
	})

	t.Run("precedence between theme and theme-id follows last write", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			src       string
			fs        fstest.MapFS
			wantLight int64
			wantDark  int64
		}{
			{
				name:      "theme overrides theme-id",
				src:       "vars: {d2-config: {theme-id: 4; theme: Terminal; dark-theme-id: 201; dark-theme: Dark Mauve}}",
				wantLight: 300, wantDark: 200,
			},
			{
				name:      "theme-id overrides theme",
				src:       "vars: {d2-config: {theme: Terminal; theme-id: 4; dark-theme: Dark Mauve; dark-theme-id: 201}}",
				wantLight: 4, wantDark: 201,
			},
			{
				name:      "local theme overrides imported theme-id",
				src:       "...@base\nvars.d2-config.theme: Terminal\nvars.d2-config.dark-theme: Dark Mauve\n",
				fs:        fstest.MapFS{"base.d2": {Data: []byte("vars: {d2-config: {theme-id: 4; dark-theme-id: 201}}\n")}},
				wantLight: 300, wantDark: 200,
			},
			{
				name:      "spread theme-id after local theme wins",
				src:       "vars: {legacy: {theme-id: 4; dark-theme-id: 201}; d2-config: {theme: Terminal; dark-theme: Dark Mauve; ...${legacy}}}",
				wantLight: 4, wantDark: 201,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var codes []string
				ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { codes = append(codes, w.Code) })
				_, cfg, err := d2compiler.Compile("main.d2", strings.NewReader(tc.src), &d2compiler.CompileOptions{
					Context: ctx,
					FS:      tc.fs,
				})
				if err != nil {
					t.Fatal(err)
				}
				if cfg == nil || cfg.ThemeID == nil || *cfg.ThemeID != tc.wantLight || cfg.DarkThemeID == nil || *cfg.DarkThemeID != tc.wantDark {
					t.Fatalf("got config %+v, want (%d, %d)", cfg, tc.wantLight, tc.wantDark)
				}
				if !slices.Equal(codes, []string{"deprecated-config-key", "deprecated-config-key"}) {
					t.Errorf("warning codes = %v, want two deprecated-config-key warnings", codes)
				}
			})
		}
	})
}

func TestRetiringEngineConfigWarnings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		settings string
		want     []string
	}{
		{"dagre", "layout-engine: dagre; data: {dagre-nodesep: 12; dagre-edgesep: 10}", []string{"dagre", "dagre-nodesep", "dagre-edgesep"}},
		{"elk", "layout-engine: elk; data: {elk-algorithm: layered; elk-edgeRouting: ORTHOGONAL}", []string{"elk", "elk-algorithm", "elk-edgeRouting"}},
		{"spacing alone", "data: {dagre-nodesep: 16}", []string{"dagre-nodesep"}},
		{"ELK option alone", "data: {elk-padding: 12}", []string{"elk-padding"}},
		{"authored layout", "layout-engine: ELK", []string{"ELK"}},
		{"TALA", "layout-engine: tala; data: {elk-trace: abc; dagre-sample: yes; theme-id: 300}", nil},
		{"application data", "data: {layout-engine: elk; saved: {elk-algorithm: stress}}", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := "vars.d2-config: {" + tc.settings + "}\na -> b"
			var warnings []d2ast.Error
			ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
			_, config, err := d2compiler.Compile("main.d2", strings.NewReader(input), &d2compiler.CompileOptions{Context: ctx})
			if err != nil {
				t.Fatal(err)
			}
			if len(warnings) != len(tc.want) {
				t.Fatalf("got %v, want warnings for %v", warnings, tc.want)
			}
			for i, token := range tc.want {
				w := warnings[i]
				code := "deprecated-config-key"
				if strings.EqualFold(token, "dagre") || strings.EqualFold(token, "elk") {
					code = "deprecated-layout-engine"
					if config.LayoutEngine == nil || *config.LayoutEngine != token {
						t.Fatalf("layout was changed: %+v", config.LayoutEngine)
					}
				}
				if w.Code != code || input[w.Range.Start.Byte:w.Range.End.Byte] != token || !strings.Contains(w.Message, "D2 1.0") {
					t.Errorf("got %+v, want %s on %q", w, code, token)
				}
			}
		})
	}
}
