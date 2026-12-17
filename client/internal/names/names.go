// Package names compares names as the server does (ADR 0011), so the client
// can answer from its cache whether a folder holds a name.
package names

import (
	"strings"
	"unicode/utf16"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

// upper applies Unicode's full upper-case mapping, as JavaScript's
// toUpperCase does, with no locale's special rules.
var upper = cases.Upper(language.Und)

// Key returns the key two names in a folder are compared by: the name in
// Unicode NFC, then upper-cased one character at a time, keeping any
// character whose upper case is longer than one character, as NTFS's upper
// case table does. So "Straße" and "STRASSE" have different keys. It
// matches nameKey in server/src/volume/names.ts, which measures length in
// UTF-16 code units, as here.
func Key(name string) string {
	var b strings.Builder
	for _, r := range norm.NFC.String(name) {
		u := upper.String(string(r))
		if utf16Len(u) == utf16.RuneLen(r) {
			b.WriteString(u)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// MaxLength is the longest name, in UTF-16 code units, as on NTFS: the
// server's MAX_NAME_LENGTH (ADR 0011).
const MaxLength = 255

// TooLong reports whether name is longer than MaxLength, as the server
// measures it.
func TooLong(name string) bool {
	return utf16Len(name) > MaxLength
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}
