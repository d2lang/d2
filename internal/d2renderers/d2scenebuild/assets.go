package d2scenebuild

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2renderers/d2image"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/d2svgimport"
	"github.com/d2lang/d2/internal/imageasset"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
)

var defaultImageAspect = d2scene.AspectRatio{
	Align: d2scene.AlignXMidYMid,
	Fit:   d2scene.AspectMeet,
}

const unavailableImageAssetID d2scene.AssetID = "image:unavailable"

func (b *builder) preflightAssets() error {
	for _, targetShape := range b.diagram.Shapes {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		if !shapeAssetIsEmitted(targetShape) {
			continue
		}
		if _, err := b.resolveImageAsset(fmt.Sprintf("shape %q", targetShape.ID), targetShape.Icon.String()); err != nil {
			return err
		}
	}
	for _, targetShape := range b.diagram.Shapes {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		if targetShape.Opacity == 0 || targetShape.Label == "" || targetShape.Language != "latex" {
			continue
		}
		if _, err := b.resolveLatexAsset(fmt.Sprintf("shape %q", targetShape.ID), targetShape.Label, targetShape.GetFontColor()); err != nil {
			return err
		}
	}
	for _, connection := range b.diagram.Connections {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		if connection.Icon == nil {
			continue
		}
		if _, err := b.resolveImageAsset(fmt.Sprintf("connection %q", connection.ID), connection.Icon.String()); err != nil {
			return err
		}
	}
	for _, connection := range b.diagram.Connections {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		if connection.Opacity == 0 || connection.Label == "" || connection.Language != "latex" {
			continue
		}
		if _, err := b.resolveLatexAsset(fmt.Sprintf("connection %q", connection.ID), connection.Label, connection.Color); err != nil {
			return err
		}
	}
	if b.diagram.Legend != nil {
		for index, targetShape := range b.diagram.Legend.Shapes {
			if err := b.ctx.Err(); err != nil {
				return err
			}
			if targetShape.Label == "" {
				continue
			}
			icon := legendShapeIconTarget(index, targetShape)
			if !shapeAssetIsEmitted(icon) {
				continue
			}
			if _, err := b.resolveImageAsset(legendShapeObject(index, targetShape.ID), icon.Icon.String()); err != nil {
				return err
			}
		}
	}
	return nil
}

// shapeAssetIsEmitted reports whether a shape contributes an image asset.
// Image, class, and table shapes retain their image when opacity is zero;
// ordinary and code icons do not.
func shapeAssetIsEmitted(targetShape d2target.Shape) bool {
	if targetShape.Icon == nil {
		return false
	}
	return targetShape.Opacity != 0 || targetShape.Type == d2target.ShapeImage ||
		targetShape.Type == d2target.ShapeClass || targetShape.Type == d2target.ShapeSQLTable
}

