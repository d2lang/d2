package svg

import "github.com/d2lang/d2/lib/version"

// VersionAttribute identifies the generator on the outermost SVG, independently
// of the XML declaration. Use the same spelling in HTML and XML.
func VersionAttribute(omit *bool) string {
	if omit != nil && *omit {
		return ""
	}
	return RenderAttributes(Attr("data-d2-version", version.Version))
}
