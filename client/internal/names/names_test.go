package names

import (
	"strings"
	"testing"
)

// The cases match server/test/names.test.ts, plus ones where Go's simple
// upper-case mapping would differ from JavaScript's full one.
func TestKey(t *testing.T) {
	same := []struct{ name, a, b string }{
		{"letters of either case", "Report.TXT", "report.txt"},
		{"NFC and NFD", "café", "café"},
		{"Greek, with a final sigma", "ΣΊΣΥΦΟΣ", "σίσυφος"},
	}
	for _, tt := range same {
		t.Run("matches "+tt.name, func(t *testing.T) {
			if Key(tt.a) != Key(tt.b) {
				t.Errorf("Key(%q) = %q, Key(%q) = %q", tt.a, Key(tt.a), tt.b, Key(tt.b))
			}
		})
	}
	different := []struct{ name, a, b string }{
		// ß upper-cases to SS, two characters, so NTFS keeps it as it is.
		{"Straße and STRASSE", "Straße", "STRASSE"},
		{"different letters", "a", "b"},
		// ᾀ's full upper case is two characters, ἈΙ, though its simple upper
		// case is one, ᾈ. The server keeps ᾀ, so the two differ.
		{"ᾀ and ᾈ", "ᾀ", "ᾈ"},
	}
	for _, tt := range different {
		t.Run("tells apart "+tt.name, func(t *testing.T) {
			if Key(tt.a) == Key(tt.b) {
				t.Errorf("Key(%q) == Key(%q) == %q", tt.a, tt.b, Key(tt.a))
			}
		})
	}
	exact := []struct{ in, want string }{
		{"Straße", "STRAßE"},
		{"ᾀ", "ᾀ"},
		{"café.txt", "CAFÉ.TXT"},
		{"", ""},
	}
	for _, tt := range exact {
		t.Run("key of "+tt.in, func(t *testing.T) {
			if got := Key(tt.in); got != tt.want {
				t.Errorf("Key(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestTooLong(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"255 ASCII", strings.Repeat("a", 255), false},
		{"256 ASCII", strings.Repeat("a", 256), true},
		// 765 UTF-8 bytes, but 255 UTF-16 units, as a name made on Windows can be.
		{"255 three-byte characters", strings.Repeat("あ", 255), false},
		{"256 three-byte characters", strings.Repeat("あ", 256), true},
		// A character outside the BMP is two UTF-16 units.
		{"128 surrogate pairs", strings.Repeat("😀", 128), true},
		{"127 surrogate pairs and one", strings.Repeat("😀", 127) + "a", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TooLong(tt.in); got != tt.want {
				t.Errorf("TooLong = %v, want %v", got, tt.want)
			}
		})
	}
}
