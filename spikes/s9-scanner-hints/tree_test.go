package main

import (
	"errors"
	"testing"
)

func TestTreeReplacesAndDeletes(t *testing.T) {
	tr := newTree()
	tr.add(`Documents\a.docx`, []byte("old"))
	tmp, err := tr.create(`\Documents\tmp1`, false)
	if err != nil {
		t.Fatal(err)
	}
	tr.write(tmp, []byte("new"), 0)
	if err := tr.rename(tmp, `\Documents\A.docx`, false); !errors.Is(err, errExists) {
		t.Fatalf("a rename onto a file without replace gave %v", err)
	}
	if err := tr.rename(tmp, `\Documents\A.docx`, true); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 10)
	n := tr.read(tr.mustFind(`\documents\a.DOCX`), got, 0)
	if string(got[:n]) != "new" {
		t.Errorf("read %q", got[:n])
	}
	if err := tr.remove(tr.mustFind(`\Documents`)); !errors.Is(err, errNotEmpty) {
		t.Errorf("removing a full folder gave %v", err)
	}
	if err := tr.remove(tr.mustFind(`\Documents\a.docx`)); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.find(`\Documents\a.docx`); !errors.Is(err, errNotFound) {
		t.Errorf("finding a removed file gave %v", err)
	}
}
