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
	"slices"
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
	// before any is changed, as one can hold another.
	inPath := make([]bool, len(text))
	markPaths(inPath, text, err)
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

// markPaths marks the bytes of text, which is err's, that are in a path that
// err, or an error it wraps, holds as the os package's errors do: after what
// was being done and a space.
func markPaths(inPath []bool, text string, err error) {
	mark := func(start, length int) {
		for i := range length {
			inPath[start+i] = true
		}
	}
	switch e := err.(type) { //nolint:errorlint // it goes through each error of the tree itself.
	case *fs.PathError:
		mark(len(e.Op)+1, len(e.Path))
	case *os.LinkError:
		mark(len(e.Op)+1, len(e.Old))
		mark(len(e.Op)+1+len(e.Old)+1, len(e.New))
	}
	var wrapped []error
	switch e := err.(type) { //nolint:errorlint // as above.
	case interface{ Unwrap() error }:
		wrapped = []error{e.Unwrap()}
	case interface{ Unwrap() []error }:
		wrapped = e.Unwrap()
	}
	wrapped = slices.DeleteFunc(slices.Clone(wrapped), func(e error) bool { return e == nil })
	texts := make([]string, len(wrapped))
	for i, e := range wrapped {
		texts[i] = e.Error()
	}
	// errors.Join puts each on a line, so where each is, is known. A name can
	// make two of them look like another.
	joined := strings.Join(texts, "\n") == text
	at := 0
	for i, e := range wrapped {
		length := len(texts[i])
		if joined {
			markPaths(inPath[at:at+length], texts[i], e)
			at += length + 1
			continue
		}
		// Elsewhere it's wherever its text is.
		for from := 0; length > 0; {
			found := strings.Index(text[from:], texts[i])
			if found < 0 {
				break
			}
			from += found
			markPaths(inPath[from:from+length], texts[i], e)
			from++
		}
	}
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
