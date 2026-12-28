// Package printable makes text from outside, such as the server, a Backup's
// folder or a bucket, fit to print to a terminal. Control characters in it
// could move the cursor, rewrite what's already there or set the clipboard,
// and others put words in another order than they're in.
package printable

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Line returns s with each character that isn't fit to print replaced by
// U+FFFD, line breaks and tabs among them, so it can't pass for another line
// or column. Text without one is returned as it is.
func Line(s string) string {
	return replace(s, unprintable)
}

// Lines is Line for text that may have line breaks and tabs of its own, as an
// error made of several has. Text from outside has to go through Line before it
// joins such text, or it could still add a line.
func Lines(s string) string {
	return replace(s, func(r rune) bool { return r != '\n' && r != '\t' && unprintable(r) })
}

// Error returns err's text as Lines does, with the names in it of files that
// couldn't be used as Line does, as a Backup's folder or snapshot can name them
// anything.
func Error(err error) string {
	text := err.Error()
	// inPath marks the bytes of text that are in such a name. They're all found
	// before any is changed, as one can hold another. Each is looked for in its
	// own error's text, as a name can also be the same as what's around it.
	inPath := make([]bool, len(text))
	for _, p := range paths(err) {
		for from := 0; ; {
			i := strings.Index(text[from:], p.text)
			if i < 0 {
				break
			}
			for k := range p.length {
				inPath[from+i+p.start+k] = true
			}
			from += i + 1
		}
	}
	var out strings.Builder
	for i, r := range text {
		if inPath[i] {
			out.WriteString(Line(string(r)))
		} else {
			out.WriteString(Lines(string(r)))
		}
	}
	return out.String()
}

// pathIn is where a path is in the text of the error that holds it.
type pathIn struct {
	text          string
	start, length int
}

// paths returns each path that err, or an error it wraps, holds as the os
// package's errors do: after what was being done and a space.
func paths(err error) []pathIn {
	var found []pathIn
	switch e := err.(type) { //nolint:errorlint // it goes through each error of the tree itself.
	case *fs.PathError:
		found = append(found, pathIn{e.Error(), len(e.Op) + 1, len(e.Path)})
	case *os.LinkError:
		start := len(e.Op) + 1
		found = append(found, pathIn{e.Error(), start, len(e.Old)}, pathIn{e.Error(), start + len(e.Old) + 1, len(e.New)})
	}
	switch e := err.(type) { //nolint:errorlint // as above.
	case interface{ Unwrap() error }:
		if inner := e.Unwrap(); inner != nil {
			found = append(found, paths(inner)...)
		}
	case interface{ Unwrap() []error }:
		for _, inner := range e.Unwrap() {
			found = append(found, paths(inner)...)
		}
	}
	return found
}

func replace(s string, bad func(rune) bool) string {
	return strings.Map(func(r rune) rune {
		if bad(r) {
			return utf8.RuneError
		}
		return r
	}, s)
}

// unprintable reports whether r is one the consent page takes out of a
// client's name (server/src/pages.ts): a control character, a line or
// paragraph separator, or one that changes the direction of the text after
// it. Unlike there, the three marks that only place what's beside them
// (U+061C, U+200E and U+200F) stay, as names in Arabic and Hebrew have them.
func unprintable(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069'
}

// JSON returns a writer for JSON, which goes to out with the same characters
// escaped, so that whatever reads it gets the text as it was. Each Write has to
// end between two characters, as a json.Encoder's do.
func JSON(out io.Writer) io.Writer { return jsonWriter{out} }

type jsonWriter struct{ out io.Writer }

func (w jsonWriter) Write(b []byte) (int, error) {
	// Outside a string, JSON has only line breaks and tabs, and in one those
	// are escaped already, as is every control character below a space.
	bad := func(r rune) bool { return r >= ' ' && unprintable(r) }
	if !bytes.ContainsFunc(b, bad) {
		return w.out.Write(b) //nolint:wrapcheck // the caller says what it wrote.
	}
	var safe bytes.Buffer
	for _, r := range string(b) {
		if bad(r) {
			_, _ = fmt.Fprintf(&safe, `\u%04x`, r)
			continue
		}
		safe.WriteRune(r)
	}
	if _, err := w.out.Write(safe.Bytes()); err != nil {
		return 0, err //nolint:wrapcheck // as above.
	}
	return len(b), nil
}
