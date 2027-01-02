package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"google.golang.org/protobuf/proto"
)

// began is when the deletes in these tests began, in seconds since the epoch.
const began = 1_800_000_000

// treeServer is a Volume for restoring many files: a tree, and what was deleted
// from it, newest first, which restores move back into the tree.
type treeServer struct {
	// tree is what's there, by pathKey, with the root at "".
	tree    map[string]*treeNode
	deleted []*flarefsv1.DeletedFile
	// pageSize is how many a ListDeleted gives.
	pageSize int
	nextID   uint64
	// clock is the time, in seconds, which each change moves on.
	clock int64
	calls []string
	// lostHandles is whether a reconnect didn't resume the Session.
	lostHandles bool
	// before, if set, is called ahead of each call, and its error is the answer.
	before func(kind string, msg *flarefsv1.ClientMessage) error
	// after, if set, is called once a call is done, and its error is the answer.
	after func(kind string) error
}

type treeNode struct {
	entry *flarefsv1.Entry
	path  []string
	// history holds the earlier Generations of the file, newest first.
	history []*flarefsv1.HistoricGeneration
}

func newTreeServer(deleted ...*flarefsv1.DeletedFile) *treeServer {
	s := &treeServer{tree: map[string]*treeNode{}, deleted: deleted, pageSize: 2, nextID: 1000, clock: began + 100_000}
	s.tree[""] = &treeNode{entry: &flarefsv1.Entry{Id: 1, Kind: flarefsv1.Kind_KIND_FOLDER}}
	return s
}

// gone is a deleted file, deleted seconds after began, as its Generation 3.
func gone(id uint64, seconds int64, path string) *flarefsv1.DeletedFile {
	return &flarefsv1.DeletedFile{Id: id, Path: strings.Split(path, "/"), DeletedNs: (began + seconds) * 1e9,
		Newest: &flarefsv1.HistoricGeneration{Id: id, Generation: 3, Size: 10, WrittenNs: int64(id) * 1e9, SupersededNs: (began + seconds) * 1e9}}
}

// goneFolder is a deleted folder, whose written time is its ID in seconds.
func goneFolder(id uint64, seconds int64, path string) *flarefsv1.DeletedFile {
	return &flarefsv1.DeletedFile{Id: id, Path: strings.Split(path, "/"), DeletedNs: (began + seconds) * 1e9,
		Folder: &flarefsv1.DeletedFolder{WrittenNs: int64(id) * 1e9}}
}

// put adds a file that has been saved, or a folder, to the tree, with any
// folders missing above it.
func (s *treeServer) put(path string, kind flarefsv1.Kind) *treeNode {
	p := strings.Split(path, "/")
	for i := 1; i < len(p); i++ {
		if s.tree[pathKey(p[:i])] == nil {
			s.make(p[:i], flarefsv1.Kind_KIND_FOLDER)
		}
	}
	n := s.make(p, kind)
	if kind == flarefsv1.Kind_KIND_FILE {
		n.entry.Generation = 1
	}
	return n
}

func (s *treeServer) make(path []string, kind flarefsv1.Kind) *treeNode {
	s.nextID++
	s.clock++
	n := &treeNode{path: slices.Clone(path), entry: &flarefsv1.Entry{Id: s.nextID, Name: path[len(path)-1], Kind: kind, WrittenNs: s.clock * 1e9}}
	s.tree[pathKey(path)] = n
	s.tree[pathKey(parentOf(path))].entry.WrittenNs = s.clock * 1e9
	return n
}

func (s *treeServer) byID(id uint64) *treeNode {
	for _, n := range s.tree {
		if n.entry.GetId() == id {
			return n
		}
	}
	return nil
}

// written returns the written time, in seconds, of what's in the tree, by path.
func (s *treeServer) written() map[string]int64 {
	found := map[string]int64{}
	for key, n := range s.tree {
		if key != "" {
			found[strings.Join(n.path, "/")] = n.entry.GetWrittenNs() / 1e9
		}
	}
	return found
}

func refusedAs(code flarefsv1.Code) error { return &session.RefusalError{Code: code} }

func (s *treeServer) Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	kind := session.CallKind(msg)
	s.calls = append(s.calls, kind)
	if s.before != nil {
		if err := s.before(kind, msg); err != nil {
			return nil, err
		}
	}
	reply, err := s.answer(msg)
	reply = proto.CloneOf(reply) // Later changes to the tree don't change it.
	if s.after != nil && err == nil {
		err = s.after(kind)
	}
	if err != nil {
		return nil, err
	}
	return reply, nil
}

// find returns what's at path, or the server's refusal.
func (s *treeServer) find(path []string) (*treeNode, error) {
	if n := s.tree[pathKey(path)]; n != nil {
		return n, nil
	}
	if above := s.tree[pathKey(parentOf(path))]; above == nil || above.entry.GetKind() == flarefsv1.Kind_KIND_FILE {
		return nil, refusedAs(flarefsv1.Code_CODE_PATH_NOT_FOUND)
	}
	return nil, refusedAs(flarefsv1.Code_CODE_NOT_FOUND)
}

