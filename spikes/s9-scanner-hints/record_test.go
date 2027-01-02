package main

import (
	"bytes"
	"strings"
	"testing"
)

// The maintainer sends the log back and it's posted in public, so a name
// that isn't the harness's own must never reach it.
func TestLogHidesOtherNames(t *testing.T) {
	var buf bytes.Buffer
	tr := newTree()
	tr.add(`Documents\report-01.docx`, []byte("hello"))
	r := newRecorder(&buf, tr)

	secret, err := tr.create(`\Documents\My salary 2027.docx`, false)
	if err != nil {
		t.Fatal(err)
	}
	h := r.open("WINWORD.EXE", secret, true)
	h.read(0, 10)
	h.close()
	r.open("WINWORD.EXE", tr.mustFind(`\documents\REPORT-01.docx`), true).close()
	// Renaming one of the harness's files gives it a name of somebody's.
	known := tr.mustFind(`\Documents\report-01.docx`)
	if err := tr.rename(known, `\Documents\Jane.docx`, false); err != nil {
		t.Fatal(err)
	}
	r.open("explorer.exe", known, true).close()

	dot, err := tr.create(`\Documents\.jane`, false)
	if err != nil {
		t.Fatal(err)
	}
	r.open("explorer.exe", dot, true).close()

	log := buf.String()
	for _, s := range []string{"salary", "Jane", "jane"} {
		if strings.Contains(log, s) {
			t.Errorf("the log has %q:\n%s", s, log)
		}
	}
	if !strings.Contains(log, `Documents\\report-01.docx`) || !strings.Contains(log, "(other file).docx") {
		t.Errorf("the log lacks a name it should have:\n%s", log)
	}
}

func TestReportCountsWhatWasRead(t *testing.T) {
	var buf bytes.Buffer
	tr := newTree()
	a := tr.add(`a.bin`, make([]byte, 10000))
	tr.add(`b.bin`, make([]byte, 100))
	r := newRecorder(&buf, tr)

	r.mark("scan")
	h := r.open("MsMpEng.exe", a, true)
	r.mark("idle") // the handle is still the scan's
	h.read(0, 4096)
	h.read(0, 4096) // again: counts as bytes, not as more of the file
	h.read(4096, 5904)
	h.close()
	r.open("explorer.exe", tr.mustFind(`\b.bin`), false).close()
	left := r.open("SearchIndexer.exe", tr.mustFind(`\b.bin`), true)
	left.read(0, 50)
	r.finish()

	rows, err := summarize(&buf)
	if err != nil {
		t.Fatal(err)
	}
	want := []row{
		{Section: "idle", Program: "SearchIndexer.exe", Opens: 1, Files: 1, ReadFiles: 1, WholeFiles: 0, Bytes: 50},
		{Section: "idle", Program: "explorer.exe", Opens: 1, Files: 1},
		{Section: "scan", Program: "MsMpEng.exe", Opens: 1, Files: 1, ReadFiles: 1, WholeFiles: 1, Bytes: 14096},
	}
	if len(rows) != len(want) {
		t.Fatalf("got %+v", rows)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("row %d is %+v, want %+v", i, rows[i], want[i])
		}
	}
}

func TestMarkNames(t *testing.T) {
	for name, want := range map[string]string{
		`\s9-mark-full-scan`: "full-scan",
		`\s9-mark-Bad Name`:  "",
		`\s9-mark-`:          "",
		`\Documents\x`:       "",
	} {
		if got := markIn(name); got != want {
			t.Errorf("markIn(%q) is %q, want %q", name, got, want)
		}
	}
}
