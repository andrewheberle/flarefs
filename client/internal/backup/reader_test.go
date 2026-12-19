package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"google.golang.org/protobuf/proto"
)

// sealedFixture is a fixture whose server has a Volume sealed as the real
// one seals it, so that its Backups open.
type sealedFixture struct {
	*fixture

	master MasterKey
	key    []byte
	cipher *volumeCipher
}

const rootID = 1

func newSealedFixture(t *testing.T) *sealedFixture {
	t.Helper()
	f := &sealedFixture{fixture: newFixture(t), key: make([]byte, keyLength)}
	_, _ = rand.Read(f.key)
	var err error
	if f.cipher, err = newVolumeCipher(f.key); err != nil {
		t.Fatal(err)
	}
	f.master = newMaster(t)
	f.wrapBy(f.master)
	f.entry(&flarefsv1.ExportedEntry{Id: rootID, Kind: flarefsv1.Kind_KIND_FOLDER})
	return f
}

func newMaster(t *testing.T) MasterKey {
	t.Helper()
	b := make([]byte, keyLength)
	_, _ = rand.Read(b)
	k, err := ParseMasterKey(base64.StdEncoding.EncodeToString(b))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// wrapBy has the server give its key wrapped by master, as after a rotation.
func (f *sealedFixture) wrapBy(master MasterKey) {
	aead, err := newAEAD(master.key)
	if err != nil {
		f.t.Fatal(err)
	}
	nonce := make([]byte, aead.NonceSize())
	_, _ = rand.Read(nonce)
	f.server.masterID = master.ID()
	f.server.wrapped = aead.Seal(nonce, nonce, f.key, []byte(wrapInfo+f.server.keyID))
}

// seal is what the server's sealWith does, with the key derived for info.
func (f *sealedFixture) seal(info string, aad, b []byte) []byte {
	f.t.Helper()
	key, err := f.cipher.derive(info)
	if err != nil {
		f.t.Fatal(err)
	}
	aead, err := newAEAD(key)
	if err != nil {
		f.t.Fatal(err)
	}
	nonce := make([]byte, aead.NonceSize())
	_, _ = rand.Read(nonce)
	return aead.Seal(append([]byte{sealedFormat}, nonce...), nonce, b, aad)
}

// record puts a record in the Volume, needing others by their labels.
func (f *sealedFixture) record(label string, root bool, value *flarefsv1.ExportedRecord, needs []string, chunks ...chunkName) {
	b, err := proto.Marshal(value)
	if err != nil {
		f.t.Fatal(err)
	}
	key := f.cipher.recordKey(label)
	r := &flarefsv1.ExportRecord{Key: key[:], Sealed: f.seal(recordKeyInfo, key[:], b), Root: root}
	for _, n := range needs {
		k := f.cipher.recordKey(n)
		r.Records = append(r.Records, k[:]...)
	}
	for _, c := range chunks {
		r.Chunks = append(r.Chunks, c[:]...)
	}
	f.server.log = append(f.server.log, r)
}

func (f *sealedFixture) entry(e *flarefsv1.ExportedEntry, needs ...string) {
	f.record(fmt.Sprintf("entry %d", e.GetId()), true, &flarefsv1.ExportedRecord{Kind: &flarefsv1.ExportedRecord_Entry{Entry: e}}, needs)
}

func (f *sealedFixture) folder(id, parent uint64, name string) {
	f.entry(&flarefsv1.ExportedEntry{Id: id, Parent: parent, Name: name, Kind: flarefsv1.Kind_KIND_FOLDER})
}

// file puts a file in the Volume, with a chunk for each of contents. With
// paged, its extent list has a page for each chunk.
func (f *sealedFixture) file(id, parent, generation uint64, name string, paged bool, contents ...string) {
	var size uint64
	var packed, index []byte
	var chunks []chunkName
	var pages []string
	for _, c := range contents {
		sum := sha256.Sum256([]byte(c))
		chunk := f.cipher.chunkName(sum)
		f.server.chunks[chunk] = f.seal(chunkKeyInfo+string(sum[:]), sum[:], []byte(c))
		extent := append(binary.LittleEndian.AppendUint32(nil, uint32(len(c))), sum[:]...) //nolint:gosec // short test content.
		size += uint64(len(c))
		if !paged {
			packed = append(packed, extent...)
			chunks = append(chunks, chunk)
			continue
		}
		page := sha256.Sum256(extent)
		label := fmt.Sprintf("page %x", page)
		f.record(label, false, &flarefsv1.ExportedRecord{Kind: &flarefsv1.ExportedRecord_Page{Page: &flarefsv1.ExportedPage{Extents: extent}}}, nil, chunk)
		pages = append(pages, label)
		index = append(index, page[:]...)
		index = binary.LittleEndian.AppendUint32(index, 1)
		index = binary.LittleEndian.AppendUint64(index, uint64(len(c)))
	}
	e := &flarefsv1.ExportedEntry{
		Id: id, Parent: parent, Name: name, Kind: flarefsv1.Kind_KIND_FILE, Size: size, Generation: generation, CreatedNs: 1000, WrittenNs: 2000,
	}
	if len(contents) == 0 {
		f.entry(e)
		return
	}
	x := &flarefsv1.ExportedExtents{FileId: id, Generation: generation, List: &flarefsv1.ExportedExtents_Extents{Extents: packed}}
	if paged {
		x.List = &flarefsv1.ExportedExtents_Index{Index: index}
	}
	list := fmt.Sprintf("extents %d %d", id, generation)
	f.entry(e, list)
	f.record(list, false, &flarefsv1.ExportedRecord{Kind: &flarefsv1.ExportedRecord_Extents{Extents: x}}, pages, chunks...)
}

func (f *sealedFixture) reader() *Reader {
	f.t.Helper()
	r, err := Open(f.dir, f.cfg.Logger)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *sealedFixture) open(id string) *Snapshot {
	f.t.Helper()
	s, err := f.reader().Snapshot(f.t.Context(), id, f.master)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = s.Close() })
	return s
}