func (s *treeServer) answer(msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	switch c := msg.GetCall().(type) {
	case *flarefsv1.ClientMessage_ListDeleted:
		start := 0
		if after := c.ListDeleted.GetAfterId(); after != 0 {
			start = slices.IndexFunc(s.deleted, func(f *flarefsv1.DeletedFile) bool { return f.GetId() == after }) + 1
		}
		end := min(start+s.pageSize, len(s.deleted))
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ListDeleted{ListDeleted: &flarefsv1.ListDeletedResult{Files: s.deleted[start:end], More: end < len(s.deleted)}}}, nil
	case *flarefsv1.ClientMessage_Lookup:
		n, err := s.find(c.Lookup.GetPath())
		if err != nil {
			return nil, err
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Lookup{Lookup: &flarefsv1.LookupResult{Entry: n.entry}}}, nil
	case *flarefsv1.ClientMessage_ReadDir:
		at, result := s.byID(c.ReadDir.GetFolder()), &flarefsv1.ReadDirResult{}
		for key, n := range s.tree {
			if key != "" && s.tree[pathKey(parentOf(n.path))] == at {
				result.Entries = append(result.Entries, n.entry)
			}
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ReadDir{ReadDir: result}}, nil
	case *flarefsv1.ClientMessage_ListGenerations:
		n := s.byID(c.ListGenerations.GetId())
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ListGenerations{ListGenerations: &flarefsv1.ListGenerationsResult{
			Generations: n.history,
		}}}, nil
	case *flarefsv1.ClientMessage_RestoreFolder:
		return s.restoreFolder(c.RestoreFolder)
	case *flarefsv1.ClientMessage_Open:
		if n, err := s.find(c.Open.GetPath()); n != nil {
			if c.Open.GetDisposition() != flarefsv1.Disposition_DISPOSITION_OPEN_IF {
				return nil, refusedAs(flarefsv1.Code_CODE_EXISTS)
			}
			return &flarefsv1.Reply{Result: &flarefsv1.Reply_Open{Open: &flarefsv1.OpenResult{Entry: n.entry, Handle: n.entry.GetId()}}}, nil
		} else if !isRefusal(flarefsv1.Code_CODE_NOT_FOUND)(err) {
			return nil, err
		}
		n := s.make(c.Open.GetPath(), flarefsv1.Kind_KIND_FILE)
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Open{Open: &flarefsv1.OpenResult{Entry: n.entry, Created: true, Handle: n.entry.GetId()}}}, nil
	case *flarefsv1.ClientMessage_Restore:
		n := s.byID(c.Restore.GetId())
		at := slices.IndexFunc(s.deleted, func(f *flarefsv1.DeletedFile) bool { return f.GetId() == c.Restore.GetHistoryId() })
		if at < 0 || n.entry.GetGeneration() != c.Restore.GetBaseGeneration() {
			return nil, refusedAs(flarefsv1.Code_CODE_STALE_GENERATION)
		}
		from := s.deleted[at]
		n.entry.Generation, n.entry.WrittenNs, n.entry.Size = 1, from.GetNewest().GetWrittenNs(), from.GetNewest().GetSize()
		if pathKey(from.GetPath()) == pathKey(n.path) {
			n.history = []*flarefsv1.HistoricGeneration{from.GetNewest()}
			s.deleted = slices.Delete(slices.Clone(s.deleted), at, at+1)
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Restore{Restore: n.entry}}, nil
	case *flarefsv1.ClientMessage_SetDelete:
		if s.lostHandles {
			return nil, refusedAs(flarefsv1.Code_CODE_NO_HANDLE)
		}
		if !c.SetDelete.GetDeletePending() {
			return &flarefsv1.Reply{Result: &flarefsv1.Reply_SetDelete{SetDelete: s.byID(c.SetDelete.GetId()).entry}}, nil
		}
		delete(s.tree, pathKey(s.byID(c.SetDelete.GetId()).path))
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_SetDelete{SetDelete: &flarefsv1.Entry{}}}, nil
	case *flarefsv1.ClientMessage_Release:
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Release{Release: &flarefsv1.ReleaseResult{}}}, nil
	case *flarefsv1.ClientMessage_SetInfo:
		n := s.byID(c.SetInfo.GetId())
		n.entry.WrittenNs = c.SetInfo.GetWrittenNs()
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_SetInfo{SetInfo: n.entry}}, nil
	default:
		return nil, errors.New("unexpected call " + session.CallKind(msg))
	}
}

