package svgposter

// attrSpan locates the raw name and quoted value within a start tag
// already accepted by encoding/xml. Keep the surrounding XML bytes verbatim.
type attrSpan struct {
	start, value, end int // end points at the closing quote
}

func startAttribute(tag []byte, name string) (attrSpan, bool) {
	var found attrSpan
	var ok bool
	visitStartAttributes(tag, func(_ int, key string, span attrSpan) bool {
		if key == name {
			found = span
			ok = true
			return false
		}
		return true
	})
	return found, ok
}

func visitStartAttributes(tag []byte, fn func(index int, key string, span attrSpan) bool) {
	if len(tag) == 0 || tag[0] != '<' {
		return
	}
	pos := 1
	space := func(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }
	for pos < len(tag) && !space(tag[pos]) && tag[pos] != '>' && tag[pos] != '/' {
		pos++
	}
	for index := 0; pos < len(tag); index++ {
		for pos < len(tag) && space(tag[pos]) {
			pos++
		}
		start := pos
		for pos < len(tag) && !space(tag[pos]) && tag[pos] != '=' && tag[pos] != '>' && tag[pos] != '/' {
			pos++
		}
		if pos == start {
			return
		}
		key := string(tag[start:pos])
		for pos < len(tag) && space(tag[pos]) {
			pos++
		}
		if pos == len(tag) || tag[pos] != '=' {
			return
		}
		pos++
		for pos < len(tag) && space(tag[pos]) {
			pos++
		}
		if pos == len(tag) || (tag[pos] != '"' && tag[pos] != '\'') {
			return
		}
		quote := tag[pos]
		pos++
		value := pos
		for pos < len(tag) && tag[pos] != quote {
			pos++
		}
		if pos == len(tag) {
			return
		}
		if !fn(index, key, attrSpan{start, value, pos}) {
			return
		}
		pos++
	}
}
