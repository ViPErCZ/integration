package example

import (
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// slugTransformer decomposes accented letters (NFD) and drops the combining
// marks, so "Dějiny" → "Dejiny", "Tričko" → "Tricko". Unlike the adapters'
// code-slug (which keeps diacritics for stable source codes), a web slug
// must be ASCII and SEO-friendly.
var slugTransformer = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// Slugify turns free text into a lowercase ASCII slug: transliterated, with
// runs of non-alphanumerics collapsed to a single dash and trimmed. Returns
// "" for input that has no Latin letters/digits (caller should fall back to
// a stable code).
func Slugify(s string) string {
	t, _, err := transform.String(slugTransformer, s)
	if err != nil {
		t = s
	}
	var b strings.Builder
	b.Grow(len(t))
	dash := true // suppress leading dash
	for _, r := range strings.ToLower(t) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	return strings.TrimRight(b.String(), "-")
}
