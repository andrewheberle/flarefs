package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"google.golang.org/protobuf/proto"
)

const (
	attributeHidden  = 0x2
	attributeArchive = 0x20
	// restoredAttributes are those of the files in backUp's Backup. As they
	// have no archive, which the server sets, a restore has to set them.
	restoredAttributes = vfs.AttributeReadOnly | attributeHidden
)

// backUp takes a Backup of a Volume that has a file at the root for each of
// contents, sealed as the server does (ADR 0023). It returns its folder.
func backUp(t *testing.T, master []byte, contents map[string]string) string {
	t.Helper()
	const keyID = "volume-key"
	volumeKey := bytes.Repeat([]byte{9}, 32)
	derive := func(info string) []byte {
		key, err := hkdf.Key(sha256.New, volumeKey, nil, info, 32)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	mac := func(key, b []byte) []byte {
		h := hmac.New(sha256.New, key)
		h.Write(b)
		return h.Sum(nil)
	}
	// seal returns the nonce, then b sealed.
	seal := func(key, aad, b []byte) []byte {
		block, err := aes.NewCipher(key)
		if err != nil {
			t.Fatal(err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			t.Fatal(err)
		}
		// Each test's keys are its own, so one nonce will do.
		nonce := make([]byte, aead.NonceSize())
		return aead.Seal(nonce, nonce, b, aad)
	}
	recordKey := func(label string) []byte { return mac(derive("flarefs export name v1"), []byte(label))[:16] }
	var records []*flarefsv1.ExportRecord
	record := func(label string, r *flarefsv1.ExportRecord, value *flarefsv1.ExportedRecord) {
		b, err := proto.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		r.Key = recordKey(label)
		r.Sealed = append([]byte{1}, seal(derive("flarefs export key v1"), r.Key, b)...)
		records = append(records, r)
	}
	record("entry root", &flarefsv1.ExportRecord{Root: true}, &flarefsv1.ExportedRecord{Kind: &flarefsv1.ExportedRecord_Entry{
		Entry: &flarefsv1.ExportedEntry{Id: vfs.RootID, Kind: flarefsv1.Kind_KIND_FOLDER},
	}})
	chunks := map[string][]byte{}
	id := uint64(vfs.RootID)
	for _, name := range slices.Sorted(maps.Keys(contents)) {
		id++
		content := []byte(contents[name])
		sum := sha256.Sum256(content)
		chunk := mac(derive("flarefs chunk name v1"), sum[:])
		chunks[hex.EncodeToString(chunk)] = append([]byte{1}, seal(derive("flarefs chunk key v1"+string(sum[:])), sum[:], content)...)
		// The label the client looks for.
		extents := fmt.Sprintf("extents %d 1", id)
		record("entry "+name, &flarefsv1.ExportRecord{Root: true, Records: recordKey(extents)}, &flarefsv1.ExportedRecord{Kind: &flarefsv1.ExportedRecord_Entry{
			Entry: &flarefsv1.ExportedEntry{Id: id, Parent: vfs.RootID, Name: name, Kind: flarefsv1.Kind_KIND_FILE, Size: uint64(len(content)), Generation: 1, Attributes: restoredAttributes},
		}})
		packed := append(binary.LittleEndian.AppendUint32(nil, uint32(len(content))), sum[:]...) //nolint:gosec // short test content.
		record(extents, &flarefsv1.ExportRecord{Chunks: chunk}, &flarefsv1.ExportedRecord{Kind: &flarefsv1.ExportedRecord_Extents{
			Extents: &flarefsv1.ExportedExtents{FileId: id, Generation: 1, List: &flarefsv1.ExportedExtents_Extents{Extents: packed}},
		}})
	}
	page, err := proto.Marshal(&flarefsv1.ExportPage{
		Key: &flarefsv1.WrappedKey{
			Id: keyID, MasterId: hex.EncodeToString(mac(master, []byte("flarefs master key id v1"))[:8]),
			Wrapped: seal(master, []byte("flarefs volume key "+keyID), volumeKey),
		},
		Records: records, Progress: &flarefsv1.ExportPage_Finished{Finished: "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutPrefix(r.URL.Path, "/v1/volumes/dev/backup/chunks/"); ok {
			sum := sha256.Sum256(chunks[name])
			w.Header().Set("Repr-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(sum[:])+":")
			_, _ = w.Write(chunks[name])
			return
		}
		_, _ = w.Write(page)
	}))
	defer server.Close()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := backup.Run(t.Context(), backup.Config{Server: u, Volume: "dev", ServiceKey: "k", Folder: dir, Concurrency: 1, Logger: slog.New(slog.DiscardHandler)}); err != nil {
		t.Fatal(err)
	}
	return dir
}

// rollbackVolume is a Volume in memory, with files only at its root, that a
// Session is connected to. It can drop the connection as a call is sent, and
// be rolled back as it does.
type rollbackVolume struct {
	t *testing.T
	// before, if set, is told of each call as it's sent, and may block. If it
	// returns true, the connection drops, and the call never arrives.
	before func(conn *volumeConn, call *flarefsv1.ClientMessage) bool
	// after, if set, is told of each call that was answered.
	after func(call *flarefsv1.ClientMessage)
	// rollsBack is whether the Volume is rolled back when the connection drops.
	rollsBack bool
	// env is more environment variables for the restore.
	env map[string]string
	// credential is what the restore signs in with: testAccess if it's "".
	credential string

	mu sync.Mutex
	// nextID is behind the IDs of both files and Handles, which a Rollback
	// takes back too.
	nextID  uint64
	files   map[string]volumeFile
	handles map[uint64]uint64
	chunks  map[[32]byte]string
	conns   int
	session string
	// rolledBack is the files as the Rollback left them, or nil before it.
	rolledBack map[string]volumeFile
	// later is the calls that arrived on any connection after the first.
	later []string
}

type volumeFile struct {
	id, generation uint64
	attributes     uint32
	folder         bool
	content        string
}

func (f volumeFile) entry(name string) *flarefsv1.Entry {
	kind := flarefsv1.Kind_KIND_FILE
	if f.folder {
		kind = flarefsv1.Kind_KIND_FOLDER
	}
	return &flarefsv1.Entry{Id: f.id, Parent: vfs.RootID, Name: name, Kind: kind, Size: uint64(len(f.content)), Generation: f.generation, Attributes: f.attributes}
}

// put makes a file. The caller holds mu, if anything else could use v.
func (v *rollbackVolume) put(name string, f volumeFile) volumeFile {
	v.nextID++
	f.id, f.generation = v.nextID, 1
	v.files[name] = f
	return f
}

func newRollbackVolume(t *testing.T) *rollbackVolume {
	return &rollbackVolume{t: t, nextID: 100, files: map[string]volumeFile{}, handles: map[uint64]uint64{}, chunks: map[[32]byte]string{}}
}

func (v *rollbackVolume) Dial(context.Context) (session.Transport, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.conns++
	return &volumeConn{v: v, n: v.conns, credential: v.credential, replies: make(chan []byte, 100), closed: make(chan struct{})}, nil
}

func (v *rollbackVolume) Upload(_ context.Context, hash [32]byte, chunk []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.chunks[hash] = string(chunk)
	return nil
}

func (v *rollbackVolume) Fetch(context.Context, [32]byte) ([]byte, error) {
	return nil, data.ErrNoChunk
}

// rollBack takes the Volume back to when it was empty, with its ID counters.
// Someone then makes a file, which gets the first ID the restore's did, if
// theirs is set.
func (v *rollbackVolume) rollBack(theirs bool) {
	v.nextID, v.files, v.handles = 100, map[string]volumeFile{}, map[uint64]uint64{}
	if theirs {
		v.put("theirs.txt", volumeFile{content: "someone else's"})
	}
	v.rolledBack = maps.Clone(v.files)
}

// volumeConn is the nth connection to a rollbackVolume.
type volumeConn struct {
	v *rollbackVolume
	n int
	// credential is what it was opened with: testAccess if it's "".
	credential string
	replies    chan []byte
	closed     chan struct{}
	once       sync.Once
}

func (c *volumeConn) Read(ctx context.Context) ([]byte, error) {
	select {
	case b := <-c.replies:
		return b, nil
	case <-c.closed:
		return nil, errors.New("the connection dropped")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *volumeConn) Write(_ context.Context, b []byte) error {
	var m flarefsv1.ClientMessage
	if err := proto.Unmarshal(b, &m); err != nil {
		return err
	}
	if m.GetHello() == nil && c.v.before != nil && c.v.before(c, &m) {
		_ = c.Close()
	}
	select {
	case <-c.closed:
		return errors.New("the connection dropped")
	default:
	}
	c.v.mu.Lock()
	reply := c.v.answer(c, &m)
	c.v.mu.Unlock()
	reply.Id = m.GetId()
	b, err := proto.Marshal(&flarefsv1.ServerMessage{Kind: &flarefsv1.ServerMessage_Reply{Reply: reply}})
	if err != nil {
		return err
	}
	c.replies <- b
	if c.v.after != nil {
		c.v.after(&m)
	}
	return nil
}

// Credential is the token it was opened with, so that the Session has none to
// renew.
func (c *volumeConn) Credential() string { return cmp.Or(c.credential, testAccess) }

func (c *volumeConn) Ping(context.Context) error { return nil }

func (c *volumeConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func refusedWith(code flarefsv1.Code) *flarefsv1.Reply {
	return &flarefsv1.Reply{Result: &flarefsv1.Reply_Error{Error: &flarefsv1.Error{Code: code}}}
}

// byID returns the name of the file with this ID.
func (v *rollbackVolume) byID(id uint64) (string, bool) {
	for name, f := range v.files {
		if f.id == id {
			return name, true
		}
	}
	return "", false
}

// answer answers m as the server does, which checks only the ID of a SetInfo,
// and the ID, Handle and base Generation of a Commit.
func (v *rollbackVolume) answer(c *volumeConn, m *flarefsv1.ClientMessage) *flarefsv1.Reply {
	if c.n > 1 && m.GetHello() == nil {
		v.later = append(v.later, session.CallKind(m))
	}
	switch call := m.GetCall().(type) {
	case *flarefsv1.ClientMessage_Hello:
		incarnation := "one"
		if v.rolledBack != nil {
			incarnation = "two"
		}
		resume := call.Hello.GetResume()
		resumed := resume != nil && resume.GetSession() == v.session && string(resume.GetIncarnation()) == incarnation
		if !resumed {
			v.session = fmt.Sprintf("s%d", c.n)
		}
		maps.DeleteFunc(v.handles, func(h, _ uint64) bool { return !resumed || !slices.Contains(resume.GetHandles(), h) })
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Hello{Hello: &flarefsv1.HelloResult{
			Session: v.session, Resumed: resumed, ResumeSecret: []byte("secret"), Incarnation: []byte(incarnation), CacheKey: bytes.Repeat([]byte{7}, session.CacheKeyLength),
		}}}
	case *flarefsv1.ClientMessage_ReadDir:
		var entries []*flarefsv1.Entry
		for name, f := range v.files {
			entries = append(entries, f.entry(name))
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_ReadDir{ReadDir: &flarefsv1.ReadDirResult{Entries: entries}}}
	case *flarefsv1.ClientMessage_Lookup:
		name := strings.Join(call.Lookup.GetPath(), "/")
		f, found := v.files[name]
		if !found {
			return refusedWith(flarefsv1.Code_CODE_NOT_FOUND)
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Lookup{Lookup: &flarefsv1.LookupResult{Entry: f.entry(name)}}}
	case *flarefsv1.ClientMessage_MissingChunks:
		var missing [][]byte
		for _, h := range call.MissingChunks.GetHashes() {
			if _, found := v.chunks[[32]byte(h)]; !found {
				missing = append(missing, h)
			}
		}
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_MissingChunks{MissingChunks: &flarefsv1.MissingChunksResult{Missing: missing}}}
	case *flarefsv1.ClientMessage_Open:
		name := strings.Join(call.Open.GetPath(), "/")
		f, found := v.files[name]
		create := call.Open.GetDisposition() == flarefsv1.Disposition_DISPOSITION_CREATE
		switch {
		case found && create:
			return refusedWith(flarefsv1.Code_CODE_EXISTS)
		case !found && !create:
			return refusedWith(flarefsv1.Code_CODE_NOT_FOUND)
		case !found:
			f = v.put(name, volumeFile{attributes: call.Open.GetAttributes() | attributeArchive})
		}
		v.nextID++
		v.handles[v.nextID] = f.id
		return &flarefsv1.Reply{Result: &flarefsv1.Reply_Open{Open: &flarefsv1.OpenResult{Entry: f.entry(name), Created: !found, Handle: v.nextID}}}
	case *flarefsv1.ClientMessage_Commit:
		name, found := v.byID(call.Commit.GetId())
		if !found || v.handles[call.Commit.GetHandle()] != call.Commit.GetId() {
			return refusedWith(flarefsv1.Code_CODE_NO_HANDLE)
		}
		f := v.files[name]
		if f.generation != call.Commit.GetBaseGeneration() {
			return refusedWith(flarefsv1.Code_CODE_STALE_GENERATION)
		}
		f.generation++
		f.content = v.contentOf(call.Commit)
		v.files[name] = f
		return &flarefsv1.Reply{}
	case *flarefsv1.ClientMessage_SetInfo:
		name, found := v.byID(call.SetInfo.GetId())
		if !found {
			return refusedWith(flarefsv1.Code_CODE_NOT_FOUND)
		}
		f := v.files[name]
		f.attributes = call.SetInfo.GetAttributes()
		v.files[name] = f
		return &flarefsv1.Reply{}
	case *flarefsv1.ClientMessage_SetDelete:
		// A restore only takes back a file it made, so at once will do.
		if name, found := v.byID(v.handles[call.SetDelete.GetHandle()]); found {
			delete(v.files, name)
			return &flarefsv1.Reply{}
		}
		return refusedWith(flarefsv1.Code_CODE_NO_HANDLE)
	case *flarefsv1.ClientMessage_Release:
		if _, found := v.handles[call.Release.GetHandle()]; !found {
			return refusedWith(flarefsv1.Code_CODE_NO_HANDLE)
		}
		delete(v.handles, call.Release.GetHandle())
		return &flarefsv1.Reply{}
	default:
		v.t.Errorf("the restore made a call of %s", session.CallKind(m))
		return refusedWith(flarefsv1.Code_CODE_UNIMPLEMENTED)
	}
}

func (v *rollbackVolume) contentOf(c *flarefsv1.Commit) string {
	var content strings.Builder
	for _, x := range c.GetExtents() {
		content.WriteString(v.chunks[[32]byte(x.GetSha256())])
	}
	return content.String()
}

// drop is for before: it rolls the Volume back, if it's to be, and drops the
// connection.
func (v *rollbackVolume) drop(theirs bool) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.rollsBack {
		v.rollBack(theirs)
	}
	return true
}

// dropsAt has the connection drop as the nth call of this kind is sent.
func (v *rollbackVolume) dropsAt(nth int, kind string) {
	v.before = func(c *volumeConn, m *flarefsv1.ClientMessage) bool {
		if c.n > 1 || session.CallKind(m) != kind {
			return false
		}
		nth--
		return nth == 0 && v.drop(true)
	}
}

// dropsBeforeACommit has the connection drop as the Commit of a.txt is sent.
// The Commit then arrives, if it's sent again, once b.txt has been opened, and
// so has been given the IDs a.txt had if the Volume was rolled back.
func (v *rollbackVolume) dropsBeforeACommit() {
	opened, committed := make(chan struct{}), make(chan struct{})
	isOpenOfB := func(m *flarefsv1.ClientMessage) bool { return slices.Equal(m.GetOpen().GetPath(), []string{"b.txt"}) }
	isCommitOfA := func(m *flarefsv1.ClientMessage) bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		return m.GetCommit() != nil && v.contentOf(m.GetCommit()) == restoredFiles["a.txt"]
	}
	v.before = func(c *volumeConn, m *flarefsv1.ClientMessage) bool {
		switch {
		case c.n == 1 && isOpenOfB(m):
			<-c.closed
		case c.n == 1 && isCommitOfA(m):
			return v.drop(false)
		case isCommitOfA(m):
			<-opened
		case m.GetCommit() != nil:
			<-committed
		}
		return false
	}
	var onceOpened, onceCommitted sync.Once
	v.after = func(m *flarefsv1.ClientMessage) {
		switch {
		case isOpenOfB(m):
			onceOpened.Do(func() { close(opened) })
		case isCommitOfA(m):
			onceCommitted.Do(func() { close(committed) })
		}
	}
}

