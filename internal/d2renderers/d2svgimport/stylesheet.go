package d2svgimport

import (
	"context"
	"strings"
)

// stylesheetRule is deliberately smaller than CSS. Every rule has
// one or more simple class selectors. All have equal specificity, so source order
// determines the cascade.
type stylesheetRule struct {
	classes      []string
	declarations map[string]string
}

// transformOriginRule tracks stylesheet rules that declare transform-origin or
// transform-box. Without a static transform on a matched element these
// properties are inert; if any matched element carries a static transform,
// import fails rather than rendering around the wrong pivot.
type transformOriginRule struct {
	classes  []string
	ids      []string
	tags     []string
	matchAll bool
	property string
}

type parsedStylesheet struct {
	rules                []stylesheetRule
	transformOriginRules []transformOriginRule
}

const maxStylesheetNesting = 8

func (i *svgImporter) compileStylesheets(root *svgElement) error {
	return i.walkElements(root, func(element, _ *svgElement) error {
		if element.name == "style" {
			if err := i.validateStyleElement(element); err != nil {
				return err
			}
			sheet, err := i.parseStylesheet(string(element.text))
			if err != nil {
				return err
			}
			i.stylesheetRules = append(i.stylesheetRules, sheet.rules...)
			i.transformOriginRules = append(i.transformOriginRules, sheet.transformOriginRules...)
		}
		return nil
	})
}

func (i *svgImporter) validateStyleElement(element *svgElement) error {
	for _, name := range element.attrOrder {
		if err := i.ctx.Err(); err != nil {
			return err
		}
		if name != "type" {
			return i.errorf("element <style> has unsupported attribute %q", displayXMLName(name))
		}
	}
	if len(element.children) != 0 {
		return i.errorf("element <style> cannot contain child elements")
	}
	if raw, ok := element.attrs["type"]; ok {
		value, err := trimSVGSpace(i.ctx, raw)
		if err != nil {
			return err
		}
		if !equalASCIIEqualFold(value, "text/css") {
			return i.errorf("element <style> has unsupported type")
		}
	}
	return nil
}

func (i *svgImporter) parseStylesheet(input string) (parsedStylesheet, error) {
	cleaned, err := i.stripCSSComments(input)
	if err != nil {
		return parsedStylesheet{}, err
	}
	return i.parseStylesheetBlock(cleaned, 0)
}

