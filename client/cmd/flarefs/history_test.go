package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"google.golang.org/protobuf/proto"
)

// historyServer answers the calls the history command makes, for a file
// "Docs/report.docx" with ID 12 at Generation 5, and records them.
type historyServer struct {
	calls []*flarefsv1.ClientMessage
	// refuseRestore refuses Restore with this code, unless it's unset.
	refuseRestore flarefsv1.Code
	// loseRestore fails Restore as a lost connection does.
	loseRestore bool
	// replaceOnRestore has another Session put file 99 at the name Open
	// created, while the Restore is refused.
	replaceOnRestore bool
	// names maps each name in folder 3 to the file there.
	names map[string]uint64
	// file is what Lookup finds, or nil for "Docs/report.docx".
	file *flarefsv1.Entry
	// commits is how many times another Session commits "Docs/report.docx"
	// just before a ListGenerations, each making its Generation historic.
	commits int
	// committed holds the Generations those commits replaced, newest first.
	committed []*flarefsv1.HistoricGeneration
	// generations is what ListGenerations lists, or nil for the two that
	// "Docs/report.docx" has, and current the current Generation it gives
	// with them, which nil leaves out, as a server from before it did.
	generations []*flarefsv1.HistoricGeneration
	current     *flarefsv1.HistoricGeneration
	// deleted is what ListDeleted lists, newest first, two to a page.
	deleted []*flarefsv1.DeletedFile
	// refuseCreate refuses an Open that creates a file with this code,
	// unless it's unset.
	refuseCreate flarefsv1.Code
	// restoredFolders is what RestoreFolder says it made, and refuseFolder
	// refuses it with this code, unless it's unset.
	restoredFolders []*flarefsv1.RestoredFolder
	refuseFolder    flarefsv1.Code
}

func (s *historyServer) Call(_ context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	s.calls = append(s.calls, msg)
	switch c := msg.GetCall().(type) {
	case *flarefsv1.ClientMessage_Lookup:
		if s.file != nil {
			return &flarefsv1.Reply{Result: &flarefsv1.Reply_Lookup{Lookup: &flarefsv1.LookupResult{Entry: s.file}}}, nil
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Lookup{Lookup: &flarefsv1.LookupResult{Entry: &flarefsv1.Entry{
			Id: 12, Parent: 3, Name: "report.docx", Kind: flarefsv1.Kind_KIND_FILE, Size: 300, Generation: 5 + uint64(len(s.committed)),
		}}}}, nil
	case *flarefsv1.ClientMessage_ListGenerations:
		if s.generations != nil {
			return &flarefsv1.Reply{Result: &flarefsv1.Reply_ListGenerations{ListGenerations: &flarefsv1.ListGenerationsResult{Generations: s.generations, Current: s.current}}}, nil
		}
		if len(s.committed) < s.commits {
			replaced := &flarefsv1.HistoricGeneration{Id: 12, Generation: 5 + uint64(len(s.committed)), Size: 300, SupersededNs: 1_800_000_200e9, Name: "report.docx"}
			s.committed = append([]*flarefsv1.HistoricGeneration{replaced}, s.committed...)
		}
		machine, principal, device := "desk-1", "ana@example.com", "0123456789abcdef0123456789abcdef"
		became, saved := int64(1_799_900_000e9), int64(1_800_000_100e9)
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ListGenerations{ListGenerations: &flarefsv1.ListGenerationsResult{
			Generations: append(slices.Clone(s.committed), []*flarefsv1.HistoricGeneration{
				{Id: 12, Generation: 4, Size: 200, WrittenNs: 1_800_000_000e9, SupersededNs: 1_800_000_100e9, Machine: &machine, Name: "report.docx",
					BecameNs: &became, Principal: &principal, Device: &device},
				// From before the server recorded who made each Generation, and when.
				{Id: 9, Generation: 2, Size: 100, WrittenNs: 1_799_000_000e9, SupersededNs: 1_799_000_100e9, Name: "report.docx"},
			}...),
			// The web app's Session, which names no Device, made the current one.
			Current: &flarefsv1.HistoricGeneration{Id: 12, Generation: 5 + uint64(len(s.committed)), Size: 300, Name: "report.docx",
				BecameNs: &saved, Principal: &principal, Machine: &machine},
		}}}, nil
	case *flarefsv1.ClientMessage_ListDeleted:
		start := 0
		if after := c.ListDeleted.GetAfterId(); after != 0 {
			start = slices.IndexFunc(s.deleted, func(f *flarefsv1.DeletedFile) bool { return f.GetId() == after }) + 1
		}
		end := min(start+2, len(s.deleted))
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ListDeleted{ListDeleted: &flarefsv1.ListDeletedResult{
			Files: s.deleted[start:end],
			More:  end < len(s.deleted),
		}}}, nil
	case *flarefsv1.ClientMessage_Open:
		if c.Open.GetWant() == flarefsv1.Want_WANT_FOLDER {
			return &flarefsv1.Reply{Result: &flarefsv1.Reply_Open{Open: &flarefsv1.OpenResult{
				Entry: &flarefsv1.Entry{Id: 3, Name: c.Open.GetPath()[len(c.Open.GetPath())-1], Kind: flarefsv1.Kind_KIND_FOLDER},
			}}}, nil
		}
		if s.refuseCreate != flarefsv1.Code_CODE_UNSPECIFIED && c.Open.GetDisposition() == flarefsv1.Disposition_DISPOSITION_CREATE {
			return nil, &session.RefusalError{Code: s.refuseCreate}
		}
		gen := uint64(5)
		if c.Open.GetDisposition() == flarefsv1.Disposition_DISPOSITION_CREATE {
			gen = 0
		}
		path := c.Open.GetPath()
		if gen == 0 {
			if s.names == nil {
				s.names = map[string]uint64{}
			}
			s.names[path[len(path)-1]] = 40
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Open{Open: &flarefsv1.OpenResult{
			Entry:   &flarefsv1.Entry{Id: 40 + gen, Parent: 3, Name: path[len(path)-1], Kind: flarefsv1.Kind_KIND_FILE, Generation: gen},
			Created: gen == 0,
			Handle:  77,
		}}}, nil
	case *flarefsv1.ClientMessage_RestoreFolder:
		if s.refuseFolder != flarefsv1.Code_CODE_UNSPECIFIED {
			return nil, &session.RefusalError{Code: s.refuseFolder}
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_RestoreFolder{RestoreFolder: &flarefsv1.RestoreFolderResult{Folders: s.restoredFolders}}}, nil
	case *flarefsv1.ClientMessage_SetInfo:
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_SetInfo{SetInfo: &flarefsv1.Entry{Id: c.SetInfo.GetId()}}}, nil
	case *flarefsv1.ClientMessage_Restore:
		if s.loseRestore {
			return nil, session.ErrConnectionLost
		}
		if s.replaceOnRestore {
			for name := range s.names {
				s.names[name] = 99
			}
		}
		if s.refuseRestore != flarefsv1.Code_CODE_UNSPECIFIED {
			return nil, &session.RefusalError{Code: s.refuseRestore}
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Restore{Restore: &flarefsv1.Entry{}}}, nil
	case *flarefsv1.ClientMessage_Unlink:
		delete(s.names, c.Unlink.GetName())
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Unlink{Unlink: &flarefsv1.UnlinkResult{}}}, nil
	case *flarefsv1.ClientMessage_SetDelete:
		if !c.SetDelete.GetDeletePending() {
			return &flarefsv1.Reply{Result: &flarefsv1.Reply_SetDelete{SetDelete: &flarefsv1.Entry{Id: c.SetDelete.GetId()}}}, nil
		}
		for name, id := range s.names {
			if id == c.SetDelete.GetId() {
				delete(s.names, name)
			}
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_SetDelete{SetDelete: &flarefsv1.Entry{}}}, nil
	case *flarefsv1.ClientMessage_Release:
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Release{Release: &flarefsv1.ReleaseResult{}}}, nil
	default:
		return nil, errors.New("unexpected call " + session.CallKind(msg))
	}
}