func (s *treeServer) restoreFolder(c *flarefsv1.RestoreFolder) (*flarefsv1.Reply, error) {
	path := c.GetPath()
	if n := s.tree[pathKey(path)]; n != nil && n.entry.GetKind() == flarefsv1.Kind_KIND_FILE {
		return nil, refusedAs(flarefsv1.Code_CODE_NOT_A_FOLDER)
	}
	result := &flarefsv1.RestoreFolderResult{}
	for i := 1; i <= len(path); i++ {
		if s.tree[pathKey(path[:i])] != nil {
			continue
		}
		if _, err := s.find(path[:i]); isRefusal(flarefsv1.Code_CODE_PATH_NOT_FOUND)(err) {
			return nil, err
		}
		made := &flarefsv1.RestoredFolder{Entry: s.make(path[:i], flarefsv1.Kind_KIND_FOLDER).entry}
		result.Folders = append(result.Folders, made)
	}
	// As the server does, once they're all made.
	for i, made := range result.GetFolders() {
		key := pathKey(path[:len(path)-len(result.GetFolders())+i+1])
		at := slices.IndexFunc(s.deleted, func(f *flarefsv1.DeletedFile) bool { return f.GetFolder() != nil && pathKey(f.GetPath()) == key })
		if at >= 0 {
			made.Recorded, made.Entry.WrittenNs = true, s.deleted[at].GetFolder().GetWrittenNs()
			s.deleted = slices.Delete(slices.Clone(s.deleted), at, at+1)
		}
	}
	return &flarefsv1.Reply{Result: &flarefsv1.Reply_RestoreFolder{RestoreFolder: result}}, nil
}

// restoreAll runs --restore-all from began, as cfg changes it, and returns what
// it printed.
func restoreAll(ctx context.Context, s caller, change func(*historyConfig)) (string, error) {
	cfg := historyConfig{deleted: &deletedConfig{window: &deletedWindow{since: time.Unix(began, 0)}}}
	if change != nil {
		change(&cfg)
	}
	var out bytes.Buffer
	err := rolledBack(ctx, runHistory(ctx, s, cfg, &out))
	return out.String(), err
}

func beside(cfg *historyConfig) { cfg.beside = true }
func dry(cfg *historyConfig)    { cfg.deleted.dryRun = true }

