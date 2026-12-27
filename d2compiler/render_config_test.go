package d2compiler_test

import (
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
		t.Run(tc.name, func(t *testing.T) {
			src := "vars: {night: Dark Flagship Terrastruct; d2-config: {theme: " + tc.light + "; dark-theme: " + tc.dark + "}}"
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
			if len(warnings) != 0 {
				t.Errorf("unexpected theme warnings: %+v", warnings)
			}
		})
	}

	for _, tc := range []struct{ field, value string }{
		{"theme", "Missing Theme"},
		{"dark-theme", "999"},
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

func TestRemovedThemeConfigKeys(t *testing.T) {
	t.Parallel()
	const base = "vars: {d2-config: {theme-id: Terminal}}\n"
	const main = "...@base\nvars: {d2-config: {dark-theme-id: Dark Mauve}}\n"
	got := sourceErrors(t, main, fstest.MapFS{"base.d2": {Data: []byte(base)}})
	sources := map[string]string{"base.d2": base, "main.d2": main}
	if len(got) != 2 {
		t.Fatalf("expected errors for both keys, got %v", got)
	}
	for _, e := range got {
		r := e.Range
		token := sources[r.Path][r.Start.Byte:r.End.Byte]
		if e.Code != "removed-config-key" || (token != "theme-id" && token != "dark-theme-id") ||
			!strings.Contains(e.Message, `"`+strings.TrimSuffix(token, "-id")+`"`) {
			t.Errorf("unexpected error for %q: %+v", token, e)
		}
	}

	// The old keys are invalid even when a modern setting overrides them.
	for _, tc := range []struct {
		name, src string
		fs        fstest.MapFS
	}{
		{
			name: "theme after theme-id",
			src:  "vars: {d2-config: {theme-id: 4; theme: Terminal; dark-theme-id: 201; dark-theme: Dark Mauve}}",
		},
		{
			name: "theme-id after theme",
			src:  "vars: {d2-config: {theme: Terminal; theme-id: 4; dark-theme: Dark Mauve; dark-theme-id: 201}}",
		},
		{
			name: "local theme after imported theme-id",
			src:  "...@base\nvars.d2-config.theme: Terminal\nvars.d2-config.dark-theme: Dark Mauve\n",
			fs:   fstest.MapFS{"base.d2": {Data: []byte("vars: {d2-config: {theme-id: 4; dark-theme-id: 201}}\n")}},
		},
		{
			name: "spread theme-id after local theme",
			src:  "vars: {legacy: {theme-id: 4; dark-theme-id: 201}; d2-config: {theme: Terminal; dark-theme: Dark Mauve; ...${legacy}}}",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := sourceErrors(t, tc.src, tc.fs)
			if len(got) != 2 || got[0].Code != "removed-config-key" || got[1].Code != "removed-config-key" {
				t.Fatalf("expected two removed-config-key errors, got %v", got)
			}
		})
	}
}