// kinds returns the kinds of the calls made, in order.
func (s *historyServer) kinds() []string {
	kinds := make([]string, 0, len(s.calls))
	for _, c := range s.calls {
		kinds = append(kinds, session.CallKind(c))
	}
	return kinds
}

func (s *historyServer) find(kind string) *flarefsv1.ClientMessage {
	for _, c := range s.calls {
		if session.CallKind(c) == kind {
			return c
		}
	}
	return nil
}

func TestHistoryLists(t *testing.T) {
	s := &historyServer{}
	var out bytes.Buffer
	err := runHistory(context.Background(), s, historyConfig{path: []string{"Docs", "report.docx"}}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := s.kinds(), []string{"lookup", "list_generations"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	if got := s.find("list_generations").GetListGenerations().GetId(); got != 12 {
		t.Errorf("listed file %d, want 12", got)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("printed %q, want a heading and 3 Generations", out.String())
	}
	for i, want := range []string{"GENERATION", "12:5 (current)", "12:4", "9:2"} {
		if !strings.HasPrefix(lines[i], want) {
			t.Errorf("line %d = %q, want it to start with %q", i, lines[i], want)
		}
	}
	if written := time.Unix(1_800_000_000, 0).Local().Format("2006-01-02 15:04:05"); !strings.Contains(lines[2], written) || !strings.Contains(lines[2], "desk-1") {
		t.Errorf("line %q, want the written time %s and machine desk-1", lines[2], written)
	}
}

func TestHistoryRestores(t *testing.T) {
	tests := []struct {
		name            string
		ref             generationRef
		beside          bool
		wantPath        []string
		wantDisposition flarefsv1.Disposition
		wantRestore     *flarefsv1.Restore
	}{
		{
			name:            "in place, from another file that had the name",
			ref:             generationRef{id: 9, generation: 2},
			wantPath:        []string{"Docs", "report.docx"},
			wantDisposition: flarefsv1.Disposition_DISPOSITION_OPEN,
			wantRestore:     &flarefsv1.Restore{Id: 45, Handle: 77, BaseGeneration: 5, HistoryId: 12, FromId: 9, FromGeneration: 2},
		},
		{
			name:            "in place, one of the file's own by its Generation alone",
			ref:             generationRef{generation: 4},
			wantPath:        []string{"Docs", "report.docx"},
			wantDisposition: flarefsv1.Disposition_DISPOSITION_OPEN,
			wantRestore:     &flarefsv1.Restore{Id: 45, Handle: 77, BaseGeneration: 5, HistoryId: 12, FromId: 12, FromGeneration: 4},
		},
		{
			name:            "beside the file, as a new file",
			ref:             generationRef{id: 9, generation: 2},
			beside:          true,
			wantPath:        []string{"Docs", "report (restored 9-2).docx"},
			wantDisposition: flarefsv1.Disposition_DISPOSITION_CREATE,
			wantRestore:     &flarefsv1.Restore{Id: 40, Handle: 77, BaseGeneration: 0, HistoryId: 12, FromId: 9, FromGeneration: 2, Created: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &historyServer{}
			var out bytes.Buffer
			ref := tt.ref
			cfg := historyConfig{path: []string{"Docs", "report.docx"}, restore: &ref, beside: tt.beside}
			if err := runHistory(context.Background(), s, cfg, &out); err != nil {
				t.Fatal(err)
			}
			if got, want := s.kinds(), []string{"lookup", "open", "restore", "release"}; !slices.Equal(got, want) {
				t.Errorf("calls %v, want %v", got, want)
			}
			open := s.find("open").GetOpen()
			if !slices.Equal(open.GetPath(), tt.wantPath) || open.GetDisposition() != tt.wantDisposition || !open.GetAccess().GetWrite() {
				t.Errorf("opened %v with %v and access %v, want %v with %v and write", open.GetPath(), open.GetDisposition(), open.GetAccess(), tt.wantPath, tt.wantDisposition)
			}
			// A file created beside is held so no other Session can write,
			// delete or replace it before the restore, or its removal, is done.
			if beside := tt.beside; open.GetAccess().GetDelete() != beside || open.GetShare().GetWrite() == beside || open.GetShare().GetDelete() == beside || !open.GetShare().GetRead() {
				t.Errorf("opened with access %v and share %v; beside %v", open.GetAccess(), open.GetShare(), beside)
			}
			if got := s.find("restore").GetRestore(); !proto.Equal(got, tt.wantRestore) {
				t.Errorf("restore %v, want %v", got, tt.wantRestore)
			}
			if got := s.find("release").GetRelease().GetHandle(); got != 77 {
				t.Errorf("released Handle %d, want 77", got)
			}
			if !strings.Contains(out.String(), strings.Join(tt.wantPath, "/")) {
				t.Errorf("printed %q, want it to name %s", out.String(), strings.Join(tt.wantPath, "/"))
			}
		})
	}
}

func TestHistoryAfterAFailedRestore(t *testing.T) {
	tests := []struct {
		name      string
		server    historyServer
		beside    bool
		wantCalls []string
		wantErr   func(error) bool
		// wantNames is what's left in folder 3 of the names Open created.
		wantNames map[string]uint64
	}{
		{
			name:      "in place, refused: releases the Handle and leaves the file",
			server:    historyServer{refuseRestore: flarefsv1.Code_CODE_NOT_FOUND},
			wantCalls: []string{"lookup", "open", "restore", "release"},
			wantErr:   isRefusal(flarefsv1.Code_CODE_NOT_FOUND),
		},
		{
			name:      "beside, refused: removes the file it created",
			server:    historyServer{refuseRestore: flarefsv1.Code_CODE_NOT_FOUND},
			beside:    true,
			wantCalls: []string{"lookup", "open", "restore", "set_delete", "release"},
			wantErr:   isRefusal(flarefsv1.Code_CODE_NOT_FOUND),
			wantNames: map[string]uint64{},
		},
		{
			name:      "beside, refused after another Session replaced the file: removes only the file it created",
			server:    historyServer{refuseRestore: flarefsv1.Code_CODE_NOT_FOUND, replaceOnRestore: true},
			beside:    true,
			wantCalls: []string{"lookup", "open", "restore", "set_delete", "release"},
			wantErr:   isRefusal(flarefsv1.Code_CODE_NOT_FOUND),
			wantNames: map[string]uint64{"report (restored 12-3).docx": 99},
		},
		{
			name:      "beside, connection lost: keeps the file, as the restore may have landed",
			server:    historyServer{loseRestore: true},
			beside:    true,
			wantCalls: []string{"lookup", "open", "restore", "set_delete", "restore", "release"},
			wantErr:   func(err error) bool { return errors.Is(err, session.ErrConnectionLost) },
			wantNames: map[string]uint64{"report (restored 12-3).docx": 40},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &tt.server
			ref := generationRef{id: 12, generation: 3}
			err := runHistory(context.Background(), s, historyConfig{path: []string{"Docs", "report.docx"}, restore: &ref, beside: tt.beside}, &bytes.Buffer{})
			if !tt.wantErr(err) {
				t.Errorf("err = %v", err)
			}
			if got := s.kinds(); !slices.Equal(got, tt.wantCalls) {
				t.Errorf("calls %v, want %v", got, tt.wantCalls)
			}
			if d := s.find("set_delete").GetSetDelete(); d != nil && (d.GetId() != 40 || d.GetHandle() != 77 || d.GetDeletePending() == tt.server.loseRestore) {
				t.Errorf("set_delete %v, want file 40 through Handle 77, and marked unless the restore was lost", d)
			}
			if tt.wantNames != nil && !maps.Equal(s.names, tt.wantNames) {
				t.Errorf("left %v, want %v", s.names, tt.wantNames)
			}
		})
	}
}

// isRefusal reports whether an error is the server's refusal with code.
func isRefusal(code flarefsv1.Code) func(error) bool {
	return func(err error) bool {
		var refusal *session.RefusalError
		return errors.As(err, &refusal) && refusal.Code == code
	}
}

func TestNewHistoryConfig(t *testing.T) {
	valid := []string{"https://flarefs.example.com", "home", `Docs\report.docx`}
	tests := []struct {
		name    string
		args    []string
		flags   historyFlags
		want    historyConfig
		wantErr string
	}{
		{name: "a path with either separator", args: valid, want: historyConfig{volume: "home", path: []string{"Docs", "report.docx"}}},
		{name: "a restore", args: valid, flags: historyFlags{restore: "9:2", beside: true}, want: historyConfig{volume: "home", path: []string{"Docs", "report.docx"}, restore: &generationRef{9, 2}, beside: true}},
		{name: "a restore by Generation alone", args: valid, flags: historyFlags{restore: "4"}, want: historyConfig{volume: "home", path: []string{"Docs", "report.docx"}, restore: &generationRef{0, 4}}},
		{name: "JSON", args: valid, flags: historyFlags{json: true}, want: historyConfig{volume: "home", path: []string{"Docs", "report.docx"}, json: true}},
		{name: "no path", args: []string{"https://flarefs.example.com", "home", "/"}, wantErr: "names no file"},
		{name: "a bad volume ID", args: []string{"https://flarefs.example.com", "Home", "a"}, wantErr: "volume ID"},
		{name: "a bad Generation", args: valid, flags: historyFlags{restore: "9:x"}, wantErr: "--restore"},
		{name: "a Generation 0", args: valid, flags: historyFlags{restore: "0"}, wantErr: "--restore"},
		{name: "an ID 0", args: valid, flags: historyFlags{restore: "0:2"}, wantErr: "--restore"},
		{name: "an empty Generation 0 with its ID", args: valid, flags: historyFlags{restore: "9:0"}, want: historyConfig{volume: "home", path: []string{"Docs", "report.docx"}, restore: &generationRef{9, 0}}},
		{name: "beside without a restore", args: valid, flags: historyFlags{beside: true}, wantErr: "--beside needs --restore"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newHistoryConfig(tt.args, tt.flags, fakeEnv(true, &bytes.Buffer{}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.volume != tt.want.volume || !slices.Equal(got.path, tt.want.path) || got.beside != tt.want.beside || got.json != tt.want.json || got.creds.signIn == nil {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
			if (got.restore == nil) != (tt.want.restore == nil) || (got.restore != nil && *got.restore != *tt.want.restore) {
				t.Errorf("restore %v, want %v", got.restore, tt.want.restore)
			}
		})
	}
}

func TestBesideName(t *testing.T) {
	tests := []struct{ name, want string }{
		{"report.docx", "report (restored 9-2).docx"},
		{"notes", "notes (restored 9-2)"},
		{".profile", ".profile (restored 9-2)"},
		{"archive.tar.gz", "archive.tar (restored 9-2).gz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := besideName(tt.name, generationRef{9, 2}); got != tt.want {
				t.Errorf("besideName(%q) = %q, want %q", tt.name, got, tt.want)
			}
		})
	}
}

// deletedFiles are three deleted files, newest first, as historyServer
// lists them two to a page: the last was "report.docx" in Docs/Old, whose
// history keeps Generation 3 of file 9 as its newest.
func deletedFiles() []*flarefsv1.DeletedFile {
	return []*flarefsv1.DeletedFile{
		{Id: 30, Path: []string{"Docs", "a.txt"}, DeletedNs: 1_800_000_300e9, Newest: &flarefsv1.HistoricGeneration{Id: 30, Generation: 1, Size: 10, WrittenNs: 1_800_000_000e9},
			Principal: proto.String("bo@example.com"), Device: proto.String("fedcba9876543210fedcba9876543210"), Machine: proto.String("desk-2")},
		{Id: 21, Path: []string{"Docs", "b.txt"}, DeletedNs: 1_800_000_200e9, Newest: &flarefsv1.HistoricGeneration{Id: 21, Generation: 2, Size: 20, WrittenNs: 1_800_000_000e9}},
		{Id: 12, Path: []string{"Docs", "Old", "report.docx"}, DeletedNs: 1_800_000_100e9, Newest: &flarefsv1.HistoricGeneration{Id: 9, Generation: 3, Size: 300, WrittenNs: 1_800_000_000e9}},
	}
}

func TestHistoryListsDeleted(t *testing.T) {
	s := &historyServer{deleted: deletedFiles()}
	var out bytes.Buffer
	if err := runHistory(context.Background(), s, historyConfig{deleted: &deletedConfig{prefix: []string{"Docs"}}}, &out); err != nil {
		t.Fatal(err)
	}
	if got, want := s.kinds(), []string{"list_deleted", "list_deleted"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	first, second := s.calls[0].GetListDeleted(), s.calls[1].GetListDeleted()
	if !first.GetFolders() || !second.GetFolders() {
		t.Error("a page wasn't asked for folders too")
	}
	if !slices.Equal(first.GetPath(), []string{"Docs"}) || first.GetAfterId() != 0 || first.GetAfterDeletedNs() != 0 {
		t.Errorf("first page %v, want Docs from the start", first)
	}
	if !slices.Equal(second.GetPath(), []string{"Docs"}) || second.GetAfterId() != 21 || second.GetAfterDeletedNs() != 1_800_000_200e9 {
		t.Errorf("second page %v, want Docs after file 21", second)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("printed %q, want a heading and 3 files", out.String())
	}
	for i, want := range []string{"ID", "30 ", "21 ", "12 "} {
		if !strings.HasPrefix(lines[i], want) {
			t.Errorf("line %d = %q, want it to start with %q", i, lines[i], want)
		}
	}
	deleted := time.Unix(1_800_000_100, 0).Local().Format("2006-01-02 15:04:05")
	if !strings.Contains(lines[3], deleted) || !strings.Contains(lines[3], "300") || !strings.HasSuffix(lines[3], "Docs/Old/report.docx") {
		t.Errorf("line %q, want the delete time %s, size 300 and the path", lines[3], deleted)
	}
}

func TestHistoryRestoresDeleted(t *testing.T) {
	tests := []struct {
		name     string
		beside   bool
		wantPath []string
	}{
		{name: "to its path", wantPath: []string{"Docs", "Old", "report.docx"}},
		{name: "beside its path", beside: true, wantPath: []string{"Docs", "Old", "report (restored 9-3).docx"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &historyServer{deleted: deletedFiles()}
			var out bytes.Buffer
			cfg := historyConfig{deleted: &deletedConfig{prefix: []string{"Docs"}, restore: 12}, beside: tt.beside}
			if err := runHistory(context.Background(), s, cfg, &out); err != nil {
				t.Fatal(err)
			}
			if got, want := s.kinds(), []string{"list_deleted", "list_deleted", "restore_folder", "open", "restore", "release"}; !slices.Equal(got, want) {
				t.Errorf("calls %v, want %v", got, want)
			}
			// The folders are made as need be, then the file is created.
			folders := &flarefsv1.RestoreFolder{Path: []string{"Docs", "Old"}}
			if got := s.calls[2].GetRestoreFolder(); !proto.Equal(got, folders) {
				t.Errorf("restored folders %v, want %v", got, folders)
			}
			open := s.calls[3].GetOpen()
			if !slices.Equal(open.GetPath(), tt.wantPath) || open.GetDisposition() != flarefsv1.Disposition_DISPOSITION_CREATE || !open.GetAccess().GetWrite() {
				t.Errorf("opened %v, want %v created for write", open, tt.wantPath)
			}
			// The file was made for the restore, so it takes the Generation's attributes.
			want := &flarefsv1.Restore{Id: 40, Handle: 77, BaseGeneration: 0, HistoryId: 12, FromId: 9, FromGeneration: 3, Created: true}
			if got := s.find("restore").GetRestore(); !proto.Equal(got, want) {
				t.Errorf("restore %v, want %v", got, want)
			}
			if !strings.Contains(out.String(), strings.Join(tt.wantPath, "/")) {
				t.Errorf("printed %q, want it to name %s", out.String(), strings.Join(tt.wantPath, "/"))
			}
		})
	}
}

func TestHistoryRefusesToRestoreDeleted(t *testing.T) {
	tests := []struct {
		name      string
		server    historyServer
		restore   uint64
		wantCalls []string
		wantErr   string
		wantCode  flarefsv1.Code
	}{
		{
			name:      "onto a name that's taken",
			server:    historyServer{deleted: deletedFiles(), refuseCreate: flarefsv1.Code_CODE_EXISTS},
			restore:   30,
			wantCalls: []string{"list_deleted", "restore_folder", "open"},
			wantErr:   "--beside",
			wantCode:  flarefsv1.Code_CODE_EXISTS,
		},
		{
			name:      "a file that isn't listed",
			server:    historyServer{deleted: deletedFiles()},
			restore:   99,
			wantCalls: []string{"list_deleted", "list_deleted"},
			wantErr:   "no deleted file or folder with ID 99",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &tt.server
			err := runHistory(context.Background(), s, historyConfig{deleted: &deletedConfig{prefix: []string{"Docs"}, restore: tt.restore}}, &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want one mentioning %q", err, tt.wantErr)
			}
			if tt.wantCode != flarefsv1.Code_CODE_UNSPECIFIED && !isRefusal(tt.wantCode)(err) {
				t.Errorf("err = %v, want the refusal %v", err, tt.wantCode)
			}
			if got := s.kinds(); !slices.Equal(got, tt.wantCalls) {
				t.Errorf("calls %v, want %v", got, tt.wantCalls)
			}
		})
	}
}

// deletedFolder is the folder "Docs/Empty" as ListDeleted gives it.
func deletedFolder() *flarefsv1.DeletedFile {
	return &flarefsv1.DeletedFile{
		Id: 33, Path: []string{"Docs", "Empty"}, DeletedNs: 1_800_000_400e9, Principal: proto.String("bo@example.com"), Machine: proto.String("desk-2"),
		Folder: &flarefsv1.DeletedFolder{Attributes: 2, CreatedNs: 1_700_000_000e9, WrittenNs: 1_800_000_000e9},
	}
}

func TestHistoryListsDeletedFolders(t *testing.T) {
	at := func(seconds int64) string { return time.Unix(seconds, 0).Local().Format("2006-01-02 15:04:05") }
	tests := []struct {
		name string
		json bool
		want string
	}{
		{
			name: "in the table, marked as one",
			want: "ID  DELETED              BY              MACHINE  SIZE    WRITTEN              PATH\n" +
				"33  " + at(1_800_000_400) + "  bo@example.com  desk-2   folder  " + at(1_800_000_000) + "  Docs/Empty\n" +
				"30  " + at(1_800_000_300) + "  bo@example.com  desk-2   10      " + at(1_800_000_000) + "  Docs/a.txt\n",
		},
		{
			name: "as JSON, with no Generation",
			json: true,
			want: `{"id":33,"kind":"folder","path":"Docs/Empty","deleted":"2027-01-15T08:06:40.000000000Z","deleted_by":{"principal":"bo@example.com","machine":"desk-2"},` +
				`"created":"2023-11-14T22:13:20.000000000Z","written":"2027-01-15T08:00:00.000000000Z"}` + "\n" +
				`{"id":30,"kind":"file","path":"Docs/a.txt","deleted":"2027-01-15T08:05:00.000000000Z","deleted_by":{"principal":"bo@example.com","device":"fedcba9876543210fedcba9876543210","machine":"desk-2"},` +
				`"generation":"30:1","size":10,"created":"1970-01-01T00:00:00.000000000Z","written":"2027-01-15T08:00:00.000000000Z"}` + "\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &historyServer{deleted: []*flarefsv1.DeletedFile{deletedFolder(), deletedFiles()[0]}}
			var out bytes.Buffer
			if err := runHistory(context.Background(), s, historyConfig{deleted: &deletedConfig{}, json: tt.json}, &out); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Errorf("printed\n%s\nwant\n%s", out.String(), tt.want)
			}
		})
	}
}

