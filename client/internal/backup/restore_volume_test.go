package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// fakeVolume is a Volume in memory, as far as a restore can tell.
type fakeVolume struct {
	t *testing.T

	mu     sync.Mutex
	nextID uint64
	// files holds each file and folder by its path in lower case.
	files   map[string]*fakeFile
	handles map[uint64]*fakeFile
	chunks  map[[32]byte][]byte
	uploads int
	// size is how large a file can be, if it isn't 0.
	size uint64
	// calls is the kinds of the calls made.
	calls []string
	// before, if set, is called before each call is made, and fails it if it
	// returns an error.
	before func(kind string) error
	// after, if set, replaces the result of a call that was applied.
	after func(kind string) error
	// hangs, if set, is whether a call goes on until its context ends, as
	// one does if the connection drops each time it's sent.
	hangs func(kind string) bool
}

type fakeFile struct {
	path      []string
	entry     *flarefsv1.Entry
	extents   []*flarefsv1.Extent
	content   string
	history   []string
	elsewhere bool
}

func newFakeVolume(t *testing.T) *fakeVolume {
	return &fakeVolume{t: t, nextID: 100, files: map[string]*fakeFile{}, handles: map[uint64]*fakeFile{}, chunks: map[[32]byte][]byte{}}
}

// put makes a file, or a folder if its path ends with a /.
func (v *fakeVolume) put(path, content string) *fakeFile {
	v.nextID++
	names := strings.Split(strings.TrimSuffix(path, "/"), "/")
	f := &fakeFile{path: names, content: content, entry: &flarefsv1.Entry{Id: v.nextID, Name: names[len(names)-1], Kind: flarefsv1.Kind_KIND_FILE, Generation: 1, Size: uint64(len(content))}}
	if strings.HasSuffix(path, "/") {
		f.entry.Kind = flarefsv1.Kind_KIND_FOLDER
	} else if content != "" {
		sum := sha256.Sum256([]byte(content))
		v.chunks[sum] = []byte(content)
		f.extents = []*flarefsv1.Extent{{Sha256: sum[:], Length: uint32(len(content))}} //nolint:gosec // short test content.
	}
	v.files[strings.ToLower(strings.Join(names, "/"))] = f
	return f
}

// held returns the content of each file by its path, with a folder's ending
// in a /.
func (v *fakeVolume) held() map[string]string {
	got := map[string]string{}
	for _, f := range v.files {
		name := strings.Join(f.path, "/")
		if f.entry.GetKind() == flarefsv1.Kind_KIND_FOLDER {
			name += "/"
		}
		got[name] = f.content
	}
	return got
}

func refusal(code flarefsv1.Code) error { return &session.RefusalError{Code: code} }

func (v *fakeVolume) find(path []string) (*fakeFile, error) {
	for i := 1; i < len(path); i++ {
		if f := v.files[strings.ToLower(strings.Join(path[:i], "/"))]; f == nil || f.entry.GetKind() != flarefsv1.Kind_KIND_FOLDER {
			return nil, refusal(flarefsv1.Code_CODE_PATH_NOT_FOUND)
		}
	}
	return v.files[strings.ToLower(strings.Join(path, "/"))], nil
}

func (v *fakeVolume) Call(ctx context.Context, msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	kind := session.CallKind(msg)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if v.hangs != nil && v.hangs(kind) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if v.before != nil {
		if err := v.before(kind); err != nil {
			return nil, err
		}
	}
	v.mu.Lock()
	v.calls = append(v.calls, kind)
	reply, err := v.call(msg)
	v.mu.Unlock()
	if err == nil && v.after != nil {
		if err := v.after(kind); err != nil {
			return nil, err
		}
	}
	return reply, err
}

func (v *fakeVolume) call(msg *flarefsv1.ClientMessage) (*flarefsv1.Reply, error) {
	switch c := msg.GetCall().(type) {
	case *flarefsv1.ClientMessage_Lookup:
		f, err := v.find(c.Lookup.GetPath())
		if err != nil {
			return nil, err
		}
		if f == nil {
			return nil, refusal(flarefsv1.Code_CODE_NOT_FOUND)
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Lookup{Lookup: &flarefsv1.LookupResult{Entry: f.copy()}}}, nil
	case *flarefsv1.ClientMessage_GetExtents:
		for _, f := range v.files {
			if f.entry.GetId() == c.GetExtents.GetId() {
				return &flarefsv1.Reply{Result: &flarefsv1.Reply_GetExtents{GetExtents: &flarefsv1.GetExtentsResult{Generation: f.entry.GetGeneration(), Extents: f.extents}}}, nil
			}
		}
		return nil, refusal(flarefsv1.Code_CODE_NOT_FOUND)
	case *flarefsv1.ClientMessage_MissingChunks:
		var missing [][]byte
		for _, h := range c.MissingChunks.GetHashes() {
			if _, ok := v.chunks[[32]byte(h)]; !ok {
				missing = append(missing, h)
			}
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_MissingChunks{MissingChunks: &flarefsv1.MissingChunksResult{Missing: missing}}}, nil
	case *flarefsv1.ClientMessage_Open:
		return v.open(c.Open)
	case *flarefsv1.ClientMessage_Commit:
		f, err := v.handle(c.Commit.GetHandle())
		if err != nil {
			return nil, err
		}
		return &flarefsv1.Reply{}, v.commit(f, c.Commit)
	case *flarefsv1.ClientMessage_SetDelete:
		f, err := v.handle(c.SetDelete.GetHandle())
		if err != nil {
			return nil, err
		}
		if f.entry.GetAttributes()&vfs.AttributeReadOnly != 0 {
			return nil, refusal(flarefsv1.Code_CODE_CANNOT_DELETE)
		}
		f.entry.DeletePending = true
		return &flarefsv1.Reply{}, nil
	case *flarefsv1.ClientMessage_SetInfo:
		for _, f := range v.files {
			if f.entry.GetId() == c.SetInfo.GetId() {
				f.entry.Attributes = c.SetInfo.GetAttributes()
				return &flarefsv1.Reply{}, nil
			}
		}
		return nil, refusal(flarefsv1.Code_CODE_NOT_FOUND)
	case *flarefsv1.ClientMessage_ReadDir:
		if c.ReadDir.GetFolder() != rootID {
			v.t.Errorf("the restore listed the folder %d", c.ReadDir.GetFolder())
		}
		var entries []*flarefsv1.Entry
		for _, f := range v.files {
			if len(f.path) == 1 {
				entries = append(entries, f.copy())
			}
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ReadDir{ReadDir: &flarefsv1.ReadDirResult{Entries: entries}}}, nil
	case *flarefsv1.ClientMessage_Release:
		f, err := v.handle(c.Release.GetHandle())
		if err != nil {
			return nil, err
		}
		delete(v.handles, c.Release.GetHandle())
		if f.entry.GetDeletePending() {
			delete(v.files, strings.ToLower(strings.Join(f.path, "/")))
		}
		return &flarefsv1.Reply{}, nil
	default:
		v.t.Errorf("the restore made a call of %T", c)
		return nil, refusal(flarefsv1.Code_CODE_UNIMPLEMENTED)
	}
}

