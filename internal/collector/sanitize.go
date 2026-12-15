package collector

import (
	"strings"
	"unicode/utf8"
)

// cleanName makes a name read from the system safe to put on a terminal.
//
// Process image names are attacker-controlled: Win32 refuses control characters
// in a file name, but NTFS accepts 0x01–0x1F through the native API, so an
// unprivileged user can run an image whose name carries ESC.  bubbles/table
// truncates with ansi.Truncate, which preserves escape sequences, so such a name
// would be written straight to the terminal of whoever is watching.  Bidi and
// invisible format controls are replaced too: a right-to-left override can make
// the kill confirmation show a different name from the process it names.
//
// Every offending rune, and every invalid UTF-8 byte, becomes U+FFFD.  A clean
// name — the overwhelming case — is returned as is, without allocating.
func cleanName(s string) string {
	i := firstUnsafe(s)
	if i < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteString(s[:i])
	for _, r := range s[i:] {
		if unsafeRune(r) {
			r = utf8.RuneError
		}
		b.WriteRune(r)
	}
	return b.String()
}

// firstUnsafe returns the byte offset of the first rune cleanName must replace,
// or -1.  Ranging over a string yields RuneError for an invalid byte, which is
// itself replaced, so malformed input cannot smuggle a control byte through.
func firstUnsafe(s string) int {
	for i, r := range s {
		if unsafeRune(r) {
			return i
		}
	}
	return -1
}

func unsafeRune(r rune) bool {
	switch {
	case r < 0x20, r == 0x7f: // C0 controls (ESC, CR, LF, BEL…) and DEL
		return true
	case r >= 0x80 && r <= 0x9f: // C1 controls, including the 8-bit CSI
		return true
	case r == 0x061c, r == 0x200e, r == 0x200f: // ALM, LRM, RLM
		return true
	case r >= 0x202a && r <= 0x202e: // LRE, RLE, PDF, LRO, RLO
		return true
	case r >= 0x2066 && r <= 0x2069: // LRI, RLI, FSI, PDI
		return true
	case r == utf8.RuneError:
		// Invalid UTF-8 decodes to RuneError; a literal U+FFFD is already the
		// replacement and re-writing it is harmless.
		return true
	}
	return false
}
