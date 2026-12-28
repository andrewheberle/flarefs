package printable

import (
	"bytes"
	"encoding/json"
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
