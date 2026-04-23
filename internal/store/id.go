package store

import (
	"crypto/rand"
	"regexp"
	"strings"
	"unicode"
)

// Crockford base32 alphabet (no I, L, O, U).
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NewID generates a 6-char Crockford base32 identifier (~1B namespace).
func NewID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	out := make([]byte, 6)
	for i := 0; i < 6; i++ {
		out[i] = crockford[int(b[i])%32]
	}
	return string(out)
}

var slugCollapse = regexp.MustCompile(`-+`)

// Slug normalizes a title to a filesystem-safe slug: lowercase, ASCII alnum + dashes, max 50 chars.
func Slug(title string) string {
	title = strings.ToLower(strings.TrimSpace(title))
	var b strings.Builder
	for _, r := range title {
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	s := slugCollapse.ReplaceAllString(b.String(), "-")
	s = strings.Trim(s, "-")
	if len(s) > 50 {
		s = strings.TrimRight(s[:50], "-")
	}
	return s
}

// cardFileRe matches `<id>.md` or `<id>-<slug>.md` where id is a 6-char Crockford string.
var cardFileRe = regexp.MustCompile(`^([0-9A-HJKMNP-TV-Za-hjkmnp-tv-z]{6})(?:-(.*))?\.md$`)

// ParseCardFilename extracts the id (uppercased) and slug from a card filename.
func ParseCardFilename(name string) (id, slug string, ok bool) {
	m := cardFileRe.FindStringSubmatch(name)
	if m == nil {
		return "", "", false
	}
	return strings.ToUpper(m[1]), m[2], true
}

// CardFilename composes a card filename from id and slug.
func CardFilename(id, slug string) string {
	if slug == "" {
		return id + ".md"
	}
	return id + "-" + slug + ".md"
}