func (b *builder) resolveImageAsset(object, source string) (d2scene.AssetID, error) {
	if id := b.sourceAssetIDs[source]; id != "" {
		return id, nil
	}
	if b.options.Assets == nil || b.options.Assets.Resolver == nil {
		return "", unsupported(object, "image/icon asset without a configured resolver")
	}
	resource, err := b.options.Assets.Resolver.ResolveReference(b.ctx, source)
	if err != nil {
		if ctxErr := b.ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		if errors.Is(err, imageasset.ErrUnavailable) {
			return b.resolveUnavailableImageAsset(source, err)
		}
		return "", fmt.Errorf("scene: %s image asset: %w", object, err)
	}
	if resource == nil {
		return "", fmt.Errorf("scene: %s image asset resolver returned nil", object)
	}
	data, err := resource.BytesContext(b.ctx)
	if err != nil {
		return "", fmt.Errorf("scene: %s image asset copy: %w", object, err)
	}
	digest, err := hashImageAsset(b.ctx, resource.Kind(), resource.MIMEType(), data)
	if err != nil {
		return "", fmt.Errorf("scene: %s image asset hash: %w", object, err)
	}
	if id := b.assetIDs[digest]; id != "" {
		b.sourceAssetIDs[source] = id
		return id, nil
	}

	id := d2scene.AssetID(fmt.Sprintf("image:%x", digest[:]))
	var asset d2scene.Asset
	switch resource.Kind() {
	case imageasset.KindRaster:
		asset = d2scene.RasterAsset{
			MIMEType:     resource.MIMEType(),
			Data:         data,
			PixelWidth:   resource.PixelWidth(),
			PixelHeight:  resource.PixelHeight(),
			DecodedBytes: resource.DecodedBytes(),
		}
	case imageasset.KindSVG:
		limits, err := b.remainingSVGImportLimits(object)
		if err != nil {
			return "", err
		}
		result, err := d2svgimport.ImportNode(b.ctx, source, data, limits)
		if err != nil {
			return "", fmt.Errorf("scene: %s SVG asset: %w", object, err)
		}
		if err := b.reserveSVGImport(object, result.Metrics); err != nil {
			return "", err
		}
		if err := b.mergeSVGImportAssets(object, result.Assets); err != nil {
			return "", err
		}
		content := d2scene.NewNode(nil)
		content.ID = string(id) + ":content"
		content.Transform = result.ViewportTransform
		content.Children = []*d2scene.Node{result.Root}

		viewport := d2scene.Box{Width: result.Width, Height: result.Height}
		root := d2scene.NewNode(nil)
		root.ID = string(id) + ":viewport"
		root.Clip = boxClip(viewport)
		root.Children = []*d2scene.Node{content}
		asset = d2scene.VectorAsset{ViewBox: viewport, Root: root}
	default:
		return "", fmt.Errorf("scene: %s image asset has unsupported resolved kind %s", object, resource.Kind())
	}
	b.assets[id] = asset
	b.assetIDs[digest] = id
	b.sourceAssetIDs[source] = id
	return id, nil
}

// UnavailableImageSVG is the built-in missing-image icon shared by native
// exports and their SVG previews.
const UnavailableImageSVG = `<svg xmlns="http://www.w3.org/2000/svg" id="image-unavailable" width="64" height="64" viewBox="0 0 64 64">
  <path id="image-unavailable:page" d="M7 3H42L57 18V61H7Z" fill="#f7f8fa" stroke="#7b838c" stroke-width="2" stroke-linejoin="round"/>
  <rect id="image-unavailable:sky" x="13" y="23" width="38" height="30" fill="#b8d7f2"/>
  <circle id="image-unavailable:sun" cx="23" cy="31" r="4" fill="#fff"/>
  <path id="image-unavailable:hills" d="M13 49L24 37L32 45L39 39L51 49V53H13Z" fill="#55b94b"/>
  <path id="image-unavailable:break" d="M37 54L51 40" fill="none" stroke="#f7f8fa" stroke-width="5" stroke-linecap="square"/>
  <rect id="image-unavailable:image-outline" x="13" y="23" width="38" height="30" fill="none" stroke="#7b838c" stroke-linejoin="round"/>
  <path id="image-unavailable:fold" d="M42 3V18H57" fill="none" stroke="#7b838c" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`

func (b *builder) resolveUnavailableImageAsset(source string, cause error) (d2scene.AssetID, error) {
	if _, ok := b.assets[unavailableImageAssetID]; !ok {
		// The fixed built-in icon is independent of the user's SVG import budget.
		icon, err := d2svgimport.ImportNode(b.ctx, string(unavailableImageAssetID), []byte(UnavailableImageSVG), d2svgimport.Limits{
			MaxBytes:              len(UnavailableImageSVG),
			MaxDepth:              4,
			MaxElements:           32,
			MaxAttributes:         64,
			MaxAttributeBytes:     len(UnavailableImageSVG),
			MaxPathCommands:       128,
			MaxTransformFunctions: 1,
			MaxUseDepth:           1,
			MaxResources:          8,
		})
		if err != nil {
			return "", err
		}
		b.assets[unavailableImageAssetID] = d2scene.VectorAsset{ViewBox: icon.ViewBox, Root: icon.Root}
	}
	if missing := b.options.Assets.UnavailableImages; missing != nil {
		missing[source] = struct{}{}
	}
	if notify := b.options.Assets.OnUnavailableImage; notify != nil {
		notify(cause)
	}
	b.sourceAssetIDs[source] = unavailableImageAssetID
	return unavailableImageAssetID, nil
}