// restoredFiles are the files in the Backup.
var restoredFiles = map[string]string{"a.txt": "what a held", "b.txt": "what b held, which is longer"}

// restoreAll runs the restore command on / of the Backup in dir, and returns
// what it printed to stdout.
func (v *rollbackVolume) restoreAll(ctx context.Context, dir string, master []byte, flags ...string) (string, error) {
	var out, notes bytes.Buffer
	vars := map[string]string{masterKeyEnv: base64.StdEncoding.EncodeToString(master)}
	maps.Copy(vars, v.env)
	env := keyEnv(vars, nil, &notes)
	env.stdout = &out
	env.newDialer = func(mountConfig) session.Dialer { return v }
	env.newFetcher = func(mountConfig, func(bool), data.PassSource, *slog.Logger) chunkClient { return v }
	args := append([]string{"restore", dir, "/", "--to-volume", "--server", "https://flarefs.example.com", "--volume", "dev"}, flags...)
	err := run(ctx, args, env)
	return out.String(), err
}

// wantStopped checks that the restore noticed the Rollback, and did nothing
// after it.
func (v *rollbackVolume) wantStopped(out string, err error, says string) {
	v.t.Helper()
	if v.rolledBack == nil {
		v.t.Fatalf("the Volume wasn't rolled back: err = %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), says) || exitStatus(err) != 1 {
		v.t.Errorf("err = %v, want one that says %q, with exit status 1", err, says)
	}
	if strings.Contains(out, " skipped ") {
		v.t.Errorf("it printed a summary: %s", out)
	}
	if v.conns != 2 || len(v.later) != 0 {
		v.t.Errorf("%d connections, and after the Rollback it made the calls %v, want 2 and none", v.conns, v.later)
	}
	if !maps.Equal(v.files, v.rolledBack) {
		v.t.Errorf("after the Rollback it changed the files to %+v, from %+v", v.files, v.rolledBack)
	}
}

const (
	saysRolledBack    = "the Volume was rolled back while this ran, so files it restored may be gone: check that they're still wanted, then run it again"
	saysDryRolledBack = "the Volume was rolled back while this ran, so what it found may be out of date"
)

// TestRestoreToVolumeStopsAtARollback drops the connection at different
// moments of a restore. With the same Incarnation after, the restore carries
// on. With another, it stops, as the IDs its calls carry may then be other
// files' (ADR 0027).
func TestRestoreToVolumeStopsAtARollback(t *testing.T) {
	master := bytes.Repeat([]byte{8}, 32)
	dir := backUp(t, master, restoredFiles)
	for _, tt := range []struct {
		name  string
		flags []string
		set   func(*rollbackVolume)
		// status is the exit status without a Rollback.
		status int
		// makes is the files the restore makes without one.
		makes []string
		says  string
	}{
		{
			name: "between two files", flags: []string{"--concurrency", "1"},
			set: func(v *rollbackVolume) { v.dropsAt(2, "lookup") }, makes: []string{"a.txt", "b.txt"}, says: saysRolledBack,
		},
		{
			name: "between a Commit and its SetInfo", flags: []string{"--concurrency", "1"},
			set: func(v *rollbackVolume) { v.dropsAt(1, "set_info") }, makes: []string{"a.txt", "b.txt"}, says: saysRolledBack,
		},
		{
			name: "before a Commit, with two files at once", flags: []string{"--concurrency", "2"},
			set: (*rollbackVolume).dropsBeforeACommit, makes: []string{"a.txt", "b.txt"}, says: saysRolledBack,
		},
		{
			name: "once every file is restored", flags: []string{"--concurrency", "1"},
			set: func(v *rollbackVolume) { v.dropsAt(2, "release") }, makes: []string{"a.txt", "b.txt"}, says: saysRolledBack,
		},
		{
			name: "once every file is restored or skipped", flags: []string{"--concurrency", "1", "--into-existing"},
			set: func(v *rollbackVolume) {
				v.put("a.txt", volumeFile{folder: true})
				v.dropsAt(1, "release")
			}, status: 65, makes: []string{"b.txt"}, says: saysRolledBack,
		},
		{
			name: "in a dry run", flags: []string{"--concurrency", "1", "--dry-run"},
			set: func(v *rollbackVolume) { v.dropsAt(2, "lookup") }, says: saysDryRolledBack,
		},
	} {
		t.Run(tt.name+", the same Incarnation", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := newRollbackVolume(t)
				tt.set(v)
				before := maps.Clone(v.files)
				out, err := v.restoreAll(t.Context(), dir, master, tt.flags...)
				if tt.status == 0 && err != nil || tt.status != 0 && (err == nil || exitStatus(err) != tt.status) {
					t.Errorf("err = %v, want exit status %d", err, tt.status)
				}
				if !strings.Contains(out, " skipped ") || v.conns != 2 {
					t.Errorf("after %d connections it printed %q, want 2, and a summary", v.conns, out)
				}
				for _, name := range tt.makes {
					if f := v.files[name]; f.content != restoredFiles[name] || f.attributes != restoredAttributes {
						t.Errorf("%s is %+v, want %q with the attributes %#x", name, f, restoredFiles[name], restoredAttributes)
					}
				}
				if len(v.files) != len(before)+len(tt.makes) {
					t.Errorf("the files are %+v, want only %v made", v.files, tt.makes)
				}
			})
		})
		t.Run(tt.name+", another Incarnation", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := newRollbackVolume(t)
				v.rollsBack = true
				tt.set(v)
				out, err := v.restoreAll(t.Context(), dir, master, tt.flags...)
				v.wantStopped(out, err, tt.says)
			})
		})
	}
}