func (f *fakeFile) copy() *flarefsv1.Entry {
	return &flarefsv1.Entry{Id: f.entry.GetId(), Name: f.entry.GetName(), Kind: f.entry.GetKind(), Size: f.entry.GetSize(), Generation: f.entry.GetGeneration(), Attributes: f.entry.GetAttributes()}
}

func (v *fakeVolume) handle(h uint64) (*fakeFile, error) {
	if f := v.handles[h]; f != nil {
		return f, nil
	}
	return nil, refusal(flarefsv1.Code_CODE_NO_HANDLE)
}

func (v *fakeVolume) open(o *flarefsv1.Open) (*flarefsv1.Reply, error) {
	f, err := v.find(o.GetPath())
	if err != nil {
		return nil, err
	}
	folder := o.GetWant() == flarefsv1.Want_WANT_FOLDER
	created := false
	switch {
	case f == nil && o.GetDisposition() == flarefsv1.Disposition_DISPOSITION_OPEN:
		return nil, refusal(flarefsv1.Code_CODE_NOT_FOUND)
	case f == nil:
		name := strings.Join(o.GetPath(), "/")
		if folder {
			name += "/"
		}
		f, created = v.put(name, ""), true
		f.entry.Attributes = o.GetAttributes()
		if !folder {
			f.entry.Attributes |= attributeArchive
		}
	case o.GetDisposition() == flarefsv1.Disposition_DISPOSITION_CREATE:
		return nil, refusal(flarefsv1.Code_CODE_EXISTS)
	case folder && f.entry.GetKind() != flarefsv1.Kind_KIND_FOLDER:
		return nil, refusal(flarefsv1.Code_CODE_NOT_A_FOLDER)
	case !folder && f.entry.GetKind() == flarefsv1.Kind_KIND_FOLDER:
		return nil, refusal(flarefsv1.Code_CODE_IS_A_FOLDER)
	case !folder && o.GetAccess().GetWrite() && f.entry.GetAttributes()&vfs.AttributeReadOnly != 0:
		return nil, refusal(flarefsv1.Code_CODE_ACCESS_DENIED)
	case f.elsewhere:
		return nil, refusal(flarefsv1.Code_CODE_SHARING_VIOLATION)
	}
	var h uint64
	if o.GetAccess().GetWrite() {
		v.nextID++
		h = v.nextID
		v.handles[h] = f
	}
	return &flarefsv1.Reply{Result: &flarefsv1.Reply_Open{Open: &flarefsv1.OpenResult{Entry: f.copy(), Created: created, Handle: h}}}, nil
}

func (v *fakeVolume) commit(f *fakeFile, c *flarefsv1.Commit) error {
	if c.GetBaseGeneration() != f.entry.GetGeneration() {
		return refusal(flarefsv1.Code_CODE_STALE_GENERATION)
	}
	if v.size > 0 && c.GetSize() > v.size {
		return refusal(flarefsv1.Code_CODE_NO_SPACE)
	}
	var b []byte
	for _, x := range c.GetExtents() {
		chunk, ok := v.chunks[[32]byte(x.GetSha256())]
		if !ok {
			return refusal(flarefsv1.Code_CODE_MISSING_CHUNK)
		}
		b = append(b, chunk...)
	}
	if uint64(len(b)) != c.GetSize() {
		v.t.Errorf("a Commit of %d bytes says it has %d", len(b), c.GetSize())
	}
	if f.content != "" {
		f.history = append(f.history, f.content)
	}
	f.content, f.extents = string(b), c.GetExtents()
	f.entry.Size = c.GetSize()
	f.entry.Attributes |= attributeArchive
	f.entry.Generation++
	f.entry.CreatedNs, f.entry.WrittenNs = c.GetCreatedNs(), c.GetWrittenNs()
	return nil
}

