package tracing

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestLogName(t *testing.T) {
	tests := []struct {
		name  string
		attr  slog.Attr
		names bool
		want  string
	}{
		{name: "a name, without names", attr: LogName("file", "Report.DOCX"), want: `file=*.docx`},
		{name: "a Windows path, without names", attr: LogName("file", `docs\Q3\Report.docx`), want: `file=*.docx`},
		{name: "no extension, without names", attr: LogName("file", "Makefile"), want: `file=*`},
		{name: "a path of names, without names", attr: LogPath("file", []string{"Docs", "Q3 report.docx"}), want: `file=*.docx`},
		{name: "a name, with names", attr: LogName("file", "Report.DOCX"), names: true, want: `file=Report.DOCX`},
		{name: "a path of names, with names", attr: LogPath("file", []string{"Docs", "Q3 report.docx"}), names: true,
			want: `file="Docs/Q3 report.docx"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withNames(t, tt.names)
			var out bytes.Buffer
			slog.New(slog.NewTextHandler(&out, nil)).Warn("w", tt.attr)
			if got := out.String(); !strings.Contains(got, " "+tt.want+"\n") {
				t.Errorf("logged %q, want it to end with %s", got, tt.want)
			}
		})
	}
}

// nameKeys are the log attribute keys that hold a file's name or path,
// which must be made with LogName or LogPath, so names stay out of logs
// unless SetNames allows them (ADR 0024).
var nameKeys = map[string]bool{
	"file": true, "path": true, "name": true, "target": true,
	"conflicted_copy": true, "recovered_copy": true,
}

// logMethods are the [slog.Logger] methods that take key/value pairs or
// attributes after the message.
var logMethods = map[string]bool{
	"Debug": true, "Info": true, "Warn": true, "Error": true,
	"DebugContext": true, "InfoContext": true, "WarnContext": true, "ErrorContext": true,
	"Log": true, "LogAttrs": true, "With": true,
}

// TestLogAttributesHideNames fails on a log attribute keyed as a name or
// path, in the client's own code, that isn't made with LogName or
// LogPath: an slog.String or slog.Any with such a key, or such a key
// among a log call's key/value pairs.
func TestLogAttributesHideNames(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	checked := 0
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "gen" || d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			checked++
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				var keys []ast.Expr
				switch {
				case isIdent(sel.X, "slog") && (sel.Sel.Name == "String" || sel.Sel.Name == "Any"):
					keys = call.Args[:min(1, len(call.Args))]
				case logMethods[sel.Sel.Name]:
					keys = call.Args
				}
				for _, arg := range keys {
					if key, ok := stringLit(arg); ok && nameKeys[key] {
						t.Errorf("%s: the log attribute %q holds a name or path: make it with tracing.LogName or tracing.LogPath",
							fset.Position(arg.Pos()), key)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked == 0 {
		t.Fatal("found no Go files to check")
	}
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// stringLit returns the value of a string literal.
func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}