// TestRestoreToVolumeInterrupted checks that a restore stopped as Ctrl-C does
// still sets the attributes of the file in progress, over a dropped
// connection too, but not once the Volume has been rolled back.
func TestRestoreToVolumeInterrupted(t *testing.T) {
	master := bytes.Repeat([]byte{8}, 32)
	dir := backUp(t, master, restoredFiles)
	for _, tt := range []struct {
		name             string
		drops, rollsBack bool
	}{
		{name: "connected"},
		{name: "the same Incarnation", drops: true},
		{name: "another Incarnation", drops: true, rollsBack: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, interrupt := context.WithCancel(t.Context())
				defer interrupt()
				v := newRollbackVolume(t)
				v.rollsBack = tt.rollsBack
				v.before = func(c *volumeConn, m *flarefsv1.ClientMessage) bool {
					if m.GetCommit() != nil {
						interrupt()
					}
					return tt.drops && c.n == 1 && m.GetSetInfo() != nil && v.drop(true)
				}
				out, err := v.restoreAll(ctx, dir, master, "--concurrency", "1")
				if tt.rollsBack {
					v.wantStopped(out, err, saysRolledBack)
					return
				}
				if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "rolled back") || exitStatus(err) != 1 {
					t.Errorf("err = %v, want context.Canceled, with exit status 1", err)
				}
				if f := v.files["a.txt"]; len(v.files) != 1 || f.content != restoredFiles["a.txt"] || f.attributes != restoredAttributes || len(v.handles) != 0 {
					t.Errorf("the files are %+v, with %d Handles, want only a.txt, whole and released", v.files, len(v.handles))
				}
			})
		})
	}
}

