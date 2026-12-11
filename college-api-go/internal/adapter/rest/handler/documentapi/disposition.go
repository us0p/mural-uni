package documentapi

import "strings"

const upperHex = "0123456789ABCDEF"

// ContentDisposition renders the header exactly as Spring 6.1's
// ContentDisposition.attachment().filename(name, UTF_8).build().toString():
// an RFC 2047 Q-encoded `filename` followed by an RFC 5987 `filename*`.
func ContentDisposition(name string) string {
	var b strings.Builder
	b.WriteString(`attachment; filename="=?UTF-8?Q?`)
	for i := range len(name) {
		c := name[i]
		switch {
		case c == ' ':
			b.WriteByte('_')
		case c >= 33 && c <= 126 && c != '=' && c != '?' && c != '_':
			b.WriteByte(c)
		default:
			b.WriteByte('=')
			b.WriteByte(upperHex[c>>4])
			b.WriteByte(upperHex[c&0xF])
		}
	}
	b.WriteString(`?="; filename*=UTF-8''`)
	for i := range len(name) {
		c := name[i]
		if isRFC5987AttrChar(c) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upperHex[c>>4])
		b.WriteByte(upperHex[c&0xF])
	}
	return b.String()
}

func isRFC5987AttrChar(c byte) bool {
	switch {
	case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		return true
	}
	return strings.IndexByte("!#$&+-.^_`|~", c) >= 0
}