// stopped takes a Backup that's stopped as it copies its first chunk.
func (f *sealedFixture) stopped() {
	f.t.Helper()
	ctx, cancel := context.WithCancel(f.t.Context())
	defer cancel()
	f.server.setAnswer(func(_ http.ResponseWriter, r *http.Request, _ int) bool {
		if strings.Contains(r.URL.Path, "/chunks/") {
			cancel()
			return true
		}
		return false
	})
	defer f.server.setAnswer(nil)
	f.clock = f.clock.Add(24 * time.Hour)
	if err := Run(ctx, f.cfg); err == nil {
		f.t.Fatal("the run wasn't stopped")
	}
}

// extents returns the extents of the file at path.
func extents(t *testing.T, s *Snapshot, path ...string) []Extent {
	t.Helper()
	e, found := s.Find(path)
	if !found {
		t.Fatalf("there's no %q", path)
	}
	x, err := s.Extents(e.Entry)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// content reads a file from the Backup.
func content(t *testing.T, s *Snapshot, path ...string) string {
	t.Helper()
	var b []byte
	for _, x := range extents(t, s, path...) {
		c, err := s.Chunk(x)
		if err != nil {
			t.Fatal(err)
		}
		b = append(b, c...)
	}
	return string(b)
}

func TestReadsASnapshot(t *testing.T) {
	f := newSealedFixture(t)
	f.folder(2, rootID, "Docs")
	f.folder(3, 2, "empty")
	f.file(4, 2, 1, "plain.txt", false, "one ", "two")
	f.file(5, rootID, 7, "paged.bin", true, "three ", "four ", "five")
	f.file(6, rootID, 1, "Nothing", false)
	// Open somewhere, but deleted.
	f.file(7, 0, 1, "", false, "unnamed")
	f.record("history 4", true, &flarefsv1.ExportedRecord{Kind: &flarefsv1.ExportedRecord_History{History: &flarefsv1.ExportedHistory{Lineage: 4}}}, nil)
	f.mustRun()

	s := f.open("")
	var got []string
	for path, e := range s.Walk(s.root) {
		p := strings.Join(path, "/")
		if e.Folder {
			p += "/"
		}
		got = append(got, p)
	}
	if want := []string{"Docs/", "Docs/empty/", "Docs/plain.txt", "Nothing", "paged.bin"}; !slices.Equal(got, want) {
		t.Errorf("it holds %q, want %q", got, want)
	}
	for path, want := range map[string]string{"Docs/plain.txt": "one two", "DOCS/PLAIN.TXT": "one two", "paged.bin": "three four five", "Nothing": ""} {
		if got := content(t, s, strings.Split(path, "/")...); got != want {
			t.Errorf("%s holds %q, want %q", path, got, want)
		}
	}
	e, _ := s.Find([]string{"docs", "PLAIN.txt"})
	if e.Size != 7 || e.Generation != 1 || e.CreatedNs != 1000 || e.WrittenNs != 2000 || e.Folder || !slices.Equal(e.Path, []string{"Docs", "plain.txt"}) {
		t.Errorf("the file is %+v", e)
	}
	for _, path := range [][]string{{"nope"}, {"Docs", "nope"}, {"Docs", "plain.txt", "under a file"}, {""}} {
		if e, found := s.Find(path); found {
			t.Errorf("%q is %+v", path, e)
		}
	}
	n := 0
	for range s.Walk(s.root) {
		if n++; n == 2 {
			break
		}
	}
	if n != 2 {
		t.Errorf("the walk went on to %d", n)
	}
}

func TestListsSnapshots(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one")
	first := f.mustRun()
	f.file(2, rootID, 2, "a", false, "two")
	delete(f.server.chunks, f.cipher.chunkName(sha256.Sum256([]byte("two"))))
	if err := f.run(); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("err = %v", err)
	}
	second := f.newest()
	f.file(2, rootID, 3, "a", false, "three")
	f.stopped()

	got, err := f.reader().Snapshots()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("snapshots %+v, want 3", got)
	}
	if got[0].Finished || got[0].Complete {
		t.Errorf("the one that was stopped is %+v", got[0])
	}
	if s := got[1]; s.ID != second.ID || !s.Finished || s.Complete || s.Missing != 1 {
		t.Errorf("the incomplete one is %+v", s)
	}
	if s := got[2]; s.ID != first.ID || !s.Finished || !s.Complete || s.Missing != 0 || s.Chunks != 1 || s.AddedBytes == 0 || s.RecordsBytes == 0 || !s.Taken.Equal(first.Started) {
		t.Errorf("the complete one is %+v", s)
	}

	// The newest complete one is used unless another is named.
	if s := f.open(""); s.ID != first.ID || content(t, s, "a") != "one" {
		t.Errorf("it opened %s", s.ID)
	}
	s := f.open(second.ID)
	if _, err := s.Chunk(extents(t, s, "a")[0]); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("reading a missing chunk: %v", err)
	}
	for id, want := range map[string]string{got[0].ID: "isn't finished", "20200101T000000Z": "no snapshot", "../" + first.ID: "no snapshot"} {
		if _, err := f.reader().Snapshot(t.Context(), id, f.master); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("opening %s: %v, want %q", id, err, want)
		}
	}
}