func TestHistoryRestoresDeletedFolder(t *testing.T) {
	tests := []struct {
		name      string
		refuse    flarefsv1.Code
		beside    bool
		json      bool
		wantCalls []string
		wantOut   string
		wantErr   string
	}{
		{name: "to its path, saying its contents aren't back", wantCalls: []string{"list_deleted", "restore_folder"}, wantOut: "Restored deleted folder 33 to Docs/Empty, without anything that was in it\n"},
		{name: "as JSON", json: true, wantCalls: []string{"list_deleted", "restore_folder"}, wantOut: `{"id":33,"kind":"folder","path":"Docs/Empty"}` + "\n"},
		{name: "not onto a name that's taken", refuse: flarefsv1.Code_CODE_EXISTS, wantCalls: []string{"list_deleted", "restore_folder"}, wantErr: "Docs/Empty exists"},
		{name: "not beside its path, which calls nothing", beside: true, wantCalls: []string{"list_deleted"}, wantErr: "--beside is only for files"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &historyServer{deleted: []*flarefsv1.DeletedFile{deletedFolder()}, refuseFolder: tt.refuse}
			var out bytes.Buffer
			err := runHistory(context.Background(), s, historyConfig{deleted: &deletedConfig{restore: 33}, beside: tt.beside, json: tt.json}, &out)
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("err = %v, want one mentioning %q", err, tt.wantErr)
			}
			if got := s.kinds(); !slices.Equal(got, tt.wantCalls) {
				t.Errorf("calls %v, want %v", got, tt.wantCalls)
			}
			if call := s.find("restore_folder"); call != nil && !proto.Equal(call.GetRestoreFolder(), &flarefsv1.RestoreFolder{Id: 33}) {
				t.Errorf("restored %v, want folder 33 by its ID", call.GetRestoreFolder())
			}
			if out.String() != tt.wantOut {
				t.Errorf("printed %q, want %q", out.String(), tt.wantOut)
			}
		})
	}
}