func (v *fakeVolume) Upload(_ context.Context, hash [32]byte, chunk []byte) error {
	if sha256.Sum256(chunk) != hash {
		v.t.Error("it uploaded a chunk that isn't what its hash says")
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.uploads++
	v.chunks[hash] = bytes.Clone(chunk)
	return nil
}

// toVolume restores what's at path to v, and returns what it did with each
// path, or why it skipped it, as well as what RestoreToVolume does.
func (f *sealedFixture) toVolume(s *Snapshot, v *fakeVolume, cfg VolumeRestoreConfig, path ...string) (Restored, map[string]string, error) {
	f.t.Helper()
	at, found := s.Find(path)
	if !found {
		f.t.Fatalf("there's no %q", path)
	}
	did := map[string]string{}
	cfg.Calls, cfg.Uploads, cfg.Logger = v, v, f.cfg.Logger
	cfg.Concurrency = max(cfg.Concurrency, 1)
	cfg.Each = func(path []string, _ Entry, a Action, err error) {
		did[strings.Join(path, "/")] = [...]string{"created", "replaced", "unchanged"}[a]
		if err != nil {
			did[strings.Join(path, "/")] = err.Error()
		}
	}
	done, err := s.RestoreToVolume(f.t.Context(), at, cfg)
	if len(v.handles) != 0 {
		f.t.Errorf("it left %d files open", len(v.handles))
	}
	return done, did, err
}

// volumeFixture is a Backup of a changed file, a deleted one and one that's
// as it was, and the Volume it's of.
func volumeFixture(t *testing.T) (*sealedFixture, *Snapshot, *fakeVolume) {
	f := newSealedFixture(t)
	f.folder(2, rootID, "Docs")
	f.folder(3, 2, "Gone")
	f.file(4, 2, 1, "changed.txt", true, "was ", "this")
	f.file(5, 3, 1, "deleted.txt", false, "back ", "again")
	f.file(6, 2, 1, "same.txt", false, "the same")
	f.file(7, 3, 1, "empty", false)
	f.mustRun()
	v := newFakeVolume(t)
	v.put("docs/", "")
	v.put("docs/changed.txt", "is that")
	v.put("docs/same.txt", "the same")
	v.put("docs/new.txt", "made since")
	return f, f.open(""), v
}

func TestRestoreToVolume(t *testing.T) {
	f, s, v := volumeFixture(t)
	wantDid := map[string]string{
		"Docs": "unchanged", "Docs/changed.txt": "replaced", "Docs/same.txt": "unchanged",
		"Docs/Gone": "created", "Docs/Gone/deleted.txt": "created", "Docs/Gone/empty": "created",
	}
	want := Restored{Files: 3, Folders: 1, Bytes: 18, Replaced: 1, Unchanged: 1, Uploaded: 4, UploadedBytes: 18}
	before := v.held()
	done, did, err := f.toVolume(s, v, VolumeRestoreConfig{DryRun: true}, "Docs")
	if err != nil || done != want || !maps.Equal(did, wantDid) {
		t.Errorf("the dry run: %+v, %v, %v", done, did, err)
	}
	if !maps.Equal(v.held(), before) || v.uploads != 0 || slices.Contains(v.calls, "commit") {
		t.Errorf("the dry run changed it to %q, with %d uploads", v.held(), v.uploads)
	}
	done, did, err = f.toVolume(s, v, VolumeRestoreConfig{}, "Docs")
	if err != nil || done != want || !maps.Equal(did, wantDid) || v.uploads != 4 {
		t.Errorf("the restore: %+v, %v, %v, with %d uploads", done, did, err, v.uploads)
	}
	if got, want := v.held(), map[string]string{
		"docs/": "", "docs/changed.txt": "was this", "docs/same.txt": "the same", "docs/new.txt": "made since",
		"Docs/Gone/": "", "Docs/Gone/deleted.txt": "back again", "Docs/Gone/empty": "",
	}; !maps.Equal(got, want) {
		t.Errorf("there is %q, want %q", got, want)
	}
	changed := v.files["docs/changed.txt"]
	if !slices.Equal(changed.history, []string{"is that"}) || changed.entry.GetWrittenNs() != 2000 || changed.entry.GetCreatedNs() != 1000 {
		t.Errorf("the changed file has the history %q and the times %d and %d", changed.history, changed.entry.GetCreatedNs(), changed.entry.GetWrittenNs())
	}
	// Again, there's nothing to do.
	if done, _, err := f.toVolume(s, v, VolumeRestoreConfig{IntoExisting: true}); err != nil || done != (Restored{Unchanged: 4}) || v.uploads != 4 {
		t.Errorf("a second restore: %+v, %v", done, err)
	}
}

// TestRestoreWholeVolume checks that / is restored only into an empty Volume,
// unless it's told otherwise.
func TestRestoreWholeVolume(t *testing.T) {
	f, s, v := volumeFixture(t)
	before := v.held()
	for _, dry := range []bool{true, false} {
		if done, did, err := f.toVolume(s, v, VolumeRestoreConfig{DryRun: dry}); !errors.Is(err, ErrNotEmpty) || done != (Restored{}) || len(did) != 0 {
			t.Errorf("dry %v, into a Volume with files: %+v, %v, %v", dry, done, did, err)
		}
	}
	if !maps.Equal(v.held(), before) || v.uploads != 0 {
		t.Errorf("being refused changed it to %q, with %d uploads", v.held(), v.uploads)
	}
	if done, _, err := f.toVolume(s, v, VolumeRestoreConfig{IntoExisting: true}); err != nil || done.Replaced != 1 || done.Files != 3 {
		t.Errorf("into an existing Volume: %+v, %v", done, err)
	}

	empty := newFakeVolume(t)
	if done, _, err := f.toVolume(s, empty, VolumeRestoreConfig{}); err != nil || done.Files != 4 || done.Folders != 2 {
		t.Errorf("into an empty Volume: %+v, %v", done, err)
	}
	if got, want := empty.held(), map[string]string{
		"Docs/": "", "Docs/changed.txt": "was this", "Docs/same.txt": "the same",
		"Docs/Gone/": "", "Docs/Gone/deleted.txt": "back again", "Docs/Gone/empty": "",
	}; !maps.Equal(got, want) {
		t.Errorf("there is %q, want %q", got, want)
	}

	refused := newFakeVolume(t)
	refused.before = func(string) error { return session.ErrConnectionLost }
	if _, _, err := f.toVolume(s, refused, VolumeRestoreConfig{}); !errors.Is(err, session.ErrConnectionLost) {
		t.Errorf("without knowing whether it's empty: %v", err)
	}
}

// TestRestoreToVolumeAttributes checks that what the restore makes gets the
// attributes it had, and what was there keeps those it has.
func TestRestoreToVolumeAttributes(t *testing.T) {
	const readOnly, hidden, archive = vfs.AttributeReadOnly, 0x2, attributeArchive
	fixture := func(t *testing.T) (*sealedFixture, *Snapshot, *fakeVolume) {
		f := newSealedFixture(t)
		for _, e := range []*flarefsv1.ExportedEntry{
			{Id: 2, Name: "Folder", Kind: flarefsv1.Kind_KIND_FOLDER, Attributes: hidden | readOnly},
			{Id: 3, Name: "both", Kind: flarefsv1.Kind_KIND_FILE, Attributes: hidden | readOnly | archive},
			{Id: 4, Name: "hidden", Kind: flarefsv1.Kind_KIND_FILE, Attributes: hidden},
			{Id: 6, Name: "there", Kind: flarefsv1.Kind_KIND_FILE, Attributes: readOnly},
		} {
			e.Parent = rootID
			f.entry(e)
		}
		// As the fixture makes it, with archive.
		f.file(5, rootID, 1, "plain", false, "plain")
		f.mustRun()
		return f, f.open(""), newFakeVolume(t)
	}
	got := func(v *fakeVolume) map[string]uint32 {
		m := map[string]uint32{}
		for name, f := range v.files {
			m[name] = f.entry.GetAttributes()
		}
		return m
	}
	all := map[string]uint32{"folder": hidden | readOnly, "both": hidden | readOnly | archive, "hidden": hidden, "plain": archive, "there": readOnly}

	t.Run("made and replaced", func(t *testing.T) {
		f, s, v := fixture(t)
		v.put("there", "since").entry.Attributes = hidden
		if _, did, err := f.toVolume(s, v, VolumeRestoreConfig{IntoExisting: true}); err != nil || did["there"] != "replaced" {
			t.Fatalf("%v, %v", did, err)
		}
		want := maps.Clone(all)
		want["there"] = hidden | archive
		if got := got(v); !maps.Equal(got, want) {
			t.Errorf("the attributes are %v, want %v", got, want)
		}
	})
	// A read-only file can't be deleted or opened again, so these show that
	// it isn't made one too soon.
	t.Run("the Commit is refused", func(t *testing.T) {
		f, s, v := fixture(t)
		v.before = func(kind string) error {
			if kind == "commit" {
				return refusal(flarefsv1.Code_CODE_NO_SPACE)
			}
			return nil
		}
		if _, _, err := f.toVolume(s, v, VolumeRestoreConfig{}, "both"); !errors.Is(err, errVolumeFull) || len(v.files) != 0 {
			t.Errorf("it left %q, %v", v.held(), err)
		}
	})
	t.Run("the connection drops", func(t *testing.T) {
		f, s, v := fixture(t)
		dropped := map[string]bool{}
		v.before = func(kind string) error {
			if (kind == "commit" || kind == "set_info") && !dropped[kind] {
				dropped[kind] = true
				if kind == "commit" {
					clear(v.handles)
					return refusal(flarefsv1.Code_CODE_NO_HANDLE)
				}
				return session.ErrConnectionLost
			}
			return nil
		}
		if _, _, err := f.toVolume(s, v, VolumeRestoreConfig{}); err != nil || len(dropped) != 2 {
			t.Fatalf("%v, after dropping %v", err, dropped)
		}
		if got := got(v); !maps.Equal(got, all) {
			t.Errorf("the attributes are %v, want %v", got, all)
		}
	})
	t.Run("the reply is lost", func(t *testing.T) {
		// What's made of the file before the restore can look at it again.
		for name, since := range map[string]uint32{"nothing": hidden | readOnly | archive, "another change": archive} {
			f, s, v := fixture(t)
			calls := 0
			v.after = func(kind string) error {
				if kind != "set_info" {
					return nil
				}
				calls++
				v.files["both"].entry.Attributes = since
				return session.ErrConnectionLost
			}
			if _, _, err := f.toVolume(s, v, VolumeRestoreConfig{}, "both"); err != nil || calls != 1 || got(v)["both"] != since {
				t.Errorf("%s: %v, after %d calls it has %#x, want %#x", name, err, calls, got(v)["both"], since)
			}
		}
	})
	// A file has its content by then, so a rerun wouldn't set them.
	t.Run("stopped as the connection drops", func(t *testing.T) {
		for drops, want := range map[int]uint32{1: all["both"], publishTries: hidden | archive} {
			f, s, v := fixture(t)
			at, _ := s.Find([]string{"both"})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			v.before = func(kind string) error {
				if kind != "set_info" {
					return nil
				}
				cancel()
				if calls++; calls <= drops {
					return session.ErrConnectionLost
				}
				return nil
			}
			_, err := s.RestoreToVolume(ctx, at, VolumeRestoreConfig{Concurrency: 1, Calls: v, Uploads: v, Logger: f.cfg.Logger})
			if calls != min(drops+1, publishTries) || (err != nil) != (drops == publishTries) || got(v)["both"] != want {
				t.Errorf("after %d drops: %v, after %d calls it has %#x, want %#x", drops, err, calls, got(v)["both"], want)
			}
		}
	})
	t.Run("it can't be made read-only", func(t *testing.T) {
		f, s, v := fixture(t)
		v.before = func(kind string) error {
			if kind == "set_info" {
				return refusal(flarefsv1.Code_CODE_NOT_FOUND)
			}
			return nil
		}
		if done, did, err := f.toVolume(s, v, VolumeRestoreConfig{}); !errors.Is(err, ErrSkipped) || done.Skipped != 3 || !strings.Contains(did["both"], "attributes") {
			t.Errorf("%+v, %q, %v", done, did, err)
		}
	})
}

func TestRestoreToVolumeMakesTheFoldersAbove(t *testing.T) {
	f, s, _ := volumeFixture(t)
	for _, path := range [][]string{{"Docs", "Gone", "deleted.txt"}, {"Docs", "Gone"}} {
		v := newFakeVolume(t)
		if _, _, err := f.toVolume(s, v, VolumeRestoreConfig{}, path...); err != nil {
			t.Error(err)
		}
		if got := v.held(); got["Docs/Gone/deleted.txt"] != "back again" {
			t.Errorf("restoring %q gave %q", path, got)
		}
		v = newFakeVolume(t)
		v.put("docs", "a file")
		for _, dry := range []bool{true, false} {
			done, did, err := f.toVolume(s, v, VolumeRestoreConfig{DryRun: dry}, path...)
			if !errors.Is(err, ErrSkipped) || done.Files != 0 || !strings.Contains(did[strings.Join(path, "/")], errFileAbove.Error()) {
				t.Errorf("dry %v, under a file: %+v, %q, %v", dry, done, did, err)
			}
		}
	}
}

func TestRestoreToVolumeBeside(t *testing.T) {
	f, s, v := volumeFixture(t)
	file := "Docs/changed (restored " + s.ID + ").txt"
	for _, dry := range []bool{true, false} {
		done, did, err := f.toVolume(s, v, VolumeRestoreConfig{Beside: true, DryRun: dry}, "Docs", "changed.txt")
		if err != nil || done.Files != 1 || done.Replaced != 0 || did[file] != "created" {
			t.Errorf("dry %v: %+v, %v, %v", dry, done, did, err)
		}
	}
	if got := v.held(); got["docs/changed.txt"] != "is that" || got[file] != "was this" {
		t.Errorf("there is %q", got)
	}
	// Twice would be onto the first one.
	for _, dry := range []bool{true, false} {
		if done, did, err := f.toVolume(s, v, VolumeRestoreConfig{Beside: true, DryRun: dry}, "Docs", "changed.txt"); !errors.Is(err, ErrSkipped) || done.Files != 0 || did[file] != errTaken.Error() {
			t.Errorf("dry %v, again: %+v, %v, %v", dry, done, did, err)
		}
	}
	folder := "Docs (restored " + s.ID + ")"
	if _, _, err := f.toVolume(s, v, VolumeRestoreConfig{Beside: true}, "Docs"); err != nil {
		t.Fatal(err)
	}
	if got := v.held(); got[folder+"/Gone/deleted.txt"] != "back again" || got[folder+"/same.txt"] != "the same" || got["docs/changed.txt"] != "is that" {
		t.Errorf("there is %q", got)
	}
	for _, dry := range []bool{true, false} {
		if done, did, err := f.toVolume(s, v, VolumeRestoreConfig{Beside: true, DryRun: dry}, "Docs"); !errors.Is(err, ErrSkipped) || done.Skipped != 6 || did[folder] != errTaken.Error() {
			t.Errorf("dry %v, the folder again: %+v, %v, %v", dry, done, did, err)
		}
	}
	if _, _, err := f.toVolume(s, v, VolumeRestoreConfig{Beside: true}); err == nil || errors.Is(err, ErrSkipped) {
		t.Errorf("the whole Volume: %v", err)
	}
}

func TestBesideName(t *testing.T) {
	s := &Snapshot{SnapshotInfo: SnapshotInfo{ID: "20270102T030405Z"}}
	const tag = " (restored 20270102T030405Z)"
	for _, tt := range []struct {
		name   string
		folder bool
		want   string
	}{
		{"a.tar.gz", false, "a.tar" + tag + ".gz"},
		{"v1.2", true, "v1.2" + tag},
		{".profile", false, ".profile" + tag},
		{strings.Repeat("😀", 127), false, strings.Repeat("😀", 113) + tag},
		{"a." + strings.Repeat("x", 250), false, "a." + strings.Repeat("x", 225) + tag},
	} {
		got := s.BesideName(Entry{Name: tt.name, Folder: tt.folder})
		if got != tt.want || utf16Len(got) > maxName {
			t.Errorf("%q gave %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestRestoreToVolumeSkips(t *testing.T) {
	for _, tt := range []struct {
		name string
		make func(f *sealedFixture, v *fakeVolume)
		path string
		want string
		// onlyReal is whether a dry run can't tell.
		onlyReal bool
	}{
		{name: "open elsewhere", path: "Docs/changed.txt", want: "open elsewhere", make: func(_ *sealedFixture, v *fakeVolume) { v.files["docs/changed.txt"].elsewhere = true }},
		{name: "a folder now", path: "Docs/changed.txt", want: errFolderNow.Error(), make: func(_ *sealedFixture, v *fakeVolume) { v.put("docs/changed.txt/", "") }},
		{name: "a file now", path: "Docs/Gone", want: errFileNow.Error(), make: func(_ *sealedFixture, v *fakeVolume) { v.put("docs/gone", "a file") }},
		{name: "a missing chunk", path: "Docs/Gone/deleted.txt", want: "lacks one of its chunks", make: func(f *sealedFixture, _ *fakeVolume) { f.damageChunk("again", nil) }},
		{name: "a damaged chunk", path: "Docs/Gone/deleted.txt", want: "opening the chunk", onlyReal: true, make: func(f *sealedFixture, _ *fakeVolume) {
			f.damageChunk("again", make([]byte, len("again")+sealOverhead))
		}},
		{name: "changed meanwhile", path: "Docs/changed.txt", want: errChanged.Error(), onlyReal: true, make: func(_ *sealedFixture, v *fakeVolume) {
			v.before = func(kind string) error {
				if kind == "missing_chunks" {
					v.files["docs/changed.txt"].entry.Generation++
				}
				return nil
			}
		}},
		{name: "made meanwhile", path: "Docs/Gone/deleted.txt", want: errTaken.Error(), onlyReal: true, make: func(_ *sealedFixture, v *fakeVolume) {
			v.before = func(kind string) error {
				if kind == "missing_chunks" && v.files["docs/gone"] != nil {
					v.put("docs/gone/deleted.txt", "another's")
				}
				return nil
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, s, v := volumeFixture(t)
			tt.make(f, v)
			for _, dry := range []bool{true, false} {
				if dry && tt.onlyReal {
					continue
				}
				done, did, err := f.toVolume(s, v, VolumeRestoreConfig{DryRun: dry}, "Docs")
				if !errors.Is(err, ErrSkipped) || !strings.Contains(did[tt.path], tt.want) || done.Unchanged != 1 {
					t.Errorf("dry %v: %+v, %q, %v", dry, done, did, err)
				}
			}
			if _, there := v.held()["Docs/Gone/deleted.txt"]; there && strings.Contains(tt.name, "chunk") {
				t.Errorf("it made the file: %q", v.held())
			}
		})
	}
}

// TestRestoreToVolumeNeedsOnlyWhatTheVolumeLacks checks that a chunk missing
// from the Backup doesn't matter if the Volume has it.
func TestRestoreToVolumeNeedsOnlyWhatTheVolumeLacks(t *testing.T) {
	f, s, v := volumeFixture(t)
	f.damageChunk("again", nil)
	v.chunks[sha256.Sum256([]byte("again"))] = []byte("again")
	if done, did, err := f.toVolume(s, v, VolumeRestoreConfig{}, "Docs", "Gone"); err != nil || done.Uploaded != 1 {
		t.Errorf("%+v, %v, %v", done, did, err)
	}
}

func TestRestoreToVolumeStopsWhenTheVolumeIsFull(t *testing.T) {
	f, s, v := volumeFixture(t)
	v.size = 9
	done, _, err := f.toVolume(s, v, VolumeRestoreConfig{}, "Docs", "Gone")
	if !errors.Is(err, errVolumeFull) || errors.Is(err, ErrSkipped) || done.Files != 0 {
		t.Errorf("%+v, %v", done, err)
	}
	if got := v.held(); len(got) != 5 {
		t.Errorf("it left the empty file: %q", got)
	}
}

// TestRestoreToVolumeRetriesAfterALostConnection drops the connection, or
// leaves a call without a reply, before or after the server applied it. The
// Session is resumed with its Handles, or it isn't and they've gone.
func TestRestoreToVolumeRetriesAfterALostConnection(t *testing.T) {
	for _, kind := range []string{"open", "commit"} {
		for _, applied := range []bool{false, true} {
			for _, resumed := range []bool{false, true} {
				for _, lostAs := range []error{session.ErrConnectionLost, session.ErrNoReply} {
					for _, path := range []string{"Docs/changed.txt", "Docs/Gone/deleted.txt", "Docs/Gone/empty"} {
						t.Run(fmt.Sprintf("%s, applied %v, resumed %v, %v, %s", kind, applied, resumed, lostAs, path), func(t *testing.T) {
							f, s, v := volumeFixture(t)
							v.put("docs/gone/", "")
							// Without uploads, as a probe's Open isn't what's tested.
							for _, c := range []string{"was ", "this"} {
								v.chunks[sha256.Sum256([]byte(c))] = []byte(c)
							}
							lost := false
							drop := func(k string) error {
								if k != kind || lost {
									return nil
								}
								lost = true
								// A Handle whose Open got no reply isn't in the resume.
								if kind == "open" || !resumed {
									clear(v.handles)
								}
								return lostAs
							}
							if applied {
								v.after = drop
							} else {
								v.before = drop
							}
							done, did, err := f.toVolume(s, v, VolumeRestoreConfig{}, strings.Split(path, "/")...)
							file := v.files[strings.ToLower(path)]
							if kind == "open" && applied && path != "Docs/changed.txt" {
								// Whose file it is can't be known.
								if !errors.Is(err, ErrSkipped) || did[path] != errMaybeMade.Error() || file.entry.GetGeneration() != 1 {
									t.Errorf("%+v, %v, %v, at Generation %d", done, did, err, file.entry.GetGeneration())
								}
								return
							}
							if err != nil || done.Files != 1 || !lost {
								t.Errorf("%+v, %v, %v", done, did, err)
							}
							want := map[string]string{"Docs/changed.txt": "was this", "Docs/Gone/deleted.txt": "back again"}[path]
							if file.content != want || file.entry.GetGeneration() != 2 {
								t.Errorf("the file has %q, at Generation %d", file.content, file.entry.GetGeneration())
							}
						})
					}
				}
			}
		}
	}
}

// TestRestoreToVolumeLosesEveryReply checks that the last try's outcome is
// looked at too, and that a file it made and couldn't fill is removed.
func TestRestoreToVolumeLosesEveryReply(t *testing.T) {
	f, s, v := volumeFixture(t)
	v.put("docs/gone/", "")
	tries := 0
	v.before = func(kind string) error {
		if kind != "commit" {
			return nil
		}
		if tries++; tries < publishTries {
			return session.ErrConnectionLost
		}
		return nil
	}
	v.after = func(kind string) error {
		if kind == "commit" {
			return session.ErrConnectionLost
		}
		return nil
	}
	if done, _, err := f.toVolume(s, v, VolumeRestoreConfig{}, "Docs", "Gone", "deleted.txt"); err != nil || done.Files != 1 || tries != publishTries {
		t.Errorf("landing on the last try: %+v, %v, after %d tries", done, err, tries)
	}

	f, s, v = volumeFixture(t)
	v.put("docs/gone/", "")
	v.before = func(kind string) error {
		if kind == "commit" {
			return session.ErrConnectionLost
		}
		return nil
	}
	if done, _, err := f.toVolume(s, v, VolumeRestoreConfig{}, "Docs", "Gone", "deleted.txt"); !errors.Is(err, session.ErrConnectionLost) || done.Files != 0 {
		t.Errorf("never landing: %+v, %v", done, err)
	}
	if v.files["docs/gone/deleted.txt"] != nil {
		t.Error("it left the empty file")
	}
}

// TestRestoreToVolumeUnknownOutcome loses a Commit's reply, and then can't
// tell whether it landed.
func TestRestoreToVolumeUnknownOutcome(t *testing.T) {
	const unknown = "it isn't known whether"
	for _, tt := range []struct {
		name string
		// then is called at each call after the Commit.
		then func(v *fakeVolume, kind string) error
		// hangs is the kind of call that never ends.
		hangs   string
		skipped bool
	}{
		{name: "the lookup fails", then: func(_ *fakeVolume, kind string) error {
			if kind == "lookup" {
				return session.ErrDisconnected
			}
			return nil
		}},
		{name: "reading its extents fails", then: func(_ *fakeVolume, kind string) error {
			if kind == "get_extents" {
				return session.ErrDisconnected
			}
			return nil
		}},
		{name: "the file goes as its extents are read", skipped: true, then: func(_ *fakeVolume, kind string) error {
			if kind == "get_extents" {
				return refusal(flarefsv1.Code_CODE_NOT_FOUND)
			}
			return nil
		}},
		{name: "someone changes it since", skipped: true, then: func(v *fakeVolume, kind string) error {
			if kind == "lookup" {
				v.put("docs/changed.txt", "theirs")
			}
			return nil
		}},
		{name: "the lookup never ends", hangs: "lookup"},
		{name: "reading its extents never ends", hangs: "get_extents"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, s, v := volumeFixture(t)
			committed := false
			v.after = func(kind string) error {
				if kind != "commit" {
					return nil
				}
				committed = true
				return session.ErrConnectionLost
			}
			v.before = func(kind string) error {
				if !committed || tt.then == nil {
					return nil
				}
				return tt.then(v, kind)
			}
			v.hangs = func(kind string) bool { return committed && kind == tt.hangs }
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				done, did, err := f.toVolume(s, v, VolumeRestoreConfig{}, "Docs", "changed.txt")
				said := did["Docs/changed.txt"]
				if !tt.skipped && err != nil {
					said = err.Error()
				}
				if err == nil || errors.Is(err, ErrSkipped) != tt.skipped || done.Files != 0 || !strings.Contains(said, unknown) {
					t.Errorf("%+v, %v, %v", done, did, err)
				}
				if took := time.Since(start); (tt.hangs != "") != (took >= settleTimeout) || took > 2*settleTimeout {
					t.Errorf("it took %v", took)
				}
				if len(v.handles) != 0 {
					t.Errorf("it left %d files open", len(v.handles))
				}
			})
		})
	}
}

// TestRestoreToVolumeFullAfterALostConnection has the Volume refuse a
// second try's Commit, for a file the first one made.
func TestRestoreToVolumeFullAfterALostConnection(t *testing.T) {
	f, s, v := volumeFixture(t)
	v.put("docs/gone/", "")
	lost := false
	v.before = func(kind string) error {
		if kind == "commit" && !lost {
			lost, v.size = true, 1
			clear(v.handles)
			return session.ErrConnectionLost
		}
		return nil
	}
	if _, _, err := f.toVolume(s, v, VolumeRestoreConfig{}, "Docs", "Gone", "deleted.txt"); !errors.Is(err, errVolumeFull) {
		t.Errorf("err = %v", err)
	}
	if v.files["docs/gone/deleted.txt"] != nil {
		t.Error("it left the empty file")
	}
}

// stallingUploads stores the first chunk, then waits to be stopped.
type stallingUploads struct {
	*fakeVolume

	stop context.CancelFunc
}

func (u *stallingUploads) Upload(ctx context.Context, hash [32]byte, chunk []byte) error {
	if bytes.HasPrefix(chunk, []byte("was")) {
		return u.fakeVolume.Upload(ctx, hash, chunk)
	}
	u.stop()
	<-ctx.Done()
	return ctx.Err()
}

// TestRestoreToVolumeStopsDuringARepair stops it as it uploads a chunk again
// for a Commit, and checks that it counts the one that was stored.
func TestRestoreToVolumeStopsDuringARepair(t *testing.T) {
	f, s, v := volumeFixture(t)
	for _, c := range []string{"was ", "this"} {
		v.chunks[sha256.Sum256([]byte(c))] = []byte(c)
	}
	v.before = func(kind string) error {
		if kind == "commit" {
			for _, c := range []string{"was ", "this"} {
				delete(v.chunks, sha256.Sum256([]byte(c)))
			}
		}
		return nil
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	at, _ := s.Find([]string{"Docs", "changed.txt"})
	done, err := s.RestoreToVolume(ctx, at, VolumeRestoreConfig{Concurrency: 1, Calls: v, Uploads: &stallingUploads{v, stop}, Logger: f.cfg.Logger})
	if !errors.Is(err, context.Canceled) || done.Uploaded != 1 || done.UploadedBytes != 4 || len(v.handles) != 0 {
		t.Errorf("%+v, %v, with %d files open", done, err, len(v.handles))
	}
}

func TestRestoreToVolumeRefusesLongNames(t *testing.T) {
	f, s, v := volumeFixture(t)
	s.ID = strings.Repeat("x", 250)
	if _, _, err := f.toVolume(s, v, VolumeRestoreConfig{Beside: true}, "Docs", "changed.txt"); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("err = %v", err)
	}
	r := &volumeRestore{cfg: VolumeRestoreConfig{DryRun: true}}
	if _, err := r.one(t.Context(), slices.Repeat([]string{strings.Repeat("x", 255)}, 128), Entry{Folder: true}); !errors.Is(err, errBadPath) {
		t.Errorf("a path that's too long: %v", err)
	}
}

// TestRestoreToVolumeUploadsAChunkLostMeanwhile has garbage collection take
// a chunk between the question and the Commit.
func TestRestoreToVolumeUploadsAChunkLostMeanwhile(t *testing.T) {
	f, s, v := volumeFixture(t)
	gone := false
	v.before = func(kind string) error {
		if kind == "commit" && !gone {
			gone = true
			delete(v.chunks, sha256.Sum256([]byte("was ")))
		}
		return nil
	}
	if done, did, err := f.toVolume(s, v, VolumeRestoreConfig{}, "Docs", "changed.txt"); err != nil || done.Uploaded != 3 || v.files["docs/changed.txt"].content != "was this" {
		t.Errorf("%+v, %v, %v", done, did, err)
	}
}

func TestRestoreToVolumeStopsOnOtherErrors(t *testing.T) {
	f, s, v := volumeFixture(t)
	v.before = func(kind string) error {
		if kind == "missing_chunks" {
			return session.ErrDisconnected
		}
		return nil
	}
	if _, _, err := f.toVolume(s, v, VolumeRestoreConfig{}, "Docs"); !errors.Is(err, session.ErrDisconnected) || errors.Is(err, ErrSkipped) {
		t.Errorf("err = %v", err)
	}
}

// slowUploads takes a while for each upload, and counts those in progress.
type slowUploads struct {
	*fakeVolume

	mu        sync.Mutex
	now, most int
}

func (u *slowUploads) add(n int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.now += n
	u.most = max(u.most, u.now)
}

func (u *slowUploads) Upload(ctx context.Context, hash [32]byte, chunk []byte) error {
	u.add(1)
	defer u.add(-1)
	time.Sleep(time.Second)
	return u.fakeVolume.Upload(ctx, hash, chunk)
}

// manyFiles is a Backup of three folders of ten files, each file with a chunk
// of its own, two that only its folder's have, and one that they all have.
func manyFiles(t *testing.T) (*sealedFixture, *Snapshot) {
	f := newSealedFixture(t)
	id := uint64(2)
	for d := range 3 {
		folder := id
		f.folder(folder, rootID, fmt.Sprintf("folder %d", d))
		id++
		for i := range 10 {
			f.file(id, folder, 1, fmt.Sprintf("file %d", i), false, fmt.Sprintf("%d %d.", d, i), fmt.Sprintf("folder %d.", d), fmt.Sprintf("also %d.", d), "all.")
			id++
		}
	}
	f.mustRun()
	return f, f.open("")
}

// restoreMany restores all of s to v, up to atOnce files at a time, and
// returns the paths in the order it told of them.
func (f *sealedFixture) restoreMany(s *Snapshot, v *fakeVolume, uploads data.Uploader, atOnce int) (Restored, []string, error) {
	at, _ := s.Find(nil)
	var told []string
	done, err := s.RestoreToVolume(f.t.Context(), at, VolumeRestoreConfig{
		Calls: v, Uploads: uploads, Concurrency: atOnce, IntoExisting: true, Logger: f.cfg.Logger,
		Each: func(path []string, _ Entry, _ Action, err error) {
			name := strings.Join(path, "/")
			if err != nil {
				name += ": " + err.Error()
			}
			told = append(told, name)
		},
	})
	if len(v.handles) != 0 {
		f.t.Errorf("it left %d files open", len(v.handles))
	}
	return done, told, err
}

// TestRestoreToVolumeSeveralAtOnce checks that restoring several files at once
// does just what one at a time does, sooner, and within its limits.
func TestRestoreToVolumeSeveralAtOnce(t *testing.T) {
	f, s := manyFiles(t)
	type result struct {
		done Restored
		told []string
		held map[string]string
		took time.Duration
	}
	restore := func(atOnce int) (got result) {
		synctest.Test(t, func(t *testing.T) {
			v := newFakeVolume(t)
			v.before = func(string) error {
				time.Sleep(100 * time.Millisecond)
				return nil
			}
			open := 0
			v.after = func(string) error {
				v.mu.Lock()
				defer v.mu.Unlock()
				open = max(open, len(v.handles))
				return nil
			}
			u := &slowUploads{fakeVolume: v}
			start := time.Now()
			var err error
			if got.done, got.told, err = f.restoreMany(s, v, u, atOnce); err != nil {
				t.Fatal(err)
			}
			got.held, got.took = v.held(), time.Since(start)
			if u.most != atOnce {
				t.Errorf("%d at once: it made %d uploads at once", atOnce, u.most)
			}
			if open > atOnce || atOnce > 1 && open < 2 {
				t.Errorf("%d at once: it had %d files open at once", atOnce, open)
			}
			// Each chunk once, however many files that lack it are restored
			// at the same time.
			if v.uploads != 37 {
				t.Errorf("%d at once: it made %d uploads, want 37", atOnce, v.uploads)
			}
		})
		return got
	}
	one, several := restore(1), restore(8)
	if one.done.Files != 30 || one.done.Folders != 3 || one.done.Uploaded != 37 || len(one.held) != 33 {
		t.Errorf("one at a time: %+v", one.done)
	}
	if several.done != one.done || !slices.Equal(several.told, one.told) || !maps.Equal(several.held, one.held) {
		t.Errorf("several at once: %+v, %q, %q\nwant %+v, %q, %q", several.done, several.told, several.held, one.done, one.told, one.held)
	}
	if several.took > one.took/4 {
		t.Errorf("several at once took %v, and one at a time %v", several.took, one.took)
	}
}

// TestRestoreToVolumeSkipsSeveralAtOnce checks that skipping a file, or a
// folder and what's in it, doesn't stop the others.
func TestRestoreToVolumeSkipsSeveralAtOnce(t *testing.T) {
	f, s := manyFiles(t)
	v := newFakeVolume(t)
	v.put("folder 0/", "")
	v.put("folder 0/file 3/", "")
	v.put("folder 0/file 5", "open").elsewhere = true
	v.put("folder 1", "a file")
	done, told, err := f.restoreMany(s, v, v, 8)
	if !errors.Is(err, ErrSkipped) || done.Files != 18 || done.Folders != 1 || done.Skipped != 13 || len(told) != 33 {
		t.Errorf("%+v, %v, %q", done, err, told)
	}
	got := v.held()
	if got["folder 0/file 9"] != "0 9.folder 0.also 0.all." || got["folder 0/file 5"] != "open" || got["folder 1"] != "a file" || got["folder 2/file 0"] != "2 0.folder 2.also 2.all." {
		t.Errorf("there is %q", got)
	}
}

// TestRestoreToVolumeStopsSeveralAtOnce has one Commit refused for good while
// other files are on the way. It stops them all, says why, and leaves none of
// them empty.
func TestRestoreToVolumeStopsSeveralAtOnce(t *testing.T) {
	f, s := manyFiles(t)
	synctest.Test(t, func(t *testing.T) {
		v := newFakeVolume(t)
		var commits atomic.Int32
		v.before = func(kind string) error {
			time.Sleep(100 * time.Millisecond)
			if kind == "commit" && commits.Add(1) == 4 {
				return refusal(flarefsv1.Code_CODE_NO_SPACE)
			}
			return nil
		}
		done, told, err := f.restoreMany(s, v, &slowUploads{fakeVolume: v}, 8)
		if !errors.Is(err, errVolumeFull) || errors.Is(err, context.Canceled) || errors.Is(err, ErrSkipped) {
			t.Errorf("err = %v", err)
		}
		files := 0
		for name, content := range v.held() {
			if strings.HasSuffix(name, "/") {
				continue
			}
			files++
			if content == "" {
				t.Errorf("it left %s empty", name)
			}
		}
		if files < 3 || files > 12 || done.Files != files || len(told) != done.Files+done.Folders {
			t.Errorf("%+v, with %d files there, and it told of %q", done, files, told)
		}
	})
}

// TestRestoreToVolumeUploadsASharedChunkLostMeanwhile loses a chunk that the
// files being restored have all uploaded, or waited for, before their Commits.
func TestRestoreToVolumeUploadsASharedChunkLostMeanwhile(t *testing.T) {
	f, s := manyFiles(t)
	synctest.Test(t, func(t *testing.T) {
		v := newFakeVolume(t)
		var lost sync.Once
		v.before = func(kind string) error {
			time.Sleep(100 * time.Millisecond)
			if kind == "commit" {
				lost.Do(func() {
					v.mu.Lock()
					defer v.mu.Unlock()
					delete(v.chunks, sha256.Sum256([]byte("all.")))
				})
			}
			return nil
		}
		if done, told, err := f.restoreMany(s, v, &slowUploads{fakeVolume: v}, 8); err != nil || done.Files != 30 || done.Uploaded < 38 {
			t.Errorf("%+v, %v, %q", done, err, told)
		}
	})
}

// TestRestoreToVolumeNeedsAConcurrency checks that none is refused, rather
// than waiting for ever.
// TestRestoreToVolumeRepairsOnlyWhatWasLost loses one chunk of a file after
// another file was told that the Volume lacks its other one.
func TestRestoreToVolumeRepairsOnlyWhatWasLost(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "lost", "shared")
	f.file(3, rootID, 1, "b", false, "shared", "its own")
	f.mustRun()
	s, v := f.open(""), newFakeVolume(t)
	r := &volumeRestore{
		walk: walk{s: s, log: f.cfg.Logger}, cfg: VolumeRestoreConfig{Calls: v, Uploads: v},
		uploads: make(slots, 1), claims: map[[32]byte]*claim{},
	}
	a, _ := s.Find([]string{"a"})
	b, _ := s.Find([]string{"b"})
	extents, err := s.Extents(t.Context(), b.Entry)
	if err != nil {
		t.Fatal(err)
	}
	defer r.claim(extents)()
	lacks, err := r.missing(t.Context(), extents)
	if err != nil || len(lacks) != 2 {
		t.Fatalf("it lacks %v, %v", lacks, err)
	}
	var lost sync.Once
	v.before = func(kind string) error {
		if kind == "commit" {
			lost.Do(func() { delete(v.chunks, sha256.Sum256([]byte("lost"))) })
		}
		return nil
	}
	if _, err := r.file(t.Context(), []string{"a"}, a.Entry); err != nil || v.uploads != 3 {
		t.Fatalf("%v, after %d uploads, want 3", err, v.uploads)
	}
	if err := r.upload(t.Context(), lacks); err != nil || v.uploads != 4 || r.uploaded != 4 {
		t.Errorf("%v, after %d uploads, counted as %d, want 4", err, v.uploads, r.uploaded)
	}
}

func TestRestoreToVolumeNeedsAConcurrency(t *testing.T) {
	f, s, v := volumeFixture(t)
	if _, _, err := f.restoreMany(s, v, v, 0); err == nil || len(v.calls) != 0 {
		t.Errorf("err = %v, after the calls %q", err, v.calls)
	}
}

// TestRestoreToVolumeStoppedSeveralAtOnce stops a restore from outside while
// several files are on the way.
func TestRestoreToVolumeStoppedSeveralAtOnce(t *testing.T) {
	f, s := manyFiles(t)
	synctest.Test(t, func(t *testing.T) {
		v := newFakeVolume(t)
		why := errors.New("the operator stopped it")
		ctx, stop := context.WithCancelCause(t.Context())
		defer stop(nil)
		var commits atomic.Int32
		v.before = func(kind string) error {
			time.Sleep(100 * time.Millisecond)
			if kind == "commit" && commits.Add(1) == 4 {
				stop(why)
			}
			return nil
		}
		at, _ := s.Find(nil)
		done, err := s.RestoreToVolume(ctx, at, VolumeRestoreConfig{Calls: v, Uploads: &slowUploads{fakeVolume: v}, Concurrency: 8, Logger: f.cfg.Logger})
		if !errors.Is(err, context.Canceled) || len(v.handles) != 0 {
			t.Errorf("%v, with %d files open", err, len(v.handles))
		}
		files := 0
		for name, content := range v.held() {
			if strings.HasSuffix(name, "/") {
				continue
			}
			files++
			if content == "" {
				t.Errorf("it left %s empty", name)
			}
		}
		if files < 4 || files > 12 || done.Files != files {
			t.Errorf("%+v, with %d files there", done, files)
		}
	})
}
