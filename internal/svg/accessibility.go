package svg

import (
	"cmp"
	"strings"
)

// AccessibleMetadata returns root <svg> accessibility attributes and leading
// <title>/<desc> child elements for a diagram figure. When neither title nor
// description has non-whitespace text, it returns nil and an empty string so
// unlabeled diagrams do not set role="img" without an accessible name.
//
// Element IDs are prefixed with idPrefix (defaulting to "d2") so multiple
// inline SVGs on the same document never collide on bare "title" or "desc" IDs.
func AccessibleMetadata(idPrefix, title, description string) ([]Attribute, string) {
	return AccessibleFigure(idPrefix, title, description, "")
}

// AccessibleFigure uses an optional generated description only for a named
// figure. Keep the longer reading separate from the accessible name.
func AccessibleFigure(idPrefix, title, description, fallback string) ([]Attribute, string) {
	title = strings.TrimSpace(title)
	description = strings.TrimSpace(description)
	if title != "" && description == "" && strings.TrimSpace(fallback) != "" {
		description = fallback
	}
	if title == "" && description == "" {
		return nil, ""
	}
	if idPrefix == "" {
		idPrefix = "d2"
	}

	titleID, titleElement := accessibleElement(idPrefix, "title", title)
	descID, descElement := accessibleElement(idPrefix, "desc", description)
	var descAttr Attribute
	if titleID != "" && descID != "" {
		descAttr = Attr("aria-describedby", descID)
	} else {
		// The only text already names the image. Without an explicit empty
		// description, Chromium also exposes that text as the description.
		descAttr = Attr("aria-description", "")
	}
	attrs := []Attribute{
		Attr("role", "img"),
		Attr("aria-labelledby", cmp.Or(titleID, descID)),
		descAttr,
	}
	return attrs, titleElement + descElement
}

func accessibleElement(prefix, tag, text string) (id, element string) {
	if text == "" {
		return "", ""
	}
	id = ScopedID("", prefix, "-"+tag).String()
	return id, OpenElement(tag, Attr("id", id)) + EscapeText(text) + CloseElement(tag)
}
