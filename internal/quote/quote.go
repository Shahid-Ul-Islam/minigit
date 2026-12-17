// Package quote implements Git's C-style quoting of path names, used when
// a path contains quotes, backslashes, control characters or non-ASCII
// bytes (core.quotePath = true).
package quote

import "strings"

func needs(s string, space bool) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == '"' || c == '\\' || c >= 0x7f || (space && c == ' ') {
			return true
		}
	}
	return false
}

// C returns s unchanged if it needs no quoting, else a double-quoted
// string with C escapes, exactly as git writes it.
func C(s string) string {
	if !needs(s, false) {
		return s
	}
	return quoteAll(s)
}

// CSpace is C, but a space also forces quoting, as in git status --short
// and --porcelain output where " -> " separates rename sources.
func CSpace(s string) string {
	if !needs(s, true) {
		return s
	}
	return quoteAll(s)
}

func quoteAll(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\a':
			b.WriteString(`\a`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\v':
			b.WriteString(`\v`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		default:
			if c < 0x20 || c >= 0x7f {
				b.WriteByte('\\')
				b.WriteByte('0' + c>>6)
				b.WriteByte('0' + (c>>3)&7)
				b.WriteByte('0' + c&7)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Prefixed quotes prefix+s as one unit, as git does for "a/<path>" in
// diff headers.
func Prefixed(prefix, s string) string { return C(prefix + s) }