func (i *svgImporter) parseStylesheetBlock(input string, depth int) (parsedStylesheet, error) {
	if depth >= maxStylesheetNesting {
		return parsedStylesheet{}, i.errorf("CSS @media nesting exceeds limit")
	}

	var result parsedStylesheet
	offset := 0
	for {
		var err error
		offset, err = skipStylesheetSpace(i.ctx, input, offset)
		if err != nil {
			return parsedStylesheet{}, err
		}
		if offset == len(input) {
			return result, nil
		}
		if input[offset] == '}' {
			return parsedStylesheet{}, i.errorf("malformed stylesheet: unexpected closing brace")
		}

		selectorStart := offset
		for offset < len(input) && input[offset] != '{' {
			if offset&4095 == 0 {
				if err := i.ctx.Err(); err != nil {
					return parsedStylesheet{}, err
				}
			}
			if input[offset] == '}' {
				return parsedStylesheet{}, i.errorf("malformed stylesheet selector")
			}
			offset++
		}
		if offset == len(input) {
			return parsedStylesheet{}, i.errorf("malformed stylesheet: missing declaration block")
		}
		selector, err := trimSVGSpace(i.ctx, input[selectorStart:offset])
		if err != nil {
			return parsedStylesheet{}, err
		}
		if selector == "" {
			return parsedStylesheet{}, i.errorf("malformed stylesheet selector")
		}
		isKeyframes, err := i.isKeyframesPrelude(selector)
		if err != nil {
			return parsedStylesheet{}, err
		}
		if isKeyframes {
			// Keyframes cannot contribute base paint. Count braces outside CSS
			// strings so skipping them never consumes the following paint rule.
			_, _, offset, err = i.scanCSSBlock(input, offset, "unterminated CSS keyframes")
			if err != nil {
				return parsedStylesheet{}, err
			}
			continue
		}
		reducedMotion, ok, err := i.reducedMotionMediaKind(selector)
		if err != nil {
			return parsedStylesheet{}, err
		}
		if ok {
			bodyStart, bodyEnd, nextOffset, err := i.scanCSSBlock(input, offset, "unterminated CSS @media rule")
			if err != nil {
				return parsedStylesheet{}, err
			}
			inner, err := i.parseStylesheetBlock(input[bodyStart:bodyEnd], depth+1)
			if err != nil {
				return parsedStylesheet{}, err
			}
			if reducedMotion == "no-preference" {
				if len(inner.rules) != 0 {
					return parsedStylesheet{}, i.errorf("CSS @media (prefers-reduced-motion: no-preference) paint rules are unsupported")
				}
				result.transformOriginRules = append(result.transformOriginRules, inner.transformOriginRules...)
			} else {
				result.rules = append(result.rules, inner.rules...)
				result.transformOriginRules = append(result.transformOriginRules, inner.transformOriginRules...)
			}
			offset = nextOffset
			continue
		}
		if strings.HasPrefix(selector, "@") {
			return parsedStylesheet{}, i.errorf("CSS at-rules in <style> are unsupported")
		}
		offset++
		declarationStart := offset
		for offset < len(input) && input[offset] != '}' {
			if offset&4095 == 0 {
				if err := i.ctx.Err(); err != nil {
					return parsedStylesheet{}, err
				}
			}
			if input[offset] == '{' {
				return parsedStylesheet{}, i.errorf("malformed stylesheet declaration block")
			}
			offset++
		}
		if offset == len(input) {
			return parsedStylesheet{}, i.errorf("malformed stylesheet: unterminated declaration block")
		}
		declarations, transformOriginProperty, err := i.stylesheetDeclarations(input[declarationStart:offset])
		if err != nil {
			return parsedStylesheet{}, err
		}
		if len(declarations) == 0 {
			if transformOriginProperty != "" {
				originRule, err := i.parseTransformOriginRule(selector, transformOriginProperty)
				if err != nil {
					return parsedStylesheet{}, err
				}
				result.transformOriginRules = append(result.transformOriginRules, originRule)
			}
			offset++
			continue
		}
		var classes []string
		for part := range strings.SplitSeq(selector, ",") {
			part, err = trimSVGSpace(i.ctx, part)
			if err != nil {
				return parsedStylesheet{}, err
			}
			class, err := i.simpleClassSelector(part)
			if err != nil {
				return parsedStylesheet{}, err
			}
			classes = append(classes, class)
		}
		result.rules = append(result.rules, stylesheetRule{classes: classes, declarations: declarations})
		if transformOriginProperty != "" {
			result.transformOriginRules = append(result.transformOriginRules, transformOriginRule{
				classes:  classes,
				property: transformOriginProperty,
			})
		}
		offset++
	}
}

// stripCSSComments replaces CSS /* ... */ comments outside quoted strings with
// a single ASCII space so adjacent tokens cannot merge, and rejects
// unterminated or stray comment delimiters.
func (i *svgImporter) stripCSSComments(input string) (string, error) {
	var out strings.Builder
	last := 0
	var quote byte
	for index := 0; index < len(input); index++ {
		if index&4095 == 0 {
			if err := i.ctx.Err(); err != nil {
				return "", err
			}
		}
		c := input[index]
		if quote != 0 {
			if c == '\\' {
				if index+1 < len(input) {
					index++
				}
				continue
			}
			if c == quote || c == '\n' || c == '\r' || c == '\f' {
				quote = 0
			}
			continue
		}
		switch c {
		case '\\':
			if index+1 < len(input) {
				index++
			}
		case '\'', '"':
			quote = c
		case '/':
			if index+1 < len(input) && input[index+1] == '*' {
				out.WriteString(input[last:index])
				out.WriteByte(' ')
				index += 2
				closed := false
				for index+1 < len(input) {
					if index&4095 == 0 {
						if err := i.ctx.Err(); err != nil {
							return "", err
						}
					}
					if input[index] == '*' && input[index+1] == '/' {
						index++
						last = index + 1
						closed = true
						break
					}
					index++
				}
				if !closed {
					return "", i.errorf("unterminated CSS comment")
				}
			}
		case '*':
			if index+1 < len(input) && input[index+1] == '/' {
				return "", i.errorf("malformed CSS comment")
			}
		}
	}
	if err := i.ctx.Err(); err != nil {
		return "", err
	}
	if last == 0 && out.Len() == 0 {
		return input, nil
	}
	out.WriteString(input[last:])
	return out.String(), nil
}