func TestHistoryRestoresAllDeleted(t *testing.T) {
	file, folder := flarefsv1.Kind_KIND_FILE, flarefsv1.Kind_KIND_FOLDER
	until := func(cfg *historyConfig) { cfg.deleted.window.until = time.Unix(began+50, 0) }
	for _, tt := range []struct {
		name    string
		deleted []*flarefsv1.DeletedFile
		there   map[string]flarefsv1.Kind
		change  func(*historyConfig)
		// want is the written time of each thing that's new in the tree.
		want map[string]int64
		// says is what it prints, in order.
		says    []string
		skipped bool
	}{
		{
			name: "a tree, over several pages, whose folders keep their dates",
			deleted: []*flarefsv1.DeletedFile{
				goneFolder(20, 50, "Docs"), goneFolder(21, 40, "Docs/Old"), goneFolder(22, 30, "Docs/Empty"),
				gone(12, 20, "Docs/Old/b.txt"), gone(11, 10, "Docs/a.txt"), gone(10, 0, "Docs/Old/a.txt"),
				gone(9, -1, "Docs/before.txt"),
			},
			want: map[string]int64{"Docs": 20, "Docs/Old": 21, "Docs/Empty": 22, "Docs/Old/b.txt": 12, "Docs/a.txt": 11, "Docs/Old/a.txt": 10},
			says: []string{
				"Restored deleted folder 20 to Docs", "Restored deleted folder 22 to Docs/Empty", "Restored deleted folder 21 to Docs/Old",
				"Restored deleted file 11, as 11:3, to Docs/a.txt", "Restored deleted file 10, as 10:3, to Docs/Old/a.txt", "Restored deleted file 12, as 12:3, to Docs/Old/b.txt",
				"Restored: files 3, folders 3, skipped 0, left out 0",
			},
		},
		{
			name:    "a folder deleted after the window comes back on the way to a file, with its date",
			deleted: []*flarefsv1.DeletedFile{goneFolder(20, 60, "Docs"), gone(11, 50, "Docs/a.txt")},
			change:  until,
			want:    map[string]int64{"Docs": 20, "Docs/a.txt": 11},
			says:    []string{"Restored deleted file 11, as 11:3, to Docs/a.txt", "Restored: files 1, folders 0, skipped 0, left out 0"},
		},
		{
			name:    "a path deleted twice, in another case",
			deleted: []*flarefsv1.DeletedFile{gone(12, 20, "a.txt"), gone(11, 10, "A.TXT")},
			want:    map[string]int64{"a.txt": 12},
			says:    []string{"Left out deleted file 11, A.TXT: only the newest delete at a path is restored, which is 12's", "Restored deleted file 12, as 12:3, to a.txt", "Restored: files 1, folders 0, skipped 0, left out 1"},
		},
		{
			name:    "a path deleted again after the window",
			deleted: []*flarefsv1.DeletedFile{gone(12, 51, "a.txt"), gone(11, 10, "a.txt")},
			change:  until,
			want:    map[string]int64{"a.txt": 11},
			says:    []string{"Restored deleted file 11, as 11:3, to a.txt", "Restored: files 1, folders 0, skipped 0, left out 0"},
		},
		{
			name:    "a lock file",
			deleted: []*flarefsv1.DeletedFile{gone(12, 20, "~$a.docx"), goneFolder(20, 10, "~$dir")},
			want:    map[string]int64{"~$dir": 20},
			says:    []string{"Left out deleted file 12, ~$a.docx: it's an Office lock file", "Restored deleted folder 20 to ~$dir", "Restored: files 0, folders 1, skipped 0, left out 1"},
		},
		{
			name:    "taken paths",
			deleted: []*flarefsv1.DeletedFile{gone(12, 20, "a.txt"), goneFolder(20, 19, "Docs"), goneFolder(21, 18, "b"), gone(13, 10, "c/d/e.txt"), gone(14, 9, "Docs/f.txt")},
			there:   map[string]flarefsv1.Kind{"a.txt": file, "Docs": folder, "b": file, "c": file},
			want:    map[string]int64{"Docs/f.txt": 14},
			skipped: true,
			says: []string{
				"Skipped deleted file 12, a.txt: something has its name now", "Left out deleted folder 20, Docs: a folder is there again", "Skipped deleted folder 21, b: something has its name now",
				"Skipped deleted file 13, c/d/e.txt: a file now has the name of a folder it was in",
				"Restored deleted file 14, as 14:3, to Docs/f.txt", "Restored: files 1, folders 0, skipped 3, left out 1",
			},
		},
		{
			name:    "beside taken paths only",
			deleted: []*flarefsv1.DeletedFile{gone(12, 20, "a.txt"), gone(13, 10, "b.txt"), gone(14, 9, "c")},
			there:   map[string]flarefsv1.Kind{"A.txt": file, "c": folder},
			change:  beside,
			want:    map[string]int64{"a (restored 12-3).txt": 12, "b.txt": 13, "c (restored 14-3)": 14},
			says: []string{
				"Restored deleted file 12, as 12:3, to a (restored 12-3).txt", "Restored deleted file 13, as 13:3, to b.txt", "Restored deleted file 14, as 14:3, to c (restored 14-3)",
				"Restored: files 3, folders 0, skipped 0, left out 0",
			},
		},
		{
			name:    "a name that was a folder, then a file",
			deleted: []*flarefsv1.DeletedFile{gone(13, 20, "x"), goneFolder(20, 10, "x"), gone(12, 9, "x/a.txt")},
			want:    map[string]int64{"x": 13},
			skipped: true,
			says: []string{
				"Left out deleted folder 20, x: only the newest delete at a path is restored, which is 13's",
				"Skipped deleted file 12, x/a.txt: file 13, which later had the name of a folder it was in, is restored instead",
				"Restored deleted file 13, as 13:3, to x", "Restored: files 1, folders 0, skipped 1, left out 1",
			},
		},
		{
			name:    "a name that was a file, then a folder whose delete wasn't recorded",
			deleted: []*flarefsv1.DeletedFile{gone(13, 20, "x/a.txt"), gone(12, 10, "x")},
			want:    map[string]int64{"x": began + 100_001, "x/a.txt": 13}, // With no date to give back.
			skipped: true,
			says: []string{
				"Skipped deleted file 12, x: a folder that had its name later is restored instead",
				"Restored deleted file 13, as 13:3, to x/a.txt", "Restored: files 1, folders 0, skipped 1, left out 0",
			},
		},
		{
			name:    "beside a taken path, when a folder has that name too",
			deleted: []*flarefsv1.DeletedFile{gone(12, 20, "a.txt")},
			there:   map[string]flarefsv1.Kind{"a.txt": file, "a (restored 12-3).txt": folder},
			change:  beside,
			want:    map[string]int64{},
			skipped: true,
			says: []string{
				"Skipped deleted file 12, a.txt: something has its name now, and a folder has the name of the file beside it, a (restored 12-3).txt",
				"Restored: files 0, folders 0, skipped 1, left out 0",
			},
		},
		{
			name:    "beside a name that was a file, then a folder",
			deleted: []*flarefsv1.DeletedFile{goneFolder(20, 20, "x"), gone(13, 15, "x/y/a.txt"), gone(12, 10, "x/y")},
			change:  beside,
			want:    map[string]int64{"x": 20, "x/y": began + 100_003, "x/y/a.txt": 13, "x/y (restored 12-3)": 12},
			says: []string{
				"Restored deleted folder 20 to x", "Restored deleted file 12, as 12:3, to x/y (restored 12-3)", "Restored deleted file 13, as 13:3, to x/y/a.txt",
				"Restored: files 2, folders 1, skipped 0, left out 0",
			},
		},
		{name: "nothing deleted since", deleted: []*flarefsv1.DeletedFile{gone(12, -1, "a.txt")}, says: []string{"Restored: files 0, folders 0, skipped 0, left out 0"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			newServer := func() *treeServer {
				s := newTreeServer(tt.deleted...)
				for _, path := range slices.Sorted(maps.Keys(tt.there)) {
					s.put(path, tt.there[path])
				}
				return s
			}
			check := func(s *treeServer, out string, err error, says []string) {
				t.Helper()
				if got := strings.Split(strings.TrimSpace(out), "\n"); !slices.Equal(got, says) {
					t.Errorf("printed\n%s\nwant\n%s", out, strings.Join(says, "\n"))
				}
				if want := map[bool]int{true: exitIncomplete}[tt.skipped]; (err != nil) != tt.skipped || err != nil && exitStatus(err) != want {
					t.Errorf("err = %v, want one %t, with status %d", err, tt.skipped, want)
				}
			}

			s := newServer()
			before := s.written()
			out, err := restoreAll(t.Context(), s, func(cfg *historyConfig) {
				if tt.change != nil {
					tt.change(cfg)
				}
				dry(cfg)
			})
			would := make([]string, len(tt.says))
			for i, line := range tt.says {
				would[i] = strings.Replace(line, "Restored", "Would restore", 1)
			}
			check(s, out, err, would)
			if got := s.written(); !maps.Equal(got, before) {
				t.Errorf("the dry run left %v, want %v", got, before)
			}
			for _, kind := range s.calls {
				if !slices.Contains([]string{"list_deleted", "lookup", "read_dir", "list_generations"}, kind) {
					t.Errorf("the dry run called %s", kind)
				}
			}

			s = newServer()
			out, err = restoreAll(t.Context(), s, tt.change)
			check(s, out, err, tt.says)
			got := s.written()
			for path := range tt.there {
				delete(got, path)
			}
			if !maps.Equal(got, tt.want) {
				t.Errorf("restored %v, want %v", got, tt.want)
			}
		})
	}
}

