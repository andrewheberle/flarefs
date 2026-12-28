package printable

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"testing"
)

func TestLineAndLines(t *testing.T) {
	tests := []struct {
		name, in    string
		line, lines string
	}{
		{"ordinary names", "Bücher 日本 🎉 👩‍💻.docx", "Bücher 日本 🎉 👩‍💻.docx", "Bücher 日本 🎉 👩‍💻.docx"},
		{"direction marks", "דוח\u200f (1)\u200e.pdf", "דוח\u200f (1)\u200e.pdf", "דוח\u200f (1)\u200e.pdf"},
		{"an escape sequence", "a\x1b[2Jb\x07", "a\ufffd[2Jb\ufffd", "a\ufffd[2Jb\ufffd"},
		{"one in a single character", "a\u009b2Jb\x7f", "a\ufffd2Jb\ufffd", "a\ufffd2Jb\ufffd"},
		{"as a byte that isn't UTF-8", "a\x9b2J", "a\ufffd2J", "a\ufffd2J"},
		{"line breaks and tabs", "a\nb\tc\rd", "a\ufffdb\ufffdc\ufffdd", "a\nb\tc\ufffdd"},
		{"separators", "a\u2028b\u2029c", "a\ufffdb\ufffdc", "a\ufffdb\ufffdc"},
		{"text turned round", "a\u202egpj.exe\u2066b", "a\ufffdgpj.exe\ufffdb", "a\ufffdgpj.exe\ufffdb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Line(tt.in); got != tt.line {
				t.Errorf("Line = %q, want %q", got, tt.line)
			}
			if got := Lines(tt.in); got != tt.lines {
				t.Errorf("Lines = %q, want %q", got, tt.lines)
			}
		})
	}
}

func TestJSON(t *testing.T) {
	const name = "a\x1b\u009b\x7f\u202e\n\u200fé🎉"
	var out bytes.Buffer
	if err := json.NewEncoder(JSON(&out)).Encode(name); err != nil {
		t.Fatal(err)
	}
	if want := `"a\u001b\u009b\u007f\u202e\n` + "\u200fé🎉" + `"` + "\n"; out.String() != want {
		t.Errorf("wrote %q, want %q", out.String(), want)
	}
	var got string
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got != name {
		t.Errorf("it reads back as %q, %v", got, err)
	}
}

func TestErrorKeepsNamesToTheirLine(t *testing.T) {
	no := errors.New("no")
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"its own lines", errors.New("one\n\ttwo\x1b"), "one\n\ttwo\ufffd"},
		{"a name", &fs.PathError{Op: "open", Path: "a\nb", Err: no}, "open a\ufffdb: no"},
		{"a name that starts another", &os.LinkError{Op: "rename", Old: "a\n", New: "a\n/b\n", Err: no}, "rename a\ufffd a\ufffd/b\ufffd: no"},
		{"names that overlap", &os.LinkError{Op: "rename", Old: " a\n", New: "a\n b\n", Err: no}, "rename  a\ufffd a\ufffd b\ufffd: no"},
		{"names in two errors", fmt.Errorf("x:\n%w", errors.Join(&fs.PathError{Op: "open", Path: "a\n", Err: no}, &fs.PathError{Op: "open", Path: "a\nb\n", Err: no})),
			"x:\nopen a\ufffd: no\nopen a\ufffdb\ufffd: no"},
		{"a name that's also between errors", errors.Join(&fs.PathError{Op: "open", Path: "\n", Err: no}, &os.LinkError{Op: "rename", Old: "\n", New: "\n\n", Err: no}, no),
			"open \ufffd: no\nrename \ufffd \ufffd\ufffd: no\nno"},
		{"errors that join up to look like one with a name", errors.Join(errors.New("open "), errors.New(": no"), &fs.PathError{Op: "open", Path: "\n", Err: no}),
			"open \n: no\nopen \ufffd: no"},
		{"a name in joined errors that are wrapped", fmt.Errorf("x: %w, %w", errors.Join(no, &fs.PathError{Op: "open", Path: "\n", Err: no}), no), "x: no\nopen \ufffd: no, no"},
		{"an error without text", errors.Join(errors.New(""), fmt.Errorf("%w", errors.New(""))), "\n"},
		{"no name", &fs.PathError{Op: "open", Err: no}, "open : no"},
		{"a name that isn't UTF-8", &fs.PathError{Op: "open", Path: "a\xff\n", Err: no}, "open a\ufffd\ufffd: no"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Error(tt.err); got != tt.want {
				t.Errorf("Error = %q, want %q", got, tt.want)
			}
		})
	}
}