// bucketOf serves the files in dir as the objects of a bucket. A request for
// a chunk that hold returns true for gets no answer.
func bucketOf(t *testing.T, dir string, hold func() bool) *httptest.Server {
	t.Helper()
	type object struct {
		Key          string
		Size         int
		LastModified time.Time
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name := strings.TrimPrefix(r.URL.Path, "/backups/"); name != "" {
			if strings.HasPrefix(name, "chunks/") && hold() {
				<-r.Context().Done()
				return
			}
			http.ServeFileFS(w, r, os.DirFS(dir), name)
			return
		}
		var page struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			Contents []object
		}
		if err := fs.WalkDir(os.DirFS(dir), ".", func(name string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasPrefix(name, r.URL.Query().Get("prefix")) {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			page.Contents = append(page.Contents, object{Key: name, Size: int(info.Size()), LastModified: info.ModTime().UTC()})
			return nil
		}); err != nil {
			t.Error(err)
		}
		b, err := xml.Marshal(page)
		if err != nil {
			t.Error(err)
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(server.Close)
	return server
}

// TestRestoreFromABucketStopsAtARollback has the Volume rolled back while a
// bucket doesn't answer for a chunk, which the restore would otherwise go on
// asking for.
func TestRestoreFromABucketStopsAtARollback(t *testing.T) {
	master := bytes.Repeat([]byte{8}, 32)
	var held atomic.Bool
	holding := make(chan struct{})
	bucket := bucketOf(t, backUp(t, master, restoredFiles), func() bool {
		if held.Swap(true) {
			return false
		}
		close(holding)
		return true
	})
	v := newRollbackVolume(t)
	v.rollsBack = true
	v.env = bucketEnv(map[string]string{s3EndpointEnv: bucket.URL})
	v.before = func(c *volumeConn, m *flarefsv1.ClientMessage) bool {
		if c.n > 1 || m.GetCommit() == nil {
			return false
		}
		<-holding // The other file's chunk.
		return v.drop(true)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	out, err := v.restoreAll(ctx, "s3://backups", master, "--concurrency", "2", "--temp-dir", t.TempDir())
	if ctx.Err() != nil {
		t.Error("the restore went on waiting for the bucket")
	}
	v.wantStopped(out, err, saysRolledBack)
}