func (i *svgImporter) scanCSSBlock(input string, offset int, unterminated string) (int, int, int, error) {
	bodyStart := offset + 1
	depth := 0
	var quote byte
	for ; offset < len(input); offset++ {
		if offset&4095 == 0 {
			if err := i.ctx.Err(); err != nil {
				return 0, 0, 0, err
			}
		}
		c := input[offset]
		if c == '\\' {
			offset++
			continue
		}
		if quote != 0 {
			if c == quote || c == '\n' || c == '\r' || c == '\f' {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return bodyStart, offset, offset + 1, nil
			}
		}
	}
	return 0, 0, 0, i.errorf("%s", unterminated)
}

func (i *svgImporter) isKeyframesPrelude(selector string) (bool, error) {
	var rest string
	for _, prefix := range []string{"@keyframes", "@-webkit-keyframes", "@-moz-keyframes", "@-o-keyframes"} {
		if hasASCIIEqualFoldPrefix(selector, prefix) && len(selector) > len(prefix) && isSVGListSpace(selector[len(prefix)]) {
			rest = selector[len(prefix):]
			break
		}
	}
	if rest == "" {
		return false, nil
	}
	name, err := trimSVGSpace(i.ctx, rest)
	if err != nil {
		return false, err
	}
	if name == "" {
		return false, nil
	}
	if len(name) >= 2 && (name[0] == '"' || name[0] == '\'') && name[len(name)-1] == name[0] {
		quote := name[0]
		for index := 1; index < len(name)-1; index++ {
			if index&4095 == 0 {
				if err := i.ctx.Err(); err != nil {
					return false, err
				}
			}
			if name[index] == '\\' {
				index++
				if index >= len(name)-1 {
					return false, nil
				}
				continue
			}
			if name[index] == quote || name[index] == '\n' || name[index] == '\r' || name[index] == '\f' {
				return false, nil
			}
		}
		return true, i.ctx.Err()
	}
	for index := 0; index < len(name); index++ {
		if index&4095 == 0 {
			if err := i.ctx.Err(); err != nil {
				return false, err
			}
		}
		c := name[index]
		if isSVGListSpace(c) || c == ';' || c == '@' || c == '"' || c == '\'' {
			return false, nil
		}
	}
	return true, i.ctx.Err()
}

// reducedMotionMediaKind classifies @media preludes that query only
// prefers-reduced-motion, returning "reduce" or "no-preference". Any compound,
// negated, comma-separated, or other media query returns ("", false, nil).
func (i *svgImporter) reducedMotionMediaKind(prelude string) (string, bool, error) {
	const prefix = "@media"
	if !hasASCIIEqualFoldPrefix(prelude, prefix) || len(prelude) == len(prefix) {
		return "", false, nil
	}
	if !isSVGListSpace(prelude[len(prefix)]) && prelude[len(prefix)] != '(' {
		return "", false, nil
	}
	rest, err := trimSVGSpace(i.ctx, prelude[len(prefix):])
	if err != nil {
		return "", false, err
	}
	if hasASCIIEqualFoldPrefix(rest, "all") && len(rest) > 3 && isSVGListSpace(rest[3]) {
		afterAll, err := trimSVGSpace(i.ctx, rest[3:])
		if err != nil {
			return "", false, err
		}
		if !hasASCIIEqualFoldPrefix(afterAll, "and") || len(afterAll) <= 3 || !isSVGListSpace(afterAll[3]) {
			return "", false, nil
		}
		rest, err = trimSVGSpace(i.ctx, afterAll[3:])
		if err != nil {
			return "", false, err
		}
	}
	if len(rest) < 2 || rest[0] != '(' || rest[len(rest)-1] != ')' {
		return "", false, nil
	}
	inner, err := trimSVGSpace(i.ctx, rest[1:len(rest)-1])
	if err != nil {
		return "", false, err
	}
	colon := -1
	for index := 0; index < len(inner); index++ {
		if index&4095 == 0 {
			if err := i.ctx.Err(); err != nil {
				return "", false, err
			}
		}
		switch inner[index] {
		case '(', ')', ',', ';':
			return "", false, nil
		case ':':
			if colon >= 0 {
				return "", false, nil
			}
			colon = index
		}
	}
	if colon < 0 {
		if equalASCIIEqualFold(inner, "prefers-reduced-motion") {
			return "reduce", true, nil
		}
		return "", false, nil
	}
	feature, err := trimSVGSpace(i.ctx, inner[:colon])
	if err != nil {
		return "", false, err
	}
	if !equalASCIIEqualFold(feature, "prefers-reduced-motion") {
		return "", false, nil
	}
	value, err := trimSVGSpace(i.ctx, inner[colon+1:])
	if err != nil {
		return "", false, err
	}
	switch {
	case equalASCIIEqualFold(value, "reduce"):
		return "reduce", true, nil
	case equalASCIIEqualFold(value, "no-preference"):
		return "no-preference", true, nil
	default:
		return "", false, nil
	}
}