// mergeSVGImportAssets transfers the importer's owned, immutable embedded
// raster resources into the document asset table. Sorting makes cancellation
// and collision failures deterministic even though Result.Assets is a map.
// The importer content-addresses these resources, so an existing equal entry
// is a normal cross-SVG deduplication while unequal content is an invariant
// violation rather than something that may be silently overwritten.
func (b *builder) mergeSVGImportAssets(object string, imported map[d2scene.AssetID]d2scene.Asset) error {
	ids := make([]string, 0, len(imported))
	for id := range imported {
		ids = append(ids, string(id))
	}
	sort.Strings(ids)

	type pendingAsset struct {
		id    d2scene.AssetID
		asset d2scene.RasterAsset
	}
	pending := make([]pendingAsset, 0, len(ids))
	for _, rawID := range ids {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		id := d2scene.AssetID(rawID)
		asset, ok := imported[id].(d2scene.RasterAsset)
		if !ok {
			return fmt.Errorf("scene: %s SVG asset %q has unsupported imported resource type %T", object, id, imported[id])
		}
		if existing, exists := b.assets[id]; exists {
			existingRaster, ok := existing.(d2scene.RasterAsset)
			if !ok || !equalRasterAsset(existingRaster, asset) {
				return fmt.Errorf("scene: %s SVG asset %q collides with a different document resource", object, id)
			}
			continue
		}
		pending = append(pending, pendingAsset{id: id, asset: asset})
	}
	for _, entry := range pending {
		b.assets[entry.id] = entry.asset
	}
	return nil
}

func equalRasterAsset(left, right d2scene.RasterAsset) bool {
	return left.MIMEType == right.MIMEType && left.PixelWidth == right.PixelWidth &&
		left.PixelHeight == right.PixelHeight && left.DecodedBytes == right.DecodedBytes &&
		bytes.Equal(left.Data, right.Data)
}

func hashImageAsset(ctx context.Context, kind imageasset.Kind, mimeType string, data []byte) ([sha256.Size]byte, error) {
	hash := sha256.New()
	_, _ = hash.Write([]byte{byte(kind), 0})
	_, _ = hash.Write([]byte(mimeType))
	_, _ = hash.Write([]byte{0})
	const chunkBytes = 32 << 10
	for offset := 0; offset < len(data); offset += chunkBytes {
		if err := ctx.Err(); err != nil {
			return [sha256.Size]byte{}, err
		}
		end := offset + chunkBytes
		if end > len(data) {
			end = len(data)
		}
		_, _ = hash.Write(data[offset:end])
	}
	if err := ctx.Err(); err != nil {
		return [sha256.Size]byte{}, err
	}
	var digest [sha256.Size]byte
	copy(digest[:], hash.Sum(nil))
	return digest, nil
}

func (b *builder) remainingSVGImportLimits(object string) (d2svgimport.Limits, error) {
	budget := b.options.Assets.SVGImportBudget
	if budget.MaxSourceBytes <= 0 || budget.MaxElements <= 0 || budget.MaxAttributes <= 0 || budget.MaxAttributeBytes <= 0 ||
		budget.MaxPathCommands <= 0 || budget.MaxTransformFunctions <= 0 ||
		budget.MaxDeclaredResources <= 0 || budget.MaxExpandedUseInstances <= 0 {
		return d2svgimport.Limits{}, fmt.Errorf("scene: %s SVG asset requires positive document-wide import budgets", object)
	}
	type remainingLimit struct {
		name      string
		remaining int
		apply     func(*d2svgimport.Limits, int)
	}
	limits := b.options.Assets.SVGImportLimits
	remaining := []remainingLimit{
		{"source bytes", budget.MaxSourceBytes - b.svgSourceBytes, func(value *d2svgimport.Limits, maximum int) { value.MaxBytes = minInt(value.MaxBytes, maximum) }},
		{"element count", budget.MaxElements - b.svgElements, func(value *d2svgimport.Limits, maximum int) { value.MaxElements = minInt(value.MaxElements, maximum) }},
		{"attribute count", budget.MaxAttributes - b.svgAttributes, func(value *d2svgimport.Limits, maximum int) {
			value.MaxAttributes = minInt(value.MaxAttributes, maximum)
		}},
		{"attribute bytes", budget.MaxAttributeBytes - b.svgAttributeBytes, func(value *d2svgimport.Limits, maximum int) {
			value.MaxAttributeBytes = minInt(value.MaxAttributeBytes, maximum)
		}},
		{"path command count", budget.MaxPathCommands - b.svgCommands, func(value *d2svgimport.Limits, maximum int) {
			value.MaxPathCommands = minInt(value.MaxPathCommands, maximum)
		}},
		{"transform function count", budget.MaxTransformFunctions - b.svgTransforms, func(value *d2svgimport.Limits, maximum int) {
			value.MaxTransformFunctions = minInt(value.MaxTransformFunctions, maximum)
		}},
		{"declared resource count", budget.MaxDeclaredResources - b.svgDeclaredResources, func(value *d2svgimport.Limits, maximum int) { value.MaxResources = minInt(value.MaxResources, maximum) }},
		{"expanded use instance count", budget.MaxExpandedUseInstances - b.svgExpandedUseInstances, func(value *d2svgimport.Limits, maximum int) { value.MaxResources = minInt(value.MaxResources, maximum) }},
	}
	for _, item := range remaining {
		if item.remaining <= 0 {
			return d2svgimport.Limits{}, fmt.Errorf("scene: %s SVG asset has no remaining cumulative %s budget", object, item.name)
		}
		item.apply(&limits, item.remaining)
	}
	return limits, nil
}

