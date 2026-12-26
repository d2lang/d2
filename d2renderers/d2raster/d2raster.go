// Package d2raster renders compiled D2 diagrams into RGBA images and PNG bytes
// using D2's native pure-Go raster renderer.
package d2raster

import (
	"context"
	"fmt"
	"image"
	"image/color"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2target"
	internalraster "github.com/d2lang/d2/internal/d2renderers/d2raster"
	"github.com/d2lang/d2/internal/d2renderers/d2scenebuild"
	"github.com/d2lang/d2/internal/d2renderers/d2svgimport"
	"github.com/d2lang/d2/internal/imageasset"
)

const (
	defaultScale                      = 2.0
	defaultMaxDimension               = 32_768
	defaultMaxPixels            int64 = 64 * 1024 * 1024
	defaultMaxNodes                   = 1_000_000
	defaultMaxDepth                   = 1_024
	defaultMaxPathCommands            = 10_000_000
	defaultMaxTextRunesPerRun         = 100_000
	defaultMaxFontFacesPerText        = 64
	defaultMaxTextCoverage      int64 = 10_000_000
	defaultMaxTextShapingRuns         = 100_000
	defaultMaxAnimationTracks         = 1_000_000
	defaultMaxAnimationKeys           = 10_000_000
	defaultMaxAssets                  = 1_024
	defaultMaxAssetBytes        int64 = 64 * 1024 * 1024
	defaultMaxDecodedBytes      int64 = 256 * 1024 * 1024
	defaultMaxOffscreenBytes    int64 = 512 * 1024 * 1024
	defaultMaxEvenOddClipWork   int64 = 250_000_000
	defaultMaxScanlineWork      int64 = 4_000_000_000
	defaultMaxLinkRegions             = 16_384
	defaultMaxLinkStringBytes         = 4 * 1024 * 1024
	defaultFontSearchRunes            = 4_096
	defaultFontBundledCopyBytes int64 = 32 * 1024 * 1024
	defaultFontResolvedBytes    int64 = 32 * 1024 * 1024
	defaultMaxImageBytes        int64 = 32 * 1024 * 1024
	defaultMaxSVGBytes                = 256 * 1024
)

// RenderOpts configures diagram rasterization. Zero fields use safe defaults
// and fall back to diagram.Config when available.
type RenderOpts struct {
	Pad            *int64
	Sketch         *bool
	Center         *bool
	ThemeID        *int64
	ThemeOverrides *d2target.ThemeOverrides

	// Scale multiplies the diagram's pixel dimensions. The default is 2.0, for
	// crisp HiDPI output, times the scale set in the diagram.
	Scale *float64
	// Background sets the matte behind the diagram. By default it is white
	// unless the source or its root fill selects a transparent background.
	Background color.Color
	// Appendix renders static numbered tooltip/link footnotes below the diagram.
	Appendix bool

	// MaxWidth, MaxHeight, and MaxPixels bound the rendered image size. Zero
	// selects the package defaults.
	MaxWidth  int
	MaxHeight int
	MaxPixels int64
}