// TestHistoryRestoresAFileIntoARestoredFolder checks what's done about the
// folders a deleted file was in: making the file moves the written time of the
// one it's in, so if that came back with its own, it's set again at the end.
func TestHistoryRestoresAFileIntoARestoredFolder(t *testing.T) {
	made := func(id uint64, recorded bool) *flarefsv1.RestoredFolder {
		return &flarefsv1.RestoredFolder{Entry: &flarefsv1.Entry{Id: id, WrittenNs: int64(id) * 1e9}, Recorded: recorded}
	}
	tests := []struct {
		name      string
		folders   []*flarefsv1.RestoredFolder
		refuse    flarefsv1.Code
		oldServer bool
		wantCalls []string
		wantTime  bool
	}{
		{name: "both recorded", folders: []*flarefsv1.RestoredFolder{made(50, true), made(51, true)}, wantCalls: []string{"restore_folder", "open", "restore", "release", "set_info"}, wantTime: true},
		{name: "after a refused restore too", folders: []*flarefsv1.RestoredFolder{made(51, true)}, refuse: flarefsv1.Code_CODE_NOT_FOUND, wantCalls: []string{"restore_folder", "open", "restore", "set_delete", "release", "set_info"}, wantTime: true},
		{name: "the last with no record", folders: []*flarefsv1.RestoredFolder{made(50, true), made(51, false)}, wantCalls: []string{"restore_folder", "open", "restore", "release"}},
		{name: "both there already", wantCalls: []string{"restore_folder", "open", "restore", "release"}},
		{name: "a server that doesn't know RestoreFolder", oldServer: true, wantCalls: []string{"restore_folder", "open", "open", "open", "restore", "release"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &historyServer{deleted: deletedFiles()[2:], restoredFolders: tt.folders, refuseRestore: tt.refuse}
			if tt.oldServer {
				s.refuseFolder = flarefsv1.Code_CODE_BAD_MESSAGE
			}
			err := runHistory(context.Background(), s, historyConfig{deleted: &deletedConfig{restore: 12}}, &bytes.Buffer{})
			if (err != nil) != (tt.refuse != flarefsv1.Code_CODE_UNSPECIFIED) {
				t.Errorf("err = %v", err)
			}
			if got, want := s.kinds(), append([]string{"list_deleted"}, tt.wantCalls...); !slices.Equal(got, want) {
				t.Errorf("calls %v, want %v", got, want)
			}
			if tt.wantTime {
				want := &flarefsv1.SetInfo{Id: 51, WrittenNs: proto.Int64(51e9)}
				if got := s.find("set_info").GetSetInfo(); !proto.Equal(got, want) {
					t.Errorf("set %v, want %v", got, want)
				}
			}
			if tt.oldServer {
				for i, want := range [][]string{{"Docs"}, {"Docs", "Old"}} {
					open := s.calls[2+i].GetOpen()
					if !slices.Equal(open.GetPath(), want) || open.GetWant() != flarefsv1.Want_WANT_FOLDER || open.GetDisposition() != flarefsv1.Disposition_DISPOSITION_OPEN_IF {
						t.Errorf("open %d = %v, want folder %v opened or created", i, open, want)
					}
				}
			}
		})
	}
}

