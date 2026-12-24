package main

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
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
	// deleted is what ListDeleted lists, newest first, two to a page.
	deleted []*flarefsv1.DeletedFile
	// refuseCreate refuses an Open that creates a file with this code,
	// unless it's unset.
	refuseCreate flarefsv1.Code
}

func (s *historyServer) Call(_ context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	s.calls = append(s.calls, msg)
	switch c := msg.GetCall().(type) {
	case *flarefsv1.ClientMessage_Lookup:
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Lookup{Lookup: &flarefsv1.LookupResult{Entry: &flarefsv1.Entry{
			Id: 12, Parent: 3, Name: "report.docx", Kind: flarefsv1.Kind_KIND_FILE, Size: 300, Generation: 5,
		}}}}, nil
	case *flarefsv1.ClientMessage_ListGenerations:
		machine := "desk-1"
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ListGenerations{ListGenerations: &flarefsv1.ListGenerationsResult{
			Generations: []*flarefsv1.HistoricGeneration{
				{Id: 12, Generation: 4, Size: 200, WrittenNs: 1_800_000_000e9, SupersededNs: 1_800_000_100e9, Machine: &machine, Name: "report.docx"},
				{Id: 9, Generation: 2, Size: 100, WrittenNs: 1_799_000_000e9, SupersededNs: 1_799_000_100e9, Name: "report.docx"},
			},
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
			wantCalls: []string{"lookup", "open", "restore", "release"},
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
			if d := s.find("set_delete").GetSetDelete(); d != nil && (d.GetId() != 40 || d.GetHandle() != 77 || !d.GetDeletePending()) {
				t.Errorf("set_delete %v, want file 40 marked through Handle 77", d)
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
			if got.volume != tt.want.volume || !slices.Equal(got.path, tt.want.path) || got.beside != tt.want.beside || got.creds.signIn == nil {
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
		{Id: 30, Path: []string{"Docs", "a.txt"}, DeletedNs: 1_800_000_300e9, Newest: &flarefsv1.HistoricGeneration{Id: 30, Generation: 1, Size: 10, WrittenNs: 1_800_000_000e9}},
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
			if got, want := s.kinds(), []string{"list_deleted", "list_deleted", "open", "open", "open", "restore", "release"}; !slices.Equal(got, want) {
				t.Errorf("calls %v, want %v", got, want)
			}
			// The folders are made as need be, then the file is created.
			for i, want := range [][]string{{"Docs"}, {"Docs", "Old"}} {
				open := s.calls[2+i].GetOpen()
				if !slices.Equal(open.GetPath(), want) || open.GetWant() != flarefsv1.Want_WANT_FOLDER || open.GetDisposition() != flarefsv1.Disposition_DISPOSITION_OPEN_IF {
					t.Errorf("open %d = %v, want folder %v opened or created", i, open, want)
				}
			}
			open := s.calls[4].GetOpen()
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
			wantCalls: []string{"list_deleted", "open", "open"},
			wantErr:   "--beside",
			wantCode:  flarefsv1.Code_CODE_EXISTS,
		},
		{
			name:      "a file that isn't listed",
			server:    historyServer{deleted: deletedFiles()},
			restore:   99,
			wantCalls: []string{"list_deleted", "list_deleted"},
			wantErr:   "no deleted file with ID 99",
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

func TestNewHistoryConfigDeleted(t *testing.T) {
	valid := []string{"https://flarefs.example.com", "home"}
	tests := []struct {
		name    string
		args    []string
		flags   historyFlags
		want    deletedConfig
		beside  bool
		wantErr string
	}{
		{name: "the whole Volume", args: valid, flags: historyFlags{deleted: "/", deletedSet: true}, want: deletedConfig{prefix: nil}},
		{name: "the whole Volume, given empty", args: valid, flags: historyFlags{deletedSet: true}, want: deletedConfig{prefix: nil}},
		{name: "a folder with either separator", args: valid, flags: historyFlags{deleted: "Docs\\Old/", deletedSet: true}, want: deletedConfig{prefix: []string{"Docs", "Old"}}},
		{name: "a restore beside", args: valid, flags: historyFlags{deleted: "Docs", deletedSet: true, restore: "12", beside: true}, want: deletedConfig{prefix: []string{"Docs"}, restore: 12}, beside: true},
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
			if got.deleted == nil || !slices.Equal(got.deleted.prefix, tt.want.prefix) || got.deleted.restore != tt.want.restore || got.beside != tt.beside || got.creds.signIn == nil {
				t.Errorf("got %+v with %+v, want %+v", got, got.deleted, tt.want)
			}
		})
	}
}