// Render rasterizes diagram into an NRGBA image. Icons and images must be
// embedded in the diagram as data URIs.
func Render(ctx context.Context, diagram *d2target.Diagram, opts *RenderOpts) (*image.NRGBA, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if diagram == nil {
		return nil, fmt.Errorf("d2raster: nil diagram")
	}
	var ro RenderOpts
	if opts != nil {
		ro = *opts
	}
	if diagram.Config != nil {
		if ro.Pad == nil {
			ro.Pad = diagram.Config.Pad
		}
		if ro.Sketch == nil {
			ro.Sketch = diagram.Config.Sketch
		}
		if ro.Center == nil {
			ro.Center = diagram.Config.Center
		}
		if ro.ThemeID == nil {
			ro.ThemeID = diagram.Config.ThemeID
		}
		if ro.ThemeOverrides == nil {
			ro.ThemeOverrides = diagram.Config.ThemeOverrides
		}
	}

	scale := defaultScale
	if ro.Scale != nil {
		scale = *ro.Scale
	} else if c := diagram.Config; c != nil && c.Scale != nil && *c.Scale > 0 {
		scale *= *c.Scale
	}
	maxWidth := ro.MaxWidth
	if maxWidth == 0 {
		maxWidth = defaultMaxDimension
	}
	maxHeight := ro.MaxHeight
	if maxHeight == 0 {
		maxHeight = defaultMaxDimension
	}
	maxPixels := ro.MaxPixels
	if maxPixels == 0 {
		maxPixels = defaultMaxPixels
	}

	fontResolver, err := d2fonts.NewBundledFallbackResolver(nil, d2fonts.BundledFallbackLimits{
		MaxRequestedRunes: defaultFontSearchRunes,
		MaxBundledBytes:   defaultFontBundledCopyBytes,
		MaxResolvedBytes:  defaultFontResolvedBytes,
	})
	if err != nil {
		return nil, fmt.Errorf("d2raster: initialize bundled font fallback resolver: %w", err)
	}

	// Only images embedded in the diagram are rendered. Reading files or
	// the network is not up to a library call.
	images, err := imageasset.NewDataOnly(imageasset.Limits{
		MaxFetchedBytes:           defaultMaxImageBytes,
		MaxEncodedBytes:           defaultMaxImageBytes,
		MaxDecompressedBytes:      defaultMaxImageBytes,
		MaxSVGBytes:               defaultMaxSVGBytes,
		MaxDecodedWidth:           defaultMaxDimension,
		MaxDecodedHeight:          defaultMaxDimension,
		MaxDecodedPixels:          defaultMaxPixels,
		MaxAssets:                 defaultMaxAssets - defaultMaxFontFacesPerText,
		MaxCumulativeEncodedBytes: defaultMaxAssetBytes - defaultFontResolvedBytes,
		MaxCumulativeDecodedBytes: defaultMaxDecodedBytes,
	})
	if err != nil {
		return nil, fmt.Errorf("d2raster: initialize image resolver: %w", err)
	}

	// Render a single board without child-board composition metadata.
	board := *diagram
	board.Layers = nil
	board.Scenarios = nil
	board.Steps = nil

	doc, err := d2scenebuild.Build(ctx, &board, d2scenebuild.Options{
		Pad:             ro.Pad,
		Center:          ro.Center,
		ThemeID:         ro.ThemeID,
		ThemeOverrides:  ro.ThemeOverrides,
		MaxNodes:        defaultMaxNodes,
		MaxPathCommands: defaultMaxPathCommands,
		Sketch:          ro.Sketch != nil && *ro.Sketch,
		SketchBudget: d2scenebuild.SketchBudget{
			MaxOperationSets: defaultMaxNodes,
			MaxOperations:    defaultMaxPathCommands,
			MaxPathCommands:  defaultMaxPathCommands,
		},
		Fonts: &d2scenebuild.FontFallbackOptions{
			Resolver:            fontResolver,
			MaxAssets:           defaultMaxFontFacesPerText,
			MaxBytes:            defaultFontResolvedBytes,
			MaxRunesPerText:     defaultMaxTextRunesPerRun,
			MaxTotalRunes:       defaultMaxTextRunesPerRun,
			MaxCoverageChecks:   defaultMaxTextCoverage,
			MaxFontFacesPerText: defaultMaxFontFacesPerText,
			MaxShapingRuns:      defaultMaxTextShapingRuns,
			MaxShapedGlyphs:     defaultMaxPathCommands,
		},
		// The same limits as the d2 command, for SVG icons and LaTeX.
		Assets: &d2scenebuild.AssetOptions{
			Resolver: images,
			SVGImportLimits: d2svgimport.Limits{
				MaxBytes:              defaultMaxSVGBytes,
				MaxDecodedRasterBytes: 1 << 20,
				MaxDepth:              32,
				MaxElements:           2_048,
				MaxAttributes:         4_096,
				MaxAttributeBytes:     defaultMaxSVGBytes,
				MaxPathCommands:       16_384,
				MaxTransformFunctions: 512,
				MaxUseDepth:           8,
				MaxResources:          512,
			},
			SVGImportBudget: d2scenebuild.SVGImportBudget{
				MaxSourceBytes:          1 << 20,
				MaxElements:             4_096,
				MaxAttributes:           8_192,
				MaxAttributeBytes:       1 << 20,
				MaxPathCommands:         65_536,
				MaxTransformFunctions:   2_048,
				MaxDeclaredResources:    1_024,
				MaxExpandedUseInstances: 1_024,
			},
		},
		LinkBudget: d2scenebuild.LinkBudget{
			MaxRegions:     defaultMaxLinkRegions,
			MaxStringBytes: defaultMaxLinkStringBytes,
		},
		Appendix: ro.Appendix,
	})
	if err != nil {
		return nil, err
	}

	bg := ro.Background
	if bg == nil && !doc.TransparentBackground {
		bg = color.White
	}
	return internalraster.Render(ctx, doc, internalraster.FrameOptions{
		Scale:                 scale,
		Background:            bg,
		MaxWidth:              maxWidth,
		MaxHeight:             maxHeight,
		MaxPixels:             maxPixels,
		MaxNodes:              defaultMaxNodes,
		MaxDepth:              defaultMaxDepth,
		MaxPathCommands:       defaultMaxPathCommands,
		MaxTextRunesPerRun:    defaultMaxTextRunesPerRun,
		MaxFontFacesPerText:   defaultMaxFontFacesPerText,
		MaxTextCoverageChecks: defaultMaxTextCoverage,
		MaxTextShapingRuns:    defaultMaxTextShapingRuns,
		MaxAnimationTracks:    defaultMaxAnimationTracks,
		MaxAnimationKeyframes: defaultMaxAnimationKeys,
		MaxAssets:             defaultMaxAssets,
		MaxAssetBytes:         defaultMaxAssetBytes,
		MaxDecodedAssetBytes:  defaultMaxDecodedBytes,
		MaxImportDepth:        defaultMaxDepth,
		MaxOffscreenBytes:     defaultMaxOffscreenBytes,
		MaxEvenOddClipWork:    defaultMaxEvenOddClipWork,
		MaxScanlineWork:       defaultMaxScanlineWork,
	})
}

// RenderPNG rasterizes diagram and encodes the result as PNG bytes.
func RenderPNG(ctx context.Context, diagram *d2target.Diagram, opts *RenderOpts) ([]byte, error) {
	img, err := Render(ctx, diagram, opts)
	if err != nil {
		return nil, err
	}
	return internalraster.EncodePNG(ctx, img)
}