// stoppingServer ends the command as the call named at arrives, as openSession
// does for a Rollback, and like a Session, makes no call once its context ends.
// If answers is set, it answers that call first.
type stoppingServer struct {
	*historyServer
	at      string
	answers bool
	stop    context.CancelCauseFunc
}

func (s *stoppingServer) Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	if session.CallKind(msg) == s.at {
		if s.answers {
			defer s.stop(errRolledBack)
		} else {
			s.stop(errRolledBack)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.historyServer.Call(ctx, msg)
}

// TestHistoryLeavesAFoldersTimeAfterARollback checks that the ID of a folder
// from before a Rollback, which may now be another's, isn't used after it.
func TestHistoryLeavesAFoldersTimeAfterARollback(t *testing.T) {
	for _, at := range []string{"open", "restore"} {
		t.Run(at, func(t *testing.T) {
			ctx, stop := context.WithCancelCause(context.Background())
			defer stop(nil)
			s := &stoppingServer{at: at, stop: stop, historyServer: &historyServer{
				deleted:         deletedFiles()[2:],
				restoredFolders: []*flarefsv1.RestoredFolder{{Entry: &flarefsv1.Entry{Id: 51, WrittenNs: 51e9}, Recorded: true}},
			}}
			err := rolledBack(ctx, runHistory(ctx, s, historyConfig{deleted: &deletedConfig{restore: 12}}, &bytes.Buffer{}))
			if !errors.Is(err, errRolledBack) {
				t.Errorf("err = %v, want %v", err, errRolledBack)
			}
			if got := s.kinds(); !slices.Contains(got, "restore_folder") || slices.Contains(got, "set_info") {
				t.Errorf("calls %v, want a restore_folder and no set_info", got)
			}
		})
	}
}

// historyConns gives the history command connections to a historyServer. The
// first drops as the call named dropsAt is sent, and the Volume has another
// Incarnation after that if rollsBack is set. interrupt is called once the call
// named interruptsAt has been answered, before the answer arrives.
type historyConns struct {
	*historyServer
	dropsAt, interruptsAt string
	rollsBack             bool
	interrupt             context.CancelFunc
	// conns counts the connections made.
	conns int
}

func (d *historyConns) Dial(context.Context) (session.Transport, error) {
	d.conns++
	return &historyConn{d: d, volumeConn: &volumeConn{n: d.conns, replies: make(chan []byte, 100), closed: make(chan struct{})}}, nil
}

// historyConn is a connection historyConns made: a volumeConn whose calls the
// historyServer answers.
type historyConn struct {
	*volumeConn
	d *historyConns
}

func (c *historyConn) Write(ctx context.Context, b []byte) error {
	var m flarefsv1.ClientMessage
	if err := proto.Unmarshal(b, &m); err != nil {
		return err
	}
	kind := session.CallKind(&m)
	if c.n == 1 && kind == c.d.dropsAt {
		_ = c.Close()
	}
	select {
	case <-c.closed:
		return errors.New("the connection dropped")
	default:
	}
	var reply *flarefsv1.Reply
	if m.GetHello() != nil {
		incarnation := "one"
		if c.n > 1 && c.d.rollsBack {
			incarnation = "two"
		}
		reply = &flarefsv1.Reply{Result: &flarefsv1.Reply_Hello{Hello: &flarefsv1.HelloResult{
			Session: fmt.Sprintf("s%d", c.n), Incarnation: []byte(incarnation), CacheKey: bytes.Repeat([]byte{7}, session.CacheKeyLength),
		}}}
	} else {
		var err error
		reply, err = c.d.Call(ctx, &m)
		var refusal *session.RefusalError
		if errors.As(err, &refusal) {
			reply = refusedWith(refusal.Code)
		} else if err != nil {
			return err
		}
	}
	if kind == c.d.interruptsAt {
		c.d.interrupt()
	}
	reply.Id = m.GetId()
	b, err := proto.Marshal(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_Reply{Reply: reply}})
	if err != nil {
		return err
	}
	c.replies <- b
	return nil
}

// history runs the history command with args after the server and the Volume,
// and returns what it printed to stdout.
func (d *historyConns) history(ctx context.Context, args ...string) (string, error) {
	var out bytes.Buffer
	env := fakeEnv(true, &bytes.Buffer{})
	env.stdout = &out
	env.newDialer = func(mountConfig) session.Dialer { return d }
	err := run(ctx, append([]string{"history", "https://flarefs.example.com", "home"}, args...), env)
	return out.String(), err
}

