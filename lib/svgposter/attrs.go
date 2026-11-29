package svgposter

// startAttribute locates the raw name and quoted value within a start tag
// already accepted by encoding/xml. Keep the surrounding XML bytes verbatim.
type attrSpan struct {
	start, value, end int // end points at the closing quote
}

func startAttribute(tag []byte, name string) (attrSpan, bool) {
	pos := 1
	space := func(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }
	for pos < len(tag) && !space(tag[pos]) && tag[pos] != '>' && tag[pos] != '/' {
		pos++
	}
	for pos < len(tag) {
		for pos < len(tag) && space(tag[pos]) {
			pos++
		}
		start := pos
		for pos < len(tag) && !space(tag[pos]) && tag[pos] != '=' && tag[pos] != '>' && tag[pos] != '/' {
			pos++
		}
		if pos == start {
			return attrSpan{}, false
		}
		key := string(tag[start:pos])
		for pos < len(tag) && space(tag[pos]) {
			pos++
		}
		if pos == len(tag) || tag[pos] != '=' {
			return attrSpan{}, false
		}
		pos++
		for pos < len(tag) && space(tag[pos]) {
			pos++
		}
		if pos == len(tag) || (tag[pos] != '"' && tag[pos] != '\'') {
			return attrSpan{}, false
		}
		quote := tag[pos]
		pos++
		value := pos
		for pos < len(tag) && tag[pos] != quote {
			pos++
		}
		if pos == len(tag) {
			return attrSpan{}, false
		}
		if key == name {
			return attrSpan{start, value, pos}, true
		}
		pos++
	}
	return attrSpan{}, false
}
