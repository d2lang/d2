package d2lib

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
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