func (b *builder) reserveSVGImport(object string, metrics d2svgimport.Metrics) error {
	budget := b.options.Assets.SVGImportBudget
	elements := maxInt(metrics.ParsedElements, metrics.EmittedElements)
	commands := maxInt(metrics.ParsedPathCommands, metrics.EmittedPathCommands)
	type charge struct {
		name   string
		amount int
		used   int
		limit  int
	}
	charges := []charge{
		{"source bytes", metrics.SourceBytes, b.svgSourceBytes, budget.MaxSourceBytes},
		{"element count", elements, b.svgElements, budget.MaxElements},
		{"attribute count", metrics.ParsedAttributes, b.svgAttributes, budget.MaxAttributes},
		{"attribute bytes", metrics.ParsedAttributeBytes, b.svgAttributeBytes, budget.MaxAttributeBytes},
		{"path command count", commands, b.svgCommands, budget.MaxPathCommands},
		{"transform function count", metrics.ParsedTransformFuncs, b.svgTransforms, budget.MaxTransformFunctions},
		{"declared resource count", metrics.DeclaredResources, b.svgDeclaredResources, budget.MaxDeclaredResources},
		{"expanded use instance count", metrics.ExpandedUseInstances, b.svgExpandedUseInstances, budget.MaxExpandedUseInstances},
	}
	for _, item := range charges {
		if item.amount > item.limit-item.used {
			return fmt.Errorf("scene: %s SVG asset causes cumulative %s to exceed limit %d", object, item.name, item.limit)
		}
	}
	b.svgSourceBytes += metrics.SourceBytes
	b.svgElements += elements
	b.svgAttributes += metrics.ParsedAttributes
	b.svgAttributeBytes += metrics.ParsedAttributeBytes
	b.svgCommands += commands
	b.svgTransforms += metrics.ParsedTransformFuncs
	b.svgDeclaredResources += metrics.DeclaredResources
	b.svgExpandedUseInstances += metrics.ExpandedUseInstances
	return nil
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}

func (b *builder) buildImageNode(object, nodeID, source string, box d2scene.Box, radius float64, svgImageShapeClip bool) (*d2scene.Node, error) {
	assetID, err := b.resolveImageAsset(object, source)
	if err != nil {
		return nil, err
	}
	node := d2scene.NewNode(d2scene.Image{Asset: assetID, Box: box, Aspect: defaultImageAspect})
	node.ID = nodeID
	radius = clampBorderRadius(radius, box.Width, box.Height)
	if radius > 0 {
		if svgImageShapeClip {
			node.Clip = imageShapeClip(box, radius)
		} else {
			node.Clip = roundedBoxClip(box, radius)
		}
	}
	return node, nil
}

func (b *builder) buildShapeImage(targetShape d2target.Shape) (*d2scene.Node, error) {
	object := fmt.Sprintf("shape %q", targetShape.ID)
	if targetShape.Icon == nil {
		return nil, invalidField(object, "icon", nil, "must identify an image source for an image shape")
	}
	node, err := b.buildImageNode(object, targetShape.ID+":image", targetShape.Icon.String(), d2scene.Box{
		X: float64(targetShape.Pos.X), Y: float64(targetShape.Pos.Y),
		Width: float64(targetShape.Width), Height: float64(targetShape.Height),
	}, float64(targetShape.IconBorderRadius), true)
	if err != nil {
		return nil, err
	}
	image := node.Primitive.(d2scene.Image)
	image.Aspect = d2image.Aspect(targetShape.ImageFit, targetShape.ImagePosition)
	node.Primitive = image
	return node, nil
}