func TestNoCompleteSnapshot(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one")
	clear(f.server.chunks)
	if err := f.run(); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("err = %v", err)
	}
	if _, err := f.reader().Snapshot(t.Context(), "", f.master); err == nil || !strings.Contains(err.Error(), "no complete snapshot") {
		t.Errorf("err = %v", err)
	}
}

func TestMasterKeys(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one")
	old := f.master
	first := f.mustRun()
	rotated := newMaster(t)
	f.wrapBy(rotated)
	f.mustRun()

	// Either opens either snapshot, as the Volume's key is the same.
	for _, k := range []MasterKey{old, rotated} {
		for _, id := range []string{first.ID, ""} {
			s, err := f.reader().Snapshot(t.Context(), id, k)
			if err != nil {
				t.Fatalf("opening %q: %v", id, err)
			}
			_ = s.Close()
		}
	}
	stray := newMaster(t)
	_, err := f.reader().Snapshot(t.Context(), "", stray)
	if err == nil || !strings.Contains(err.Error(), rotated.ID()) || !strings.Contains(err.Error(), stray.ID()) {
		t.Errorf("err = %v, want one naming %s and %s", err, rotated.ID(), stray.ID())
	}
}

func TestReadsWithoutWriting(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one")
	f.mustRun()
	// While a run holds the lock.
	lock, err := os.OpenFile(filepath.Join(f.dir, lockFile), os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if err := tryLock(lock); err != nil {
		t.Fatal(err)
	}
	setModes := func(mode os.FileMode) {
		err := filepath.WalkDir(f.dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				err = os.Chmod(path, mode)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Windows has no such folders, and root can write to them anyway.
	if runtime.GOOS != "windows" {
		setModes(0o500)
		defer setModes(0o700)
	}
	if got, err := f.reader().Snapshots(); err != nil || len(got) != 1 {
		t.Errorf("snapshots %v, %v", got, err)
	}
	if got := content(t, f.open(""), "a"); got != "one" {
		t.Errorf("the file holds %q", got)
	}
}

func TestRefusesADamagedBackup(t *testing.T) {
	newBackup := func(t *testing.T) (*sealedFixture, manifest) {
		t.Helper()
		f := newSealedFixture(t)
		f.file(2, rootID, 1, "a", false, "one")
		return f, f.mustRun()
	}
	change := func(t *testing.T, path string, edit func([]byte) []byte) {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, edit(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("records", func(t *testing.T) {
		for name, edit := range map[string]func([]byte) []byte{
			"changed":   func(b []byte) []byte { b[len(b)-3] ^= 1; return b },
			"cut short": func(b []byte) []byte { return b[:len(b)-1] },
		} {
			f, m := newBackup(t)
			change(t, filepath.Join(f.dir, snapshotsDir, m.ID+recordsSuffix), edit)
			if _, err := f.reader().Snapshot(t.Context(), "", f.master); err == nil {
				t.Errorf("damaged records opened: %s", name)
			}
		}
	})
	t.Run("a chunk", func(t *testing.T) {
		for name, edit := range map[string]func([]byte) []byte{
			"changed": func(b []byte) []byte { b[len(b)-1] ^= 1; return b },
			"longer":  func(b []byte) []byte { return append(b, 0) },
			"empty":   func([]byte) []byte { return nil },
		} {
			f, _ := newBackup(t)
			s := f.open("")
			x := extents(t, s, "a")[0]
			dir, file := chunkPath(s.cipher.chunkName(x.SHA256))
			change(t, filepath.Join(f.dir, chunksDir, dir, file), edit)
			if _, err := s.Chunk(x); err == nil || errors.Is(err, fs.ErrNotExist) {
				t.Errorf("a damaged chunk, %s: %v", name, err)
			}
		}
	})
	t.Run("another Backup's wrapped key", func(t *testing.T) {
		f, _ := newBackup(t)
		change(t, filepath.Join(f.dir, keysDir, f.master.ID()+".json"), func(b []byte) []byte {
			return bytes.Replace(b, []byte("volume-key"), []byte("other-key"), 1)
		})
		if _, err := f.reader().Snapshot(t.Context(), "", f.master); err == nil || !strings.Contains(err.Error(), "another Backup") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestOpenNeedsABackup(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	if _, err := Open(filepath.Join(t.TempDir(), "nope"), log); err == nil || !strings.Contains(err.Error(), "doesn't exist") {
		t.Errorf("a folder that isn't there: %v", err)
	}
	if _, err := Open(t.TempDir(), log); err == nil || !strings.Contains(err.Error(), "isn't a Backup") {
		t.Errorf("an empty folder: %v", err)
	}
	if _, err := newReader(fstest.MapFS{identityFile: {Data: []byte(`{"format": 2}`)}}, "dir", log); err == nil || !strings.Contains(err.Error(), "newer client") {
		t.Errorf("a newer format: %v", err)
	}
	r, err := newReader(fstest.MapFS{identityFile: {Data: []byte(`{"format": 1}`)}}, "dir", log)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := r.Snapshots(); err != nil || len(got) != 0 {
		t.Errorf("snapshots %v, %v", got, err)
	}
}

// vanishing is a Backup where a manifest that was listed is gone as it's
// read, as when a run finishes, for the first few reads.
type vanishing struct {
	fs.FS

	times int
}

func (v *vanishing) Open(name string) (fs.File, error) {
	if strings.HasPrefix(name, snapshotsDir) && strings.HasSuffix(name, manifestSuffix) && v.times > 0 {
		v.times--
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return v.FS.Open(name) //nolint:wrapcheck // a file system's own error.
}

func TestListsAgainWhenAManifestGoes(t *testing.T) {
	f := newSealedFixture(t)
	f.mustRun()
	for times, wantErr := range map[int]bool{1: false, listTries: true} {
		r, err := newReader(&vanishing{FS: os.DirFS(f.dir), times: times}, f.dir, f.cfg.Logger)
		if err != nil {
			t.Fatal(err)
		}
		got, err := r.Snapshots()
		if wantErr != errors.Is(err, fs.ErrNotExist) || (!wantErr && len(got) != 1) {
			t.Errorf("gone %d times: %v, %v", times, got, err)
		}
	}
}
