package winfsp

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

func TestNotifications(t *testing.T) {
	tests := []struct {
		name string
		add  []vfs.Entry // created in the fake before the changes
		// unplaced are IDs Path can't place, as when the cache didn't
		// keep the listing that named them.
		unplaced []uint64
		changes  []vfs.Change
		want     []Notification
	}{
		{
			name:    "a file created",
			add:     []vfs.Entry{{ID: 9, Parent: 2, Name: "New.txt"}},
			changes: []vfs.Change{{Kind: vfs.ChangeCreated, ID: 9, Parent: 2}},
			want: []Notification{
				{`\Docs\New.txt`, notifyFileName, actionAdded},
				{`\Docs`, notifyLastWrite, actionModified},
			},
		},
		{
			// The root has no folder to tell of its written time.
			name:    "a folder created at the root",
			add:     []vfs.Entry{{ID: 9, Parent: 1, Name: "Inbox", Folder: true}},
			changes: []vfs.Change{{Kind: vfs.ChangeCreated, ID: 9, Parent: 1}},
			want:    []Notification{{`\Inbox`, notifyDirName, actionAdded}},
		},
		{
			name: "a rename, as a removal and an addition",
			changes: []vfs.Change{
				{Kind: vfs.ChangeRenamedFrom, ID: 3, Parent: 2, OldPath: []string{"Docs", "old.txt"}},
				{Kind: vfs.ChangeRenamedTo, ID: 3, Parent: 2},
			},
			want: []Notification{
				{`\Docs\old.txt`, notifyFileName | notifyDirName, actionRemoved},
				{`\Docs`, notifyLastWrite, actionModified},
				{`\Docs\a.txt`, notifyFileName, actionAdded},
			},
		},
		{
			name:    "a file unlinked",
			changes: []vfs.Change{{Kind: vfs.ChangeUnlinked, ID: 3, Parent: 2, OldPath: []string{"Docs", "a.txt"}}},
			want: []Notification{
				{`\Docs\a.txt`, notifyFileName | notifyDirName, actionRemoved},
				{`\Docs`, notifyLastWrite, actionModified},
			},
		},
		{
			name:    "a folder unlinked",
			changes: []vfs.Change{{Kind: vfs.ChangeUnlinked, ID: 2, Parent: 1, OldPath: []string{"Docs"}, Folder: true}},
			want:    []Notification{{`\Docs`, notifyDirName, actionRemoved}},
		},
		{
			name: "content, from the old path or by finding it, once each",
			changes: []vfs.Change{
				{Kind: vfs.ChangeContent, ID: 3, Parent: 2, OldPath: []string{"Docs", "a.txt"}},
				{Kind: vfs.ChangeInfo, ID: 3, Parent: 2},
			},
			want: []Notification{{`\Docs\a.txt`, notifyAttributes | notifySize | notifyLastWrite, actionModified}},
		},
		{
			// A push during the listing that named a new file keeps the
			// cache from storing it.
			name:     "content of a file Path can't place, found in its folder",
			add:      []vfs.Entry{{ID: 9, Parent: 2, Name: "New.txt"}},
			unplaced: []uint64{9},
			changes:  []vfs.Change{{Kind: vfs.ChangeContent, ID: 9, Parent: 2}},
			want:     []Notification{{`\Docs\New.txt`, notifyAttributes | notifySize | notifyLastWrite, actionModified}},
		},
		{
			// Their folder can be placed, so it's told of all the same.
			name: "what it can't place is left out",
			changes: []vfs.Change{
				{Kind: vfs.ChangeCreated, ID: 77, Parent: 2},       // not in the listing
				{Kind: vfs.ChangeUnlinked, ID: 78, Parent: 2},      // old path unknown
				{Kind: vfs.ChangeContent, ID: 79, Parent: 2},       // nowhere
				{ID: 3, Parent: 2, OldPath: []string{"Docs", "x"}}, // a kind it doesn't know
				{Kind: vfs.ChangeInfo, ID: 1},                      // the root
				{Kind: vfs.ChangeCreated, ID: 80, Parent: 70},      // nor its folder
			},
			want: []Notification{{`\Docs`, notifyLastWrite, actionModified}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := newFakeFS()
			for _, e := range tt.add {
				fsys.entries[e.ID] = e
			}
			fsys.unplaced = tt.unplaced
			n := &Notifier{ctx: t.Context(), fsys: fsys, paths: fsys}
			if got := n.notifications(tt.changes); !slices.Equal(got, tt.want) {
				t.Errorf("notifications = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNotifierSends(t *testing.T) {
	var mu sync.Mutex
	var sent []Notification
	n := NewNotifier(t.Context(), newFakeFS(), func(ns []Notification) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, ns...)
		return nil
	}, nil)
	n.Changed([]vfs.Change{{Kind: vfs.ChangeUnlinked, ID: 3, Parent: 2, OldPath: []string{"Docs", "a.txt"}}})
	n.Changed([]vfs.Change{{Kind: vfs.ChangeContent, ID: 99}}) // nothing to send
	n.Close()
	n.Changed([]vfs.Change{{Kind: vfs.ChangeUnlinked, ID: 2, OldPath: []string{"Docs"}}}) // after Close: ignored

	want := []Notification{
		{`\Docs\a.txt`, notifyFileName | notifyDirName, actionRemoved},
		{`\Docs`, notifyLastWrite, actionModified},
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(sent, want) {
		t.Errorf("sent %v, want %v", sent, want)
	}
}

func TestNormalizedName(t *testing.T) {
	tests := []struct {
		name   string
		opened string
		want   string
		wantOK bool
	}{
		{"differs in case", `\docs\A.TXT`, `\Docs\a.txt`, true},
		// Still returned, or WinFsp would upper-case the name.
		{"as stored", `\Docs\a.txt`, `\Docs\a.txt`, true},
		{"differs in more than case", `\Docs\a.txt.bak`, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := NewFS(t.Context(), newFakeFS(), nil, nil)
			fc, _, err := f.Open(tt.opened, 0, fileReadAttributes|synchronize, 7)
			if err != nil {
				fc, _, err = f.Open(`\Docs\a.txt`, 0, fileReadAttributes|synchronize, 7)
			}
			if err != nil {
				t.Fatal(err)
			}
			got, ok := f.NormalizedName(fc, tt.opened)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("NormalizedName = %q, %t; want %q, %t", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestSameButCase(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{`\Docs\a.txt`, `\DOCS\A.TXT`, true},
		{`\Café`, `\CAFÉ`, true},
		// NFC against NFD: the same name to ADR 0011, not to WinFsp.
		{"\\Caf\u00e9", "\\Cafe\u0301", false},
		// Windows doesn't fold the Kelvin sign to k.
		{`\k`, "\\\u212a", false},
		{"\\\U0001F600", "\\\U0001F600", true},
		{`\a`, `\ab`, false},
	}
	for _, tt := range tests {
		if got := sameButCase(tt.a, tt.b); got != tt.want {
			t.Errorf("sameButCase(%q, %q) = %t, want %t", tt.a, tt.b, got, tt.want)
		}
	}
}

// TestNotifierCloseWaits checks Close returns only once a send in
// progress has finished.
func TestNotifierCloseWaits(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	finished := false
	n := NewNotifier(t.Context(), newFakeFS(), func([]Notification) error {
		close(started)
		<-release
		finished = true
		return nil
	}, nil)
	n.Changed([]vfs.Change{{Kind: vfs.ChangeUnlinked, ID: 3, OldPath: []string{"Docs", "a.txt"}}})
	<-started
	go func() {
		time.Sleep(10 * time.Millisecond)
		close(release)
	}()
	n.Close()
	if !finished {
		t.Error("Close returned before the send finished")
	}
}
