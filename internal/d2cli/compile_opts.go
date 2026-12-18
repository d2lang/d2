package d2cli

import (
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/util-go/go2"
)

func applyRenderOptsToCompile(compileOpts *d2lib.CompileOptions, renderOpts *d2svg.RenderOpts) {
	if compileOpts == nil || renderOpts == nil {
		return
	}
	compileOpts.ThemeID = renderOpts.ThemeID
	compileOpts.DarkThemeID = renderOpts.DarkThemeID
	compileOpts.Sketch = renderOpts.Sketch
	compileOpts.ThemeOverrides = renderOpts.ThemeOverrides
	compileOpts.DarkThemeOverrides = renderOpts.DarkThemeOverrides
	compileOpts.Pad = renderOpts.Pad
	compileOpts.Scale = renderOpts.Scale
	compileOpts.Center = renderOpts.Center
	compileOpts.Title = renderOpts.Title
	compileOpts.Description = renderOpts.Description
	compileOpts.Background = renderOpts.Background
	compileOpts.AnimateProgress = renderOpts.AnimateProgress
	compileOpts.AnimateProgressColor = renderOpts.AnimateProgressColor
}

func syncRenderOptsFromConfig(renderOpts *d2svg.RenderOpts, cfg *d2target.Config) {
	if renderOpts == nil {
		return
	}
	if cfg != nil {
		renderOpts.ThemeID = cfg.ThemeID
		renderOpts.DarkThemeID = cfg.DarkThemeID
		renderOpts.Sketch = cfg.Sketch
		renderOpts.ThemeOverrides = cfg.ThemeOverrides
		renderOpts.DarkThemeOverrides = cfg.DarkThemeOverrides
		renderOpts.Pad = cfg.Pad
		renderOpts.Scale = cfg.Scale
		renderOpts.Center = cfg.Center
		renderOpts.Title = cfg.Title
		renderOpts.Description = cfg.Description
		renderOpts.Background = cfg.Background
		renderOpts.AnimateProgress = cfg.AnimateProgress
		renderOpts.AnimateProgressColor = cfg.AnimateProgressColor
	}
	if renderOpts.Pad == nil {
		renderOpts.Pad = go2.Pointer(int64(d2svg.DEFAULT_PADDING))
	}
	if renderOpts.Center == nil {
		renderOpts.Center = go2.Pointer(false)
	}
}