// TestHistoryRestoreNoticesARollback drops the connection as a call a restore
// makes is sent, most of them those that tidy up after it. With the same
// Incarnation after, the restore ends as it would have. With another, it says
// so, as the Rollback may have undone the restore (ADR 0027).
func TestHistoryRestoreNoticesARollback(t *testing.T) {
	inFolder := historyServer{deleted: deletedFiles()[2:], restoredFolders: []*flarefsv1.RestoredFolder{{Entry: &flarefsv1.Entry{Id: 51, WrittenNs: 51e9}, Recorded: true}}}
	refused := historyServer{refuseRestore: flarefsv1.Code_CODE_NOT_FOUND}
	for _, tt := range []struct {
		name    string
		server  historyServer
		dropsAt string
		args    []string
		// says is what it prints if the Volume wasn't rolled back, or nothing
		// if the restore is refused.
		says string
	}{
		{name: "in place", dropsAt: "release", args: []string{"Docs/report.docx", "--restore", "12:4"}, says: "Restored 12:4 to Docs/report.docx\n"},
		{name: "beside", dropsAt: "release", args: []string{"Docs/report.docx", "--restore", "12:4", "--beside"}, says: "Restored 12:4 to Docs/report (restored 12-4).docx\n"},
		{name: "as JSON", dropsAt: "release", args: []string{"Docs/report.docx", "--restore", "12:4", "--json"}, says: `{"generation":"12:4","path":"Docs/report.docx"}` + "\n"},
		{name: "a deleted file", server: inFolder, dropsAt: "release", args: []string{"--deleted", "/", "--restore", "12"}, says: "Restored deleted file 12, as 9:3, to Docs/Old/report.docx\n"},
		{name: "a deleted file, before it's restored", server: inFolder, dropsAt: "open", args: []string{"--deleted", "/", "--restore", "12"}, says: "Restored deleted file 12, as 9:3, to Docs/Old/report.docx\n"},
		{name: "a deleted file, at its folder's time", server: inFolder, dropsAt: "set_info", args: []string{"--deleted", "/", "--restore", "12"}, says: "Restored deleted file 12, as 9:3, to Docs/Old/report.docx\n"},
		{name: "refused", server: refused, dropsAt: "set_delete", args: []string{"Docs/report.docx", "--restore", "12:4", "--beside"}},
	} {
		for _, rollsBack := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, rolled back %t", tt.name, rollsBack), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					server := tt.server
					d := &historyConns{historyServer: &server, dropsAt: tt.dropsAt, rollsBack: rollsBack}
					out, err := d.history(t.Context(), tt.args...)
					if d.conns != 2 {
						t.Errorf("%d connections, want 2", d.conns)
					}
					switch {
					case rollsBack:
						if !errors.Is(err, errHistoryRolledBack) || exitStatus(err) != 1 {
							t.Errorf("err = %v, want %v, with exit status 1", err, errHistoryRolledBack)
						}
						if out != "" {
							t.Errorf("printed %q, want nothing", out)
						}
					case tt.says == "":
						if !isRefusal(flarefsv1.Code_CODE_NOT_FOUND)(err) || out != "" {
							t.Errorf("err = %v and printed %q, want the refusal and nothing", err, out)
						}
					case err != nil || out != tt.says:
						t.Errorf("err = %v and printed %q, want %q", err, out, tt.says)
					}
				})
			})
		}
	}
}

// TestHistoryRestoresNoFolderAfterARollback checks that a folder isn't reported
// as restored if the Volume was rolled back since the server's answer, which no
// call follows.
func TestHistoryRestoresNoFolderAfterARollback(t *testing.T) {
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)
	folder := deletedFolder()
	s := &stoppingServer{at: "restore_folder", answers: true, stop: stop, historyServer: &historyServer{deleted: []*flarefsv1.DeletedFile{folder}}}
	var out bytes.Buffer
	err := rolledBack(ctx, runHistory(ctx, s, historyConfig{deleted: &deletedConfig{restore: folder.GetId()}}, &out))
	if !errors.Is(err, errRolledBack) || out.Len() != 0 {
		t.Errorf("err = %v and printed %q, want %v and nothing", err, out.String(), errRolledBack)
	}
}

// TestHistoryRestoreInterrupted checks that a restore stopped as Ctrl-C does
// still releases its Handle, and still notices a Rollback as it does, after
// which the Handle has gone and no call is sent. A call
// that has been sent is waited for, so the restore ends as it would have.
func TestHistoryRestoreInterrupted(t *testing.T) {
	refused := flarefsv1.Code_CODE_NOT_FOUND
	saysRollback := func(err error) bool { return errors.Is(err, errHistoryRolledBack) }
	for _, tt := range []struct {
		name      string
		refuse    flarefsv1.Code
		dropsAt   string
		rollsBack bool
		says      string
		wantErr   func(error) bool
	}{
		{name: "connected", says: "Restored 12:4 to Docs/report (restored 12-4).docx\n"},
		{name: "the same Incarnation", dropsAt: "release", says: "Restored 12:4 to Docs/report (restored 12-4).docx\n"},
		{name: "another Incarnation", dropsAt: "release", rollsBack: true, wantErr: saysRollback},
		{name: "refused", refuse: refused, wantErr: isRefusal(refused)},
		{name: "refused, another Incarnation", refuse: refused, dropsAt: "set_delete", rollsBack: true, wantErr: saysRollback},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, interrupt := context.WithCancel(t.Context())
				defer interrupt()
				d := &historyConns{
					historyServer: &historyServer{refuseRestore: tt.refuse}, dropsAt: tt.dropsAt, rollsBack: tt.rollsBack,
					interruptsAt: "restore", interrupt: interrupt,
				}
				out, err := d.history(ctx, "Docs/report.docx", "--restore", "12:4", "--beside")
				if (tt.wantErr == nil && err != nil) || (tt.wantErr != nil && !tt.wantErr(err)) || out != tt.says {
					t.Errorf("err = %v and printed %q, want %q", err, out, tt.says)
				}
				want := uint64(77)
				if tt.rollsBack {
					want = 0
				}
				if got := d.find("release").GetRelease().GetHandle(); got != want {
					t.Errorf("calls %v, want Handle %d released, or none for 0", d.kinds(), want)
				}
			})
		})
	}
}

func TestNewHistoryConfigDeleted(t *testing.T) {
	valid := []string{"https://flarefs.example.com", "home"}
	tests := []struct {
		name    string
		args    []string
		flags   historyFlags
		want    deletedConfig
		beside  bool
		json    bool
		wantErr string
	}{
		{name: "the whole Volume", args: valid, flags: historyFlags{deleted: "/", deletedSet: true}, want: deletedConfig{prefix: nil}},
		{name: "the whole Volume, given empty", args: valid, flags: historyFlags{deletedSet: true}, want: deletedConfig{prefix: nil}},
		{name: "a folder with either separator", args: valid, flags: historyFlags{deleted: "Docs\\Old/", deletedSet: true}, want: deletedConfig{prefix: []string{"Docs", "Old"}}},
		{name: "a restore beside", args: valid, flags: historyFlags{deleted: "Docs", deletedSet: true, restore: "12", beside: true}, want: deletedConfig{prefix: []string{"Docs"}, restore: 12}, beside: true},
		{name: "JSON", args: valid, flags: historyFlags{deleted: "/", deletedSet: true, json: true}, json: true},
		{name: "a path as well", args: append(slices.Clone(valid), "a"), flags: historyFlags{deleted: "/", deletedSet: true}, wantErr: "with --deleted"},
		{name: "a Generation to restore", args: valid, flags: historyFlags{deleted: "/", deletedSet: true, restore: "9:2"}, wantErr: "--restore"},
		{name: "an ID 0", args: valid, flags: historyFlags{deleted: "/", deletedSet: true, restore: "0"}, wantErr: "--restore"},
		{name: "beside without a restore", args: valid, flags: historyFlags{deleted: "/", deletedSet: true, beside: true}, wantErr: "--beside needs --restore"},
		{name: "no path without --deleted", args: valid, wantErr: "<path>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newHistoryConfig(tt.args, tt.flags, fakeEnv(true, &bytes.Buffer{}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.deleted == nil || !slices.Equal(got.deleted.prefix, tt.want.prefix) || got.deleted.restore != tt.want.restore || got.beside != tt.beside || got.json != tt.json || got.creds.signIn == nil {
				t.Errorf("got %+v with %+v, want %+v", got, got.deleted, tt.want)
			}
		})
	}
}