// TestHistoryRestoreAllStopsListing checks that the listing ends with the
// window, so that older deletes cost nothing.
func TestHistoryRestoreAllStopsListing(t *testing.T) {
	s := newTreeServer(gone(12, 1, "a.txt"), gone(11, -1, "b.txt"), gone(10, -2, "c.txt"), gone(9, -3, "d.txt"))
	if _, err := restoreAll(t.Context(), s, dry); err != nil {
		t.Fatal(err)
	}
	if want := []string{"list_deleted", "lookup", "read_dir"}; !slices.Equal(s.calls, want) {
		t.Errorf("calls %v, want %v", s.calls, want)
	}
}

// againServer has a file in two folders, a path that was deleted twice, and one
// that's taken. Restoring it all with --beside restores restoredAgain, and
// Live, which is there, keeps its date.
func againServer() *treeServer {
	s := newTreeServer(goneFolder(20, 50, "Docs"), gone(14, 40, "Docs/b.txt"), gone(13, 30, "a.txt"), gone(12, 20, "a.txt"), gone(11, 10, "taken.txt"), gone(10, 5, "Live/c.txt"))
	s.put("taken.txt", flarefsv1.Kind_KIND_FILE)
	s.put("Live", flarefsv1.Kind_KIND_FOLDER)
	return s
}

var restoredAgain = []uint64{10, 11, 13, 14}

// TestHistoryRestoreAllAgain stops a restore at each of its calls in turn, as
// Ctrl-C does, and runs it again. Together they leave what one run would, and
// restore nothing twice.
func TestHistoryRestoreAllAgain(t *testing.T) {
	whole := againServer()
	if out, err := restoreAll(t.Context(), whole, beside); err != nil || !strings.HasSuffix(out, "files 4, folders 1, skipped 0, left out 1\n") {
		t.Fatalf("err = %v and printed\n%s", err, out)
	}
	if got := whole.written(); got["Docs"] != 20 || got["Live"] != againServer().written()["Live"] {
		t.Errorf("left %v, want Docs and Live with the dates they had", got)
	}
	for stopAt := 1; stopAt <= len(whole.calls); stopAt++ {
		t.Run(fmt.Sprintf("call %d, %s", stopAt, whole.calls[stopAt-1]), func(t *testing.T) {
			s := againServer()
			ctx, interrupt := context.WithCancel(t.Context())
			defer interrupt()
			s.after = func(string) error {
				if len(s.calls) == stopAt {
					interrupt()
				}
				return nil
			}
			first, err := restoreAll(ctx, s, beside)
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Fatalf("the first run: %v", err)
			}
			second, err := restoreAll(t.Context(), s, beside)
			if err != nil {
				t.Errorf("the second run: %v", err)
			}
			if got, want := s.written(), whole.written(); !maps.Equal(got, want) {
				t.Errorf("left %v, want %v", got, want)
			}
			if restored := strings.Count(first+second, "Restored deleted "); restored != 5 {
				t.Errorf("restored %d, want 5:\n%s\nthen\n%s", restored, first, second)
			}
		})
	}
}