func trimAnimationVendorPrefix(name string) string {
	for _, prefix := range []string{"-webkit-", "-moz-", "-o-", "-ms-"} {
		if trimmed, ok := strings.CutPrefix(name, prefix); ok {
			return trimmed
		}
	}
	return name
}

// Animation, transition, and compositing-hint declarations affect playback
// only. Other unsupported CSS must still produce an error rather than silently
// losing visible poster paint.
func isAnimationProperty(name string) bool {
	if name == "will-change" {
		return true
	}
	switch trimAnimationVendorPrefix(name) {
	case "animation", "animation-name", "animation-duration", "animation-timing-function", "animation-delay", "animation-iteration-count", "animation-direction", "animation-fill-mode", "animation-play-state", "animation-composition", "animation-timeline", "animation-range", "animation-range-start", "animation-range-end",
		"transition", "transition-property", "transition-duration", "transition-timing-function", "transition-delay", "transition-behavior":
		return true
	}
	return false
}

// transform-origin and transform-box are inert on elements with no static
// transform, but alter the pivot of any static transform. They are tracked
// separately and rejected whenever a matched element carries a static transform.
func isTransformOriginProperty(name string) bool {
	if name == "transform-box" {
		return true
	}
	return trimAnimationVendorPrefix(name) == "transform-origin"
}

func skipStylesheetSpace(ctx context.Context, input string, offset int) (int, error) {
	for offset < len(input) && isSVGListSpace(input[offset]) {
		offset++
		if offset&4095 == 0 {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
		}
	}
	return offset, ctx.Err()
}

func (i *svgImporter) simpleClassSelector(selector string) (string, error) {
	if len(selector) < 2 || selector[0] != '.' {
		if strings.HasPrefix(selector, "@") {
			return "", i.errorf("CSS at-rules in <style> are unsupported")
		}
		return "", i.errorf("unsupported stylesheet selector")
	}
	class := selector[1:]
	for index := 0; index < len(class); index++ {
		if index&4095 == 0 {
			if err := i.ctx.Err(); err != nil {
				return "", err
			}
		}
		character := class[index]
		first := index == 0
		if first {
			if !isASCIIAlpha(character) && character != '_' {
				return "", i.errorf("unsupported stylesheet selector")
			}
			continue
		}
		if !isASCIIAlpha(character) && (character < '0' || character > '9') && character != '_' && character != '-' {
			return "", i.errorf("unsupported stylesheet selector")
		}
	}
	if err := i.ctx.Err(); err != nil {
		return "", err
	}
	return class, nil
}

func (i *svgImporter) stylesheetDeclarations(input string) (map[string]string, string, error) {
	declarations := make(map[string]string)
	transformOriginProperty := ""
	for start := 0; start <= len(input); {
		if err := i.ctx.Err(); err != nil {
			return nil, "", err
		}
		end := start
		for end < len(input) && input[end] != ';' {
			end++
			if end&4095 == 0 {
				if err := i.ctx.Err(); err != nil {
					return nil, "", err
				}
			}
		}
		raw, err := trimSVGSpace(i.ctx, input[start:end])
		if err != nil {
			return nil, "", err
		}
		if end == len(input) {
			start = len(input) + 1
		} else {
			start = end + 1
		}
		if raw == "" {
			continue
		}

		colon := -1
		for index := 0; index < len(raw); index++ {
			if index&4095 == 0 {
				if err := i.ctx.Err(); err != nil {
					return nil, "", err
				}
			}
			if raw[index] == ':' {
				colon = index
				break
			}
		}
		if colon <= 0 {
			return nil, "", i.errorf("malformed stylesheet declaration")
		}
		property, err := trimSVGSpace(i.ctx, raw[:colon])
		if err != nil {
			return nil, "", err
		}
		value, err := trimSVGSpace(i.ctx, raw[colon+1:])
		if err != nil {
			return nil, "", err
		}
		if len(property) > 64 {
			return nil, "", i.errorf("malformed stylesheet declaration")
		}
		property = strings.ToLower(property)
		if !validCSSPropertyName(property) || value == "" {
			return nil, "", i.errorf("malformed stylesheet declaration")
		}
		if isAnimationProperty(property) {
			continue
		}
		if isTransformOriginProperty(property) {
			if transformOriginProperty == "" {
				transformOriginProperty = property
			}
			continue
		}
		if _, supported := presentationProperties[property]; !supported {
			return nil, "", i.errorf("unsupported stylesheet property %q", property)
		}
		if property == "transform" {
			return nil, "", i.errorf("unsupported stylesheet transform; use the transform presentation attribute")
		}
		for index := 0; index < len(value); index++ {
			if index&4095 == 0 {
				if err := i.ctx.Err(); err != nil {
					return nil, "", err
				}
			}
			if value[index] == '!' {
				return nil, "", i.errorf("unsupported !important in <style>")
			}
		}
		declarations[property] = value
	}
	return declarations, transformOriginProperty, i.ctx.Err()
}

