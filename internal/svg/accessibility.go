package svg

import "strings"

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

	ids := make([]string, 0, 2)
	var elements strings.Builder
	if title != "" {
		titleID := ScopedID("", idPrefix, "-title").String()
		ids = append(ids, titleID)
		elements.WriteString(OpenElement("title", Attr("id", titleID)))
		elements.WriteString(EscapeText(title))
		elements.WriteString(CloseElement("title"))
	}
	if description != "" {
		descID := ScopedID("", idPrefix, "-desc").String()
		ids = append(ids, descID)
		elements.WriteString(OpenElement("desc", Attr("id", descID)))
		elements.WriteString(EscapeText(description))
		elements.WriteString(CloseElement("desc"))
	}

	if len(ids) == 2 {
		return []Attribute{Attr("role", "img"), Attr("aria-labelledby", ids[0]), Attr("aria-describedby", ids[1])}, elements.String()
	}
	attrs := []Attribute{
		Attr("role", "img"),
		Attr("aria-labelledby", ids[0]),
		// The only text already names the image. Without an explicit empty
		// description, Chromium also exposes that text as the description.
		Attr("aria-description", ""),
	}
	return attrs, elements.String()
}