// TestHistoryRestoreAllLosesAConnection drops the connection at each call in
// turn that changes something, before or after the server does it. The run
// carries on, and leaves what it would have. Only a file it made empty at a
// deleted one's path is skipped, as it can't tell that it made it.
func TestHistoryRestoreAllLosesAConnection(t *testing.T) {
	whole := againServer()
	if _, err := restoreAll(t.Context(), whole, beside); err != nil {
		t.Fatal(err)
	}
	for dropAt, kind := range whole.calls {
		if slices.Contains([]string{"list_deleted", "lookup", "read_dir", "list_generations"}, kind) {
			continue // The Session sends these again.
		}
		for _, landed := range []bool{false, true} {
			t.Run(fmt.Sprintf("call %d, %s, landed %t", dropAt+1, kind, landed), func(t *testing.T) {
				s := againServer()
				drop := func() error {
					if len(s.calls) == dropAt+1 {
						return session.ErrConnectionLost
					}
					return nil
				}
				if landed {
					s.after = func(string) error { return drop() }
				} else {
					s.before = func(string, *flarefsv1.ClientMessage) error { return drop() }
				}
				out, err := restoreAll(t.Context(), s, beside)
				if errors.Is(err, backup.ErrSkipped) && kind == "open" && landed {
					if !strings.Contains(out, "which it can't tell, so it left it alone") || !strings.HasSuffix(out, "files 3, folders 1, skipped 1, left out 1\n") {
						t.Errorf("printed\n%s", out)
					}
				} else if err != nil || !strings.HasSuffix(out, "files 4, folders 1, skipped 0, left out 1\n") {
					t.Errorf("err = %v and printed\n%s", err, out)
				}
				if got, want := slices.Sorted(maps.Keys(s.written())), slices.Sorted(maps.Keys(whole.written())); !slices.Equal(got, want) {
					t.Errorf("left %v, want %v", got, want)
				}
				if got := s.written(); got["Docs"] != 20 || got["Live"] != whole.written()["Live"] {
					t.Errorf("left %v, want Docs and Live with the dates they had", got)
				}
			})
		}
	}
}

// TestHistoryRestoreAllCantTell checks that a file isn't reported as restored if
// the connection dropped as it was, and its Handle went with the Session, as
// another Session could have saved it since.
func TestHistoryRestoreAllCantTell(t *testing.T) {
	s := newTreeServer(gone(12, 10, "a.txt"))
	s.after = func(kind string) error {
		if kind != "restore" {
			return nil
		}
		s.lostHandles = true
		return session.ErrConnectionLost
	}
	out, err := restoreAll(t.Context(), s, nil)
	if !errors.Is(err, backup.ErrSkipped) || !strings.Contains(out, "Skipped deleted file 12, a.txt: ") {
		t.Errorf("err = %v and printed\n%s", err, out)
	}
}

// TestHistoryRestoreAllAfterACutOff ends the Session for good at each call in
// turn, before or after the server does it, and runs the restore again. A file
// it was on can be left empty, and then the second run restores it, into that
// one or beside it, and reports none that's empty as restored.
func TestHistoryRestoreAllAfterACutOff(t *testing.T) {
	whole := againServer()
	if _, err := restoreAll(t.Context(), whole, beside); err != nil {
		t.Fatal(err)
	}
	for endAt := 1; endAt <= len(whole.calls); endAt++ {
		for _, landed := range []bool{false, true} {
			t.Run(fmt.Sprintf("call %d, %s, landed %t", endAt, whole.calls[endAt-1], landed), func(t *testing.T) {
				s := againServer()
				s.before = func(string, *flarefsv1.ClientMessage) error {
					if len(s.calls) > endAt || len(s.calls) == endAt && !landed {
						return session.ErrDisconnected
					}
					return nil
				}
				s.after = func(string) error {
					if len(s.calls) == endAt {
						return session.ErrDisconnected
					}
					return nil
				}
				if _, err := restoreAll(t.Context(), s, beside); !errors.Is(err, session.ErrDisconnected) {
					t.Errorf("the first run: %v", err)
				}
				s.before, s.after = nil, nil
				if out, err := restoreAll(t.Context(), s, beside); err != nil {
					t.Errorf("the second run: %v\n%s", err, out)
				}
				var got []uint64
				for _, n := range s.tree {
					if written := uint64(n.entry.GetWrittenNs() / 1e9); n.entry.GetGeneration() > 0 && written < began {
						got = append(got, written)
					}
				}
				if slices.Sort(got); !slices.Equal(got, restoredAgain) {
					t.Errorf("the files restored are %v, want %v, in %v", got, restoredAgain, s.written())
				}
			})
		}
	}
}