func (b *builder) buildShapeIcon(targetShape d2target.Shape, structured bool) (*d2scene.Node, error) {
	if targetShape.Icon == nil || targetShape.Type == d2target.ShapeImage {
		return nil, nil
	}
	object := fmt.Sprintf("shape %q", targetShape.ID)
	position := label.FromString(targetShape.IconPosition)
	if !position.IsShapePosition() && !targetShape.HasSequenceTitleIcon() {
		return nil, invalidField(object, "iconPosition", targetShape.IconPosition, "must identify a supported icon position")
	}
	var icon *geo.Box
	radius := float64(targetShape.IconBorderRadius)
	if structured {
		// Class and SQL table rendering uses the raw target box, including for
		// positions that ordinary shapes place in an inner box.
		box := geo.NewBox(
			geo.NewPoint(float64(targetShape.Pos.X), float64(targetShape.Pos.Y)),
			float64(targetShape.Width), float64(targetShape.Height),
		)
		size := float64(d2target.GetIconSize(box, targetShape.IconPosition))
		icon = geo.NewBox(position.GetPointOnBox(box, label.PADDING, size, size), size, size)
		// The dedicated class/table SVG paths do not apply IconBorderRadius.
		radius = 0
	} else {
		icon = targetShape.IconBounds(targetGeometry(targetShape))
	}
	if icon.TopLeft == nil {
		return nil, invalidField(object, "iconPosition", targetShape.IconPosition, "must identify a supported icon position")
	}
	return b.buildImageNode(object, targetShape.ID+":icon", targetShape.Icon.String(), d2scene.Box{
		X: icon.TopLeft.X, Y: icon.TopLeft.Y, Width: icon.Width, Height: icon.Height,
	}, radius, false)
}

// connectionIcon paints upright artwork in the supplied coordinate system.
func (b *builder) connectionIcon(c d2target.Connection, id string, center geo.Point, fill d2scene.Paint) (*d2scene.Node, error) {
	size := float64(c.IconSize())
	if c.Icon == nil {
		object := fmt.Sprintf("connection %q", c.ID)
		labeled := c.IconLabel != ""
		shapeFill := fill
		if labeled {
			var err error
			shapeFill, err = b.paint(color.B6, object+" icon fill")
			if err != nil {
				return nil, err
			}
		}
		if c.IconFill != "" {
			var err error
			shapeFill, err = b.paint(c.IconFill, object+" icon fill")
			if err != nil {
				return nil, err
			}
		}
		strokeWidth := c.IconBadgeStrokeWidth()
		strokeRaw := ""
		if labeled {
			strokeRaw = color.B1
		}
		if c.IconStroke != "" {
			strokeRaw = c.IconStroke
			if strokeWidth == 0 {
				strokeWidth = 1.5
			}
		}
		var shapeStroke *d2scene.Stroke
		if strokeWidth > 0 && strokeRaw != "" {
			strokePaint, err := b.paint(strokeRaw, object+" icon stroke")
			if err != nil {
				return nil, err
			}
			if strokePaint != nil {
				shapeStroke = &d2scene.Stroke{
					Paint: strokePaint, Width: strokeWidth,
					Cap: d2scene.CapButt, Join: d2scene.JoinRound, MiterLimit: 4,
				}
			}
		}
		var artwork d2scene.Primitive
		if vertices := c.IconPolygon(center); len(vertices) != 0 {
			points := make([]d2scene.Point, len(vertices))
			for i, vertex := range vertices {
				points[i] = d2scene.Point(vertex)
			}
			artwork = polygonPath(points, shapeFill, shapeStroke)
		} else {
			radius := c.IconCircleRadius()
			artwork = d2scene.Ellipse{Center: d2scene.Point(center), RadiusX: radius, RadiusY: radius, Fill: shapeFill, Stroke: shapeStroke}
		}
		if !labeled {
			node := d2scene.NewNode(artwork)
			node.ID = id
			return node, nil
		}
		fontRaw := color.N1
		if c.IconFontColor != "" {
			fontRaw = c.IconFontColor
		}
		fontPaint, err := b.paint(fontRaw, object+" icon font color")
		if err != nil {
			return nil, err
		}
		font, err := b.markdownFont(textmeasure.MarkdownFontSemibold, b.diagram.ResolveFontFamily("default"), b.diagram.ResolveFontFamily("mono"), float64(c.IconLabelFontSize()))
		if err != nil {
			return nil, fmt.Errorf("scene: %s icon label font: %w", object, err)
		}
		shapeNode := d2scene.NewNode(artwork)
		shapeNode.ID = id + ":shape"
		textCenter := c.IconLabelCenter(center)
		half := size / 2
		textNode := d2scene.NewNode(d2scene.TextRun{
			Text:   c.IconLabel,
			Origin: d2scene.Point{X: textCenter.X, Y: c.IconLabelBaseline(center)},
			Anchor: d2scene.AnchorMiddle,
			Font:   font,
			Fill:   fontPaint,
			Ink:    d2scene.NewBounds(center.X-half, center.Y-half, center.X+half, center.Y+half),
		})
		textNode.ID = id + ":label"
		group := d2scene.NewNode(nil)
		group.ID = id
		group.Children = []*d2scene.Node{shapeNode, textNode}
		return group, nil
	}
	return b.buildImageNode(fmt.Sprintf("connection %q", c.ID), id, c.Icon.String(), d2scene.Box{
		X: center.X - size/2, Y: center.Y - size/2, Width: size, Height: size,
	}, c.IconBorderRadius, false)
}