// jsonLines returns the lines of out, having checked that each is a JSON
// object that parses on its own.
func jsonLines(t *testing.T, out string) []string {
	t.Helper()
	if out == "" {
		return nil
	}
	body, ended := strings.CutSuffix(out, "\n")
	if !ended {
		t.Errorf("printed %q, want the last line ended", out)
	}
	lines := strings.Split(body, "\n")
	for _, line := range lines {
		var object map[string]any
		if err := json.Unmarshal([]byte(line), &object); err != nil {
			t.Errorf("line %q doesn't parse on its own: %v", line, err)
		}
	}
	return lines
}

func TestHistoryListsAsJSON(t *testing.T) {
	machine := `front "desk" 1`
	s := &historyServer{
		file: &flarefsv1.Entry{
			Id: 12, Parent: 3, Name: `Q1 "final" <draft> & 予算.docx`, Kind: flarefsv1.Kind_KIND_FILE, Size: 300, Generation: 5,
			CreatedNs: 1_700_000_000e9, WrittenNs: 1_800_000_200e9 + 123_456_789,
		},
		generations: []*flarefsv1.HistoricGeneration{
			{Id: 12, Generation: 4, Size: 200, CreatedNs: 1_700_000_000e9, WrittenNs: 1_800_000_000e9, SupersededNs: 1_800_000_100e9 + 5e8, Machine: &machine, Name: "Отчёт за май.docx"},
			// An empty file written in 1970, on a machine and at a name that aren't known.
			{Id: 9, Generation: 0, SupersededNs: 1_799_000_100e9},
		},
	}
	var out bytes.Buffer
	if err := runHistory(context.Background(), s, historyConfig{path: []string{"Docs", "report.docx"}, json: true}, &out); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`{"generation":"12:5","current":true,"size":300,"created":"2023-11-14T22:13:20.000000000Z","written":"2027-01-15T08:03:20.123456789Z","name":"Q1 \"final\" <draft> & 予算.docx"}`,
		`{"generation":"12:4","current":false,"size":200,"created":"2023-11-14T22:13:20.000000000Z","written":"2027-01-15T08:00:00.000000000Z","superseded":"2027-01-15T08:01:40.500000000Z","machine":"front \"desk\" 1","name":"Отчёт за май.docx"}`,
		`{"generation":"9:0","current":false,"size":0,"created":"1970-01-01T00:00:00.000000000Z","written":"1970-01-01T00:00:00.000000000Z","superseded":"2027-01-03T18:15:00.000000000Z"}`,
	}
	if got := jsonLines(t, out.String()); !slices.Equal(got, want) {
		t.Errorf("printed\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestHistoryListsWhoAsJSON checks that each Generation, the current one
// too, says when it was saved and who saved it, where the server says.
func TestHistoryListsWhoAsJSON(t *testing.T) {
	principal, device, machine := "ana@example.com", "0123456789abcdef0123456789abcdef", "desk-1"
	saved, became := int64(1_800_000_200e9), int64(1_799_000_000e9)
	s := &historyServer{
		file: &flarefsv1.Entry{Id: 12, Parent: 3, Name: "a.txt", Kind: flarefsv1.Kind_KIND_FILE, Size: 3, Generation: 2, WrittenNs: 1_800_000_200e9},
		// The web app's Session names no Device.
		current: &flarefsv1.HistoricGeneration{Id: 12, Generation: 2, BecameNs: &saved, Principal: &principal, Machine: &machine},
		generations: []*flarefsv1.HistoricGeneration{
			{Id: 12, Generation: 1, Size: 2, BecameNs: &became, SupersededNs: 1_800_000_200e9, Principal: &principal, Device: &device, Machine: &machine, Name: "a.txt"},
		},
	}
	var out bytes.Buffer
	if err := runHistory(context.Background(), s, historyConfig{path: []string{"a.txt"}, json: true}, &out); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`{"generation":"12:2","current":true,"size":3,"created":"1970-01-01T00:00:00.000000000Z","written":"2027-01-15T08:03:20.000000000Z",` +
			`"saved":"2027-01-15T08:03:20.000000000Z","principal":"ana@example.com","machine":"desk-1","name":"a.txt"}`,
		`{"generation":"12:1","current":false,"size":2,"created":"1970-01-01T00:00:00.000000000Z","written":"1970-01-01T00:00:00.000000000Z",` +
			`"saved":"2027-01-03T18:13:20.000000000Z","superseded":"2027-01-15T08:03:20.000000000Z","principal":"ana@example.com","device":"0123456789abcdef0123456789abcdef","machine":"desk-1","name":"a.txt"}`,
	}
	if got := jsonLines(t, out.String()); !slices.Equal(got, want) {
		t.Errorf("printed\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// pagedWriter is standard output that notes how many calls the server had
// answered as each line was written, and fails once it has taken limit lines,
// unless limit is 0.
type pagedWriter struct {
	bytes.Buffer
	server *historyServer
	calls  []int
	limit  int
}

func (w *pagedWriter) Write(p []byte) (int, error) {
	if w.limit > 0 && len(w.calls) == w.limit {
		return 0, io.ErrClosedPipe
	}
	w.calls = append(w.calls, len(w.server.calls))
	return w.Buffer.Write(p)
}

func TestHistoryListsDeletedAsJSON(t *testing.T) {
	machine := "desk-1"
	files := deletedFiles()
	files[0].Path = []string{"Docs", `a "quoted" name.txt`}
	files[0].Newest.CreatedNs = 1_700_000_000e9
	files[0].Newest.Machine = &machine
	files[1].Path = []string{"Docs", "見積 & <old>", "b.txt"}
	// A deleted empty file.
	files[2].Newest = &flarefsv1.HistoricGeneration{Id: 12, WrittenNs: 1_800_000_000e9}
	lines := []string{
		`{"id":30,"kind":"file","path":"Docs/a \"quoted\" name.txt","deleted":"2027-01-15T08:05:00.000000000Z",` +
			`"deleted_by":{"principal":"bo@example.com","device":"fedcba9876543210fedcba9876543210","machine":"desk-2"},"generation":"30:1","size":10,"created":"2023-11-14T22:13:20.000000000Z","written":"2027-01-15T08:00:00.000000000Z","machine":"desk-1"}`,
		`{"id":21,"kind":"file","path":"Docs/見積 & <old>/b.txt","deleted":"2027-01-15T08:03:20.000000000Z","generation":"21:2","size":20,"created":"1970-01-01T00:00:00.000000000Z","written":"2027-01-15T08:00:00.000000000Z"}`,
		`{"id":12,"kind":"file","path":"Docs/Old/report.docx","deleted":"2027-01-15T08:01:40.000000000Z","generation":"12:0","size":0,"created":"1970-01-01T00:00:00.000000000Z","written":"2027-01-15T08:00:00.000000000Z"}`,
	}
	tests := []struct {
		name    string
		deleted []*flarefsv1.DeletedFile
		limit   int
		want    []string
		// wantCalls is how many calls had been made as each line was printed.
		wantCalls []int
		wantErr   error
	}{
		{name: "each page as it arrives", deleted: files, want: lines, wantCalls: []int{1, 1, 2}},
		{name: "nothing, if nothing is deleted"},
		{name: "no more pages once the output is closed", deleted: files, limit: 1, want: lines[:1], wantCalls: []int{1}, wantErr: io.ErrClosedPipe},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &historyServer{deleted: tt.deleted}
			out := &pagedWriter{server: s, limit: tt.limit}
			err := runHistory(context.Background(), s, historyConfig{deleted: &deletedConfig{}, json: true}, out)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if got := jsonLines(t, out.String()); !slices.Equal(got, tt.want) {
				t.Errorf("printed\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
			if !slices.Equal(out.calls, tt.wantCalls) {
				t.Errorf("calls made as each line was printed %v, want %v", out.calls, tt.wantCalls)
			}
			if tt.wantErr != nil && len(s.calls) != 1 {
				t.Errorf("made %d calls, want it to stop at the first page", len(s.calls))
			}
		})
	}
}

func TestHistoryRestoresAsJSON(t *testing.T) {
	const name = `Q1 "final" 予算.docx`
	deleted := []*flarefsv1.DeletedFile{
		{Id: 12, Path: []string{"Docs & more", name}, Newest: &flarefsv1.HistoricGeneration{Id: 9, Generation: 3}},
	}
	tests := []struct {
		name string
		cfg  historyConfig
		want string
	}{
		{
			name: "in place",
			cfg:  historyConfig{path: []string{"Docs & more", name}, restore: &generationRef{id: 9, generation: 2}},
			want: `{"generation":"9:2","path":"Docs & more/Q1 \"final\" 予算.docx"}`,
		},
		{
			name: "in place, by its Generation alone",
			cfg:  historyConfig{path: []string{"Docs & more", name}, restore: &generationRef{generation: 4}},
			want: `{"generation":"12:4","path":"Docs & more/Q1 \"final\" 予算.docx"}`,
		},
		{
			name: "beside the file",
			cfg:  historyConfig{path: []string{"Docs & more", name}, restore: &generationRef{id: 9, generation: 2}, beside: true},
			want: `{"generation":"9:2","path":"Docs & more/Q1 \"final\" 予算 (restored 9-2).docx"}`,
		},
		{
			name: "a deleted file",
			cfg:  historyConfig{deleted: &deletedConfig{restore: 12}},
			want: `{"id":12,"kind":"file","generation":"9:3","path":"Docs & more/Q1 \"final\" 予算.docx"}`,
		},
		{
			name: "a deleted file, beside its path",
			cfg:  historyConfig{deleted: &deletedConfig{restore: 12}, beside: true},
			want: `{"id":12,"kind":"file","generation":"9:3","path":"Docs & more/Q1 \"final\" 予算 (restored 9-3).docx"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.cfg.json = true
			for _, refuse := range []bool{false, true} {
				s := &historyServer{
					file:    &flarefsv1.Entry{Id: 12, Parent: 3, Name: name, Kind: flarefsv1.Kind_KIND_FILE, Generation: 5},
					deleted: deleted,
				}
				want := []string{tt.want}
				if refuse {
					s.refuseRestore, want = flarefsv1.Code_CODE_NOT_FOUND, nil
				}
				var out bytes.Buffer
				if err := runHistory(context.Background(), s, tt.cfg, &out); (err != nil) != refuse {
					t.Errorf("refused %v: err = %v", refuse, err)
				}
				if got := jsonLines(t, out.String()); !slices.Equal(got, want) {
					t.Errorf("refused %v: printed %q, want %q", refuse, got, want)
				}
			}
		})
	}
}

// TestHistoryTablesStayAsTheyAre checks what's printed without --json.
func TestHistoryTablesStayAsTheyAre(t *testing.T) {
	at := func(seconds int64) string { return time.Unix(seconds, 0).Local().Format("2006-01-02 15:04:05") }
	tests := []struct {
		name string
		cfg  historyConfig
		want string
	}{
		{
			name: "a file's Generations",
			cfg:  historyConfig{path: []string{"Docs", "report.docx"}},
			want: "GENERATION      SIZE  WRITTEN              SAVED                SUPERSEDED           BY               MACHINE  NAME\n" +
				"12:5 (current)  300                        " + at(1_800_000_100) + "                       ana@example.com  desk-1   report.docx\n" +
				"12:4            200   " + at(1_800_000_000) + "  " + at(1_799_900_000) + "  " + at(1_800_000_100) + "  ana@example.com  desk-1   report.docx\n" +
				"9:2             100   " + at(1_799_000_000) + "                       " + at(1_799_000_100) + "                            report.docx\n",
		},
		{
			name: "deleted files",
			cfg:  historyConfig{deleted: &deletedConfig{}},
			want: "ID  DELETED              BY              MACHINE  SIZE  WRITTEN              PATH\n" +
				"30  " + at(1_800_000_300) + "  bo@example.com  desk-2   10    " + at(1_800_000_000) + "  Docs/a.txt\n" +
				"21  " + at(1_800_000_200) + "                           20    " + at(1_800_000_000) + "  Docs/b.txt\n" +
				"12  " + at(1_800_000_100) + "                           300   " + at(1_800_000_000) + "  Docs/Old/report.docx\n",
		},
		{
			name: "a restore",
			cfg:  historyConfig{path: []string{"Docs", "report.docx"}, restore: &generationRef{9, 2}},
			want: "Restored 9:2 to Docs/report.docx\n",
		},
		{
			name: "a restore of a deleted file",
			cfg:  historyConfig{deleted: &deletedConfig{restore: 12}},
			want: "Restored deleted file 12, as 9:3, to Docs/Old/report.docx\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := runHistory(context.Background(), &historyServer{deleted: deletedFiles()}, tt.cfg, &out); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Errorf("printed\n%s\nwant\n%s", out.String(), tt.want)
			}
		})
	}
}

// TestHistoryListsAFileThatIsBeingSaved checks that a commit between looking
// the file up and listing its history doesn't list one Generation as both
// current and earlier.
func TestHistoryListsAFileThatIsBeingSaved(t *testing.T) {
	tests := []struct {
		name            string
		commits         int
		wantGenerations []string
		wantCalls       int
		wantErr         string
	}{
		{name: "one commit: looks again", commits: 1, wantGenerations: []string{"12:6 true", "12:5 false", "12:4 false", "9:2 false"}, wantCalls: 4},
		{name: "a commit every time: gives up", commits: 100, wantCalls: 6, wantErr: "being saved"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &historyServer{commits: tt.commits}
			var out bytes.Buffer
			err := runHistory(context.Background(), s, historyConfig{path: []string{"Docs", "report.docx"}, json: true}, &out)
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("err = %v, want one mentioning %q", err, tt.wantErr)
			}
			var got []string
			for _, line := range jsonLines(t, out.String()) {
				var g struct {
					Generation string
					Current    bool
				}
				if err := json.Unmarshal([]byte(line), &g); err != nil {
					t.Fatal(err)
				}
				got = append(got, fmt.Sprintf("%s %t", g.Generation, g.Current))
			}
			if !slices.Equal(got, tt.wantGenerations) {
				t.Errorf("listed %v, want %v", got, tt.wantGenerations)
			}
			if len(s.calls) != tt.wantCalls {
				t.Errorf("made %d calls, want %d", len(s.calls), tt.wantCalls)
			}
		})
	}
}
