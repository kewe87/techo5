package catalog

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// SourceLinkKey begins the fragment of an add-on source's link that carries its key's fingerprint:
// https://github.com/owner/repo#techo5-addons=<fingerprint>. A phone that opens the link gets the
// repository's page; the fragment is not even sent.
const SourceLinkKey = "techo5-addons="

// maxSourceName is the longest name a source may have, in characters.
const maxSourceName = 40

// ValidSourceName is whether a source may call itself that. Printable only: no line breaks, and none of
// the marks that turn the direction of the text around it.
func ValidSourceName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && utf8.ValidString(name) && utf8.RuneCountInString(name) <= maxSourceName &&
		!strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) })
}