func boxClip(box d2scene.Box) *d2scene.Clip {
	return &d2scene.Clip{Path: d2scene.Path{Commands: []d2scene.PathCommand{
		d2scene.MoveTo(box.X, box.Y),
		d2scene.LineTo(box.X+box.Width, box.Y),
		d2scene.LineTo(box.X+box.Width, box.Y+box.Height),
		d2scene.LineTo(box.X, box.Y+box.Height),
		d2scene.ClosePath(),
	}}, Transform: d2scene.Identity()}
}

func roundedBoxClip(box d2scene.Box, radius float64) *d2scene.Clip {
	left, top := box.X, box.Y
	right, bottom := box.X+box.Width, box.Y+box.Height
	return &d2scene.Clip{Path: d2scene.Path{Commands: []d2scene.PathCommand{
		d2scene.MoveTo(left+radius, top),
		d2scene.LineTo(right-radius, top),
		d2scene.ArcTo(radius, radius, 0, false, true, right, top+radius),
		d2scene.LineTo(right, bottom-radius),
		d2scene.ArcTo(radius, radius, 0, false, true, right-radius, bottom),
		d2scene.LineTo(left+radius, bottom),
		d2scene.ArcTo(radius, radius, 0, false, true, left, bottom-radius),
		d2scene.LineTo(left, top+radius),
		d2scene.ArcTo(radius, radius, 0, false, true, left+radius, top),
		d2scene.ClosePath(),
	}}, Transform: d2scene.Identity()}
}

// imageShapeClip uses smooth cubics whose first control is the current endpoint
// after each line, rather than true quarter-circle arcs.
func imageShapeClip(box d2scene.Box, radius float64) *d2scene.Clip {
	left, top := box.X, box.Y
	right, bottom := box.X+box.Width, box.Y+box.Height
	return &d2scene.Clip{Path: d2scene.Path{Commands: []d2scene.PathCommand{
		d2scene.MoveTo(left, top+radius),
		d2scene.LineTo(left, top+radius),
		d2scene.CubicTo(left, top+radius, left, top, left+radius, top),
		d2scene.LineTo(right-radius, top),
		d2scene.LineTo(right-radius, top),
		d2scene.CubicTo(right-radius, top, right, top, right, top+radius),
		d2scene.LineTo(right, bottom-radius),
		d2scene.CubicTo(right, bottom-radius, right, bottom, right-radius, bottom),
		d2scene.LineTo(left+radius, bottom),
		d2scene.CubicTo(left+radius, bottom, left, bottom, left, bottom-radius),
		d2scene.LineTo(left, top+radius),
		d2scene.ClosePath(),
	}}, Transform: d2scene.Identity()}
}