// TestHistoryRestoreAllSkipsAnEmptyFile checks that a file at a deleted one's
// path which may be left from a run that was cut off isn't written to, as it may
// be anyone's, and that the reason says how to restore the deleted one.
func TestHistoryRestoreAllSkipsAnEmptyFile(t *testing.T) {
	s := newTreeServer(gone(12, 10, "a.txt"))
	s.put("a.txt", flarefsv1.Kind_KIND_FILE).entry.Generation = 0
	out, err := restoreAll(t.Context(), s, nil)
	if !errors.Is(err, backup.ErrSkipped) || !strings.Contains(out, "Skipped deleted file 12, a.txt: an empty file has its name now") || !strings.Contains(out, "--beside") {
		t.Errorf("err = %v and printed\n%s", err, out)
	}
}

// TestHistoryRestoreAllLeavesALaterFile checks that a file saved at a deleted
// one's path isn't taken for one that an earlier run restored, though it went
// on with the history of another that was deleted in the window.
func TestHistoryRestoreAllLeavesALaterFile(t *testing.T) {
	s := newTreeServer(gone(12, 10, "a.txt"))
	s.put("a.txt", flarefsv1.Kind_KIND_FILE).history = []*flarefsv1.HistoricGeneration{{Id: 40, Generation: 2, SupersededNs: (began + 101) * 1e9}}
	out, err := restoreAll(t.Context(), s, nil)
	if !errors.Is(err, backup.ErrSkipped) || !strings.Contains(out, "Skipped deleted file 12, a.txt: something has its name now") {
		t.Errorf("err = %v and printed\n%s", err, out)
	}
}

func TestHistoryRestoreAllAfterAFailure(t *testing.T) {
	deleted := []*flarefsv1.DeletedFile{goneFolder(20, 50, "Docs"), gone(13, 30, "Docs/c.txt"), gone(12, 20, "Docs/b.txt"), gone(11, 10, "Docs/a.txt")}
	// first fails the first call of a kind with err.
	first := func(kind string, err error) func(string) error {
		return func(k string) error {
			if k != kind || err == nil {
				return nil
			}
			failed := err
			err = nil
			return failed
		}
	}
	for _, tt := range []struct {
		name          string
		before, after func(string) error
		want          []string
		says          string
		wantErr       error
	}{
		{name: "one file refused", before: first("restore", refusedAs(flarefsv1.Code_CODE_NO_SPACE)), want: []string{"Docs", "Docs/b.txt", "Docs/c.txt"},
			says: "files 2, folders 1, skipped 1, left out 0", wantErr: backup.ErrSkipped},
		{name: "one name taken meanwhile", before: first("open", refusedAs(flarefsv1.Code_CODE_EXISTS)), want: []string{"Docs", "Docs/b.txt", "Docs/c.txt"},
			says: "files 2, folders 1, skipped 1, left out 0", wantErr: backup.ErrSkipped},
		{name: "the connection lost before a restore lands", before: first("restore", session.ErrConnectionLost), want: []string{"Docs", "Docs/a.txt", "Docs/b.txt", "Docs/c.txt"},
			says: "files 3, folders 1, skipped 0, left out 0"},
		{name: "the connection lost after a restore lands", after: first("restore", session.ErrConnectionLost), want: []string{"Docs", "Docs/a.txt", "Docs/b.txt", "Docs/c.txt"},
			says: "files 3, folders 1, skipped 0, left out 0"},
		{name: "the Session over", before: first("open", session.ErrDisconnected), want: []string{"Docs"},
			says: "files 0, folders 1, skipped 0, left out 0", wantErr: session.ErrDisconnected},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newTreeServer(deleted...)
			if tt.before != nil {
				s.before = func(kind string, _ *flarefsv1.ClientMessage) error { return tt.before(kind) }
			}
			s.after = tt.after
			out, err := restoreAll(t.Context(), s, nil)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			got := s.written()
			if paths := slices.Sorted(maps.Keys(got)); !slices.Equal(paths, tt.want) {
				t.Errorf("left %v, want %v", paths, tt.want)
			}
			if got["Docs"] != 20 {
				t.Errorf("Docs is dated %d, want 20", got["Docs"])
			}
			if !strings.HasSuffix(out, "Restored: "+tt.says+"\n") {
				t.Errorf("printed\n%s\nwant it to end with %q", out, tt.says)
			}
		})
	}
}

// TestHistoryRestoreAllStopsAtARollback checks that nothing is changed or
// reported once the Volume has been rolled back.
func TestHistoryRestoreAllStopsAtARollback(t *testing.T) {
	ctx, stop := withRollback(t.Context())
	defer stop(nil)
	s := newTreeServer(goneFolder(20, 50, "Docs"), gone(12, 20, "Docs/b.txt"), gone(11, 10, "Docs/a.txt"))
	s.after = func(kind string) error {
		if kind == "restore" {
			stop(errRolledBack)
		}
		return nil
	}
	out, err := restoreAll(ctx, s, nil)
	if !errors.Is(err, errRolledBack) {
		t.Errorf("err = %v, want %v", err, errRolledBack)
	}
	if out != "Restored deleted folder 20 to Docs\n" {
		t.Errorf("printed\n%s", out)
	}
	if n := slices.Index(s.calls, "restore"); !slices.Equal(s.calls[n+1:], []string{"release"}) {
		t.Errorf("calls %v, want only a release after the restore", s.calls)
	}
}