func (i *svgImporter) parseTransformOriginRule(selector, property string) (transformOriginRule, error) {
	rule := transformOriginRule{property: property}
	for part := range strings.SplitSeq(selector, ",") {
		part, err := trimSVGSpace(i.ctx, part)
		if err != nil {
			return transformOriginRule{}, err
		}
		if class, err := i.simpleClassSelector(part); err == nil {
			rule.classes = append(rule.classes, class)
			continue
		} else if ctxErr := i.ctx.Err(); ctxErr != nil {
			return transformOriginRule{}, ctxErr
		}
		if id, ok, err := i.simpleIDSelector(part); err != nil {
			return transformOriginRule{}, err
		} else if ok {
			rule.ids = append(rule.ids, id)
			continue
		}
		if tag, ok, err := i.simpleTagSelector(part); err != nil {
			return transformOriginRule{}, err
		} else if ok {
			rule.tags = append(rule.tags, tag)
			continue
		}
		// Complex selectors conservatively match every element so a static
		// transform is never rendered around the wrong pivot.
		rule.matchAll = true
		return rule, nil
	}
	return rule, i.ctx.Err()
}

func (i *svgImporter) simpleIDSelector(selector string) (string, bool, error) {
	if len(selector) < 2 || selector[0] != '#' {
		return "", false, nil
	}
	id := selector[1:]
	for index := 0; index < len(id); index++ {
		if index&4095 == 0 {
			if err := i.ctx.Err(); err != nil {
				return "", false, err
			}
		}
		character := id[index]
		if index == 0 {
			if !isASCIIAlpha(character) && character != '_' {
				return "", false, nil
			}
			continue
		}
		if !isASCIIAlpha(character) && (character < '0' || character > '9') && character != '_' && character != '-' {
			return "", false, nil
		}
	}
	return id, true, i.ctx.Err()
}

func (i *svgImporter) simpleTagSelector(selector string) (string, bool, error) {
	if selector == "" {
		return "", false, nil
	}
	for index := 0; index < len(selector); index++ {
		if index&4095 == 0 {
			if err := i.ctx.Err(); err != nil {
				return "", false, err
			}
		}
		if !isASCIIAlpha(selector[index]) {
			return "", false, nil
		}
	}
	return selector, true, i.ctx.Err()
}

func (i *svgImporter) classTokens(element *svgElement) ([]string, map[string]struct{}, error) {
	raw, ok := element.attrs["class"]
	if !ok {
		return nil, nil, nil
	}
	classes := make([]string, 0, 1)
	seen := make(map[string]struct{})
	start := -1
	for offset := 0; offset <= len(raw); offset++ {
		if offset&4095 == 0 {
			if err := i.ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		separator := offset == len(raw) || isSVGListSpace(raw[offset])
		if !separator {
			if start < 0 {
				start = offset
			}
			continue
		}
		if start < 0 {
			continue
		}
		class := raw[start:offset]
		if _, duplicate := seen[class]; !duplicate {
			seen[class] = struct{}{}
			classes = append(classes, class)
		}
		start = -1
	}
	return classes, seen, i.ctx.Err()
}

func elementHasClass(element *svgElement, class string) bool {
	_, ok := element.classSet[class]
	return ok
}

func (rule stylesheetRule) matches(element *svgElement) bool {
	for _, class := range rule.classes {
		if elementHasClass(element, class) {
			return true
		}
	}
	return false
}

func (rule transformOriginRule) matches(element *svgElement) bool {
	if rule.matchAll {
		return true
	}
	for _, class := range rule.classes {
		if elementHasClass(element, class) {
			return true
		}
	}
	if id, ok := element.attrs["id"]; ok {
		for _, candidate := range rule.ids {
			if id == candidate {
				return true
			}
		}
	}
	for _, tag := range rule.tags {
		if equalASCIIEqualFold(element.name, tag) {
			return true
		}
	}
	return false
}