func TestHistoryRestoreAllAsJSON(t *testing.T) {
	s := newTreeServer(goneFolder(20, 30, "Docs"), gone(12, 20, "a.txt"), gone(11, 10, "~$b.docx"))
	s.put("a.txt", flarefsv1.Kind_KIND_FILE)
	out, err := restoreAll(t.Context(), s, func(cfg *historyConfig) { cfg.json = true })
	if !errors.Is(err, backup.ErrSkipped) {
		t.Errorf("err = %v, want %v", err, backup.ErrSkipped)
	}
	at := func(seconds int64) string { return jsonTime((began + seconds) * 1e9) }
	want := []string{
		`{"result":"skipped","id":12,"kind":"file","deleted":"` + at(20) + `","generation":"12:3","path":"a.txt","reason":"something has its name now"}`,
		`{"result":"left_out","id":11,"kind":"file","deleted":"` + at(10) + `","generation":"11:3","path":"~$b.docx","reason":"it's an Office lock file"}`,
		`{"result":"restored","id":20,"kind":"folder","deleted":"` + at(30) + `","path":"Docs"}`,
		`{"result":"total","dry_run":false,"files":0,"folders":1,"skipped":1,"left_out":1}`,
	}
	got := strings.Split(strings.TrimSpace(out), "\n")
	if !slices.Equal(got, want) {
		t.Errorf("printed\n%s\nwant\n%s", out, strings.Join(want, "\n"))
	}
	for _, line := range got {
		if !json.Valid([]byte(line)) {
			t.Errorf("%s isn't JSON", line)
		}
	}
}

func TestNewHistoryConfigRestoreAll(t *testing.T) {
	zone := time.Local
	time.Local = time.FixedZone("here", 10*60*60)
	defer func() { time.Local = zone }()
	since := time.Date(2026, time.December, 23, 23, 0, 0, 0, time.UTC)
	all := func(since, until string) historyFlags {
		return historyFlags{deleted: "Docs", deletedSet: true, restoreAll: true, since: since, until: until}
	}
	with := func(f historyFlags, change func(*historyFlags)) historyFlags {
		change(&f)
		return f
	}
	for _, tt := range []struct {
		name    string
		flags   historyFlags
		until   time.Time
		wantErr string
	}{
		{name: "local", flags: all("2026-12-24 09:00", "")},
		{name: "local, with seconds", flags: all("2026-12-24T09:00:00", "")},
		{name: "in UTC, as --json prints it", flags: all("2026-12-23T23:00:00.000000000Z", "")},
		{name: "in another zone", flags: all("2026-12-24 01:00 +02:00", "")},
		{name: "until the end of a second", flags: all("2026-12-24 09:00", "2026-12-24 09:00:00"), until: since.Add(time.Second - 1)},
		{name: "until a moment", flags: all("2026-12-24 09:00", "2026-12-24 09:00:00.5"), until: since.Add(time.Second / 2)},
		{name: "no start", flags: all("", ""), wantErr: "including what people meant to delete"},
		{name: "a date alone", flags: all("2026-12-24", ""), wantErr: "must be a date and time"},
		{name: "a bad end", flags: all("2026-12-24 09:00", "noon"), wantErr: "--until"},
		{name: "an end before the start", flags: all("2026-12-24 09:00", "2026-12-24 08:00"), wantErr: "is before --since"},
		{name: "one as well", flags: with(all("2026-12-24 09:00", ""), func(f *historyFlags) { f.restore = "12" }), wantErr: "only one of"},
		{name: "a start alone", flags: with(all("2026-12-24 09:00", ""), func(f *historyFlags) { f.restoreAll = false }), wantErr: "only for --restore-all"},
		{name: "a dry run of one", flags: historyFlags{deleted: "/", deletedSet: true, restore: "12", dryRun: true}, wantErr: "only for --restore-all"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newHistoryConfig([]string{"https://flarefs.example.com", "home"}, tt.flags, fakeEnv(true, &bytes.Buffer{}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if w := got.deleted.window; !w.since.Equal(since) || !w.until.Equal(tt.until) {
				t.Errorf("window %v, want from %v to %v", w, since, tt.until)
			}
		})
	}
	if _, err := newHistoryConfig([]string{"https://flarefs.example.com", "home", "a.txt"}, historyFlags{restoreAll: true}, fakeEnv(true, &bytes.Buffer{})); err == nil || !strings.Contains(err.Error(), "needs --deleted") {
		t.Errorf("without --deleted, err = %v", err)
	}
}
