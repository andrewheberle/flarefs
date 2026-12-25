package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"testing"
	"time"
)

// bucketFixture is a sealedFixture whose Backup is in a bucket.
type bucketFixture struct {
	*sealedFixture

	bucket *fakeBucket
	temp   string
}

func newBucketFixture(t *testing.T, locks bool) *bucketFixture {
	t.Helper()
	f := &bucketFixture{sealedFixture: newSealedFixture(t), bucket: newFakeBucket(locks), temp: t.TempDir()}
	f.cfg.Folder = ""
	f.cfg.Bucket = &Bucket{Name: "backups", Prefix: "dev", TempDir: f.temp}
	f.cfg.store = f.bucket
	return f
}

// inEachKind runs test with a plain bucket, and with one that locks objects.
func inEachKind(t *testing.T, test func(t *testing.T, f *bucketFixture)) {
	t.Helper()
	for name, locks := range map[string]bool{"plain": false, "locked": true} {
		t.Run(name, func(t *testing.T) { test(t, newBucketFixture(t, locks)) })
	}
}

func (f *bucketFixture) mustBackUp() manifest {
	f.t.Helper()
	if err := f.run(); err != nil {
		f.t.Fatalf("the run failed: %v\n%s", err, f.log.String())
	}
	finished := f.found().finished
	m := finished[len(finished)-1]
	if !m.Complete || m.Finished == nil {
		f.t.Fatalf("the snapshot isn't complete: %+v", m)
	}
	return m
}

func (f *bucketFixture) found() foundSnapshots {
	f.t.Helper()
	found, err := readSnapshots(storeFS{ctx: f.t.Context(), store: f.bucket})
	if err != nil || len(found.unreadable) > 0 {
		f.t.Fatalf("reading the manifests: %+v, %v", found.unreadable, err)
	}
	return found
}

func (f *bucketFixture) bucketReader() *Reader {
	f.t.Helper()
	r, err := newBucketReader(f.t.Context(), f.bucket, *f.cfg.Bucket, f.cfg.Logger)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// object returns the name of the object with the chunk of this content.
func (f *bucketFixture) object(content string) string {
	name, _ := f.chunkOfContent(content)
	return path.Join(chunksDir, name[:2], name)
}

// wantWhole checks that the Backup that r reads has no problem.
func (f *bucketFixture) wantWhole(r *Reader) {
	f.t.Helper()
	problems, _, err := verify(f.t, r, VerifyConfig{Read: true, Master: &f.master})
	if err != nil {
		f.t.Errorf("verifying it: %v: %q", err, problems)
	}
}

// killed takes a Backup that's killed when it makes a call that starts with
// at: every call after that fails, so it can't tidy up.
func (f *bucketFixture) killed(at string) {
	f.t.Helper()
	dead := false
	f.bucket.setFail(func(call string) error {
		if dead = dead || strings.HasPrefix(call, at); dead {
			return errGone
		}
		return nil
	})
	if err := f.run(); err == nil {
		f.t.Fatal("the run wasn't killed")
	}
	f.bucket.setFail(nil)
}

func TestBackupInABucket(t *testing.T) {
	inEachKind(t, func(t *testing.T, f *bucketFixture) {
		f.file(2, rootID, 1, "a", false, "one", "two")
		f.file(3, rootID, 1, "b", true, "two", "three")
		first := f.mustBackUp()
		f.file(2, rootID, 2, "a", false, "one", "four")
		f.server.took()
		f.bucket.took("")
		second := f.mustBackUp()
		if _, fetched := f.server.took(); len(fetched) != 1 {
			t.Errorf("the second run fetched %d chunks, want only the new one", len(fetched))
		}
		if put := f.bucket.took("put " + chunksDir); !slices.Equal(put, []string{"put " + f.object("four")}) {
			t.Errorf("the second run wrote %q, want only the new chunk", put)
		}
		if first.Full != true || second.Full || second.Chunks.Added != 1 {
			t.Errorf("the snapshots are %+v and %+v", first, second)
		}

		r := f.bucketReader()
		snapshots, err := r.Snapshots(t.Context())
		if err != nil || len(snapshots) != 2 || !snapshots[0].Complete || !snapshots[1].Complete {
			t.Errorf("the snapshots are %+v, %v", snapshots, err)
		}
		f.wantWhole(r)
		for id, want := range map[string]string{first.ID: "onetwo", second.ID: "onefour"} {
			s, err := r.Snapshot(t.Context(), id, f.master)
			if err != nil {
				t.Fatal(err)
			}
			if got := content(t, s, "a"); got != want {
				t.Errorf("a is %q in the snapshot %s, want %q", got, id, want)
			}
			to := t.TempDir()
			done, skipped, err := f.restoreTo(s, to, false)
			if got := held(t, to); err != nil || done.Files != 2 || got["a"] != want || got["b"] != "twothree" {
				t.Errorf("restored %+v, %q, without %q: %v", done, got, skipped, err)
			}
			if err := s.Close(); err != nil {
				t.Error(err)
			}
		}
		if left, err := (&folder{dir: f.temp}).list(t.Context(), "."); err != nil || len(left) != 0 {
			t.Errorf("the temporary folder has %+v, %v", left, err)
		}
		// Nothing but what a folder has, and locks.
		for _, name := range f.bucket.names("") {
			top, _, _ := strings.Cut(name, "/")
			if !slices.Contains([]string{identityFile, keysDir, snapshotsDir, chunksDir, checksumsDir, locksDir}, top) {
				t.Errorf("the bucket has %q", name)
			}
		}
	})
}

// TestBackupCopiedToABucket checks that a folder's Backup can be copied to a
// bucket and added to there, and the other way round.
func TestBackupCopiedToABucket(t *testing.T) {
	inEachKind(t, func(t *testing.T, f *bucketFixture) {
		f.cfg.Folder, f.cfg.Bucket = f.dir, nil
		f.file(2, rootID, 1, "a", false, "one", "two")
		f.mustRun()
		f.bucket.loadFrom(t, f.dir)

		f.cfg.Bucket = &Bucket{Name: "backups"}
		f.file(3, rootID, 1, "b", false, "two", "three")
		f.server.took()
		m := f.mustBackUp()
		if _, fetched := f.server.took(); len(fetched) != 1 || m.Full {
			t.Errorf("the run into the bucket fetched %d chunks, with the manifest %+v", len(fetched), m)
		}
		f.wantWhole(f.bucketReader())

		f.dir = t.TempDir()
		f.bucket.saveTo(t, f.dir)
		f.cfg.Folder, f.cfg.Bucket = f.dir, nil
		f.file(4, rootID, 1, "c", false, "three", "four")
		f.mustRun()
		if _, fetched := f.server.took(); len(fetched) != 1 {
			t.Errorf("the run into the folder fetched %d chunks", len(fetched))
		}
		f.wantWhole(f.reader())
		if got := content(t, f.open(""), "b"); got != "twothree" {
			t.Errorf("b is %q", got)
		}
	})
}

// TestKilledRunInABucket checks that the run after one that was killed waits
// for its lock, and then writes no chunk again.
func TestKilledRunInABucket(t *testing.T) {
	inEachKind(t, func(t *testing.T, f *bucketFixture) {
		f.file(2, rootID, 1, "a", false, "one", "two", "three")
		f.killed("put " + checksumsDir)
		if n := len(f.bucket.names(chunksDir)); n != 3 {
			t.Fatalf("the killed run wrote %d chunks, want 3", n)
		}
		if err := f.run(); !errors.Is(err, errInUse) {
			t.Errorf("the next run, at once: %v, want it to say another is using the bucket", err)
		}
		f.bucket.pass(31 * time.Minute)
		f.server.took()
		f.bucket.took("")
		f.mustBackUp()
		if _, fetched := f.server.took(); len(fetched) != 0 {
			t.Errorf("it fetched %d chunks that the bucket had", len(fetched))
		}
		if put := f.bucket.took("put " + chunksDir); len(put) != 0 {
			t.Errorf("it wrote %q again", put)
		}
		f.wantWhole(f.bucketReader())
	})
}

// TestUnusableChunkInABucket checks that a chunk without a checksum that
// can't be whole, as in a copy of a damaged folder, is fetched again.
func TestUnusableChunkInABucket(t *testing.T) {
	f := newBucketFixture(t, false)
	f.file(2, rootID, 1, "a", false, "one", "two")
	f.killed("put " + checksumsDir)
	f.bucket.pass(time.Hour)
	f.bucket.objects[f.object("one")] = fakeObject{}
	f.server.took()
	f.mustBackUp()
	if _, fetched := f.server.took(); len(fetched) != 1 {
		t.Errorf("it fetched %d chunks, want the empty one", len(fetched))
	}
	f.wantWhole(f.bucketReader())
}

// TestAbandonedSnapshotInABucket checks that the manifest of an unfinished
// snapshot that the bucket won't remove isn't taken for one later.
func TestAbandonedSnapshotInABucket(t *testing.T) {
	inEachKind(t, func(t *testing.T, f *bucketFixture) {
		f.file(2, rootID, 1, "a", false, "one", "two")
		f.stopped()
		abandoned := f.found().partial
		if abandoned == nil {
			t.Fatal("the stopped run left no unfinished snapshot")
		}
		f.cfg.Full = true
		m := f.mustBackUp()
		f.cfg.Full = false
		if m.ID == abandoned.ID {
			t.Fatal("a full run went on with the unfinished snapshot")
		}
		if left := f.bucket.names(path.Join(snapshotsDir, abandoned.ID+partialSuffix)); (len(left) == 1) != f.bucket.locks {
			t.Errorf("the bucket has %q", left)
		}
		snapshots, err := f.bucketReader().Snapshots(t.Context())
		if err != nil || len(snapshots) != 1 || snapshots[0].ID != m.ID {
			t.Errorf("the snapshots are %+v, %v; want only %s", snapshots, err, m.ID)
		}
		f.file(3, rootID, 1, "b", false, "three")
		if next := f.mustBackUp(); next.ID == abandoned.ID || next.ID == m.ID || next.Full {
			t.Errorf("the next run took %+v, want a new snapshot that builds on %s", next, m.ID)
		}
		if n := len(f.found().finished); n != 2 {
			t.Errorf("%d snapshots, want 2", n)
		}
		f.wantWhole(f.bucketReader())
	})
}

// TestStoppedRunInABucket checks that the next run goes on with the snapshot
// of one that was stopped, which released its lock.
func TestStoppedRunInABucket(t *testing.T) {
	inEachKind(t, func(t *testing.T, f *bucketFixture) {
		f.file(2, rootID, 1, "a", false, "one", "two")
		f.stopped()
		partial := f.found().partial
		if m := f.mustBackUp(); partial == nil || m.ID != partial.ID {
			t.Errorf("the next run finished %s, want %+v", m.ID, partial)
		}
		f.wantWhole(f.bucketReader())
	})
}

// TestChunkGoneFromABucket checks a chunk that went, which the server has
// sealed again since, as other bytes. The run that copies it again is killed
// just after, and the one after that has to end with its new checksum, also
// if the bucket keeps the old one.
func TestChunkGoneFromABucket(t *testing.T) {
	inEachKind(t, func(t *testing.T, f *bucketFixture) {
		f.file(2, rootID, 1, "a", false, "one", "two")
		f.mustBackUp()
		delete(f.bucket.objects, f.object("one"))
		f.file(3, rootID, 1, "b", false, "one")
		// Whether or not its checksum is written, the chunk is.
		written := false
		f.bucket.setFail(func(call string) error {
			if written {
				return errGone
			}
			written = call == "put "+f.object("one")
			return nil
		})
		if err := f.run(); err == nil {
			t.Fatal("the run wasn't killed")
		}
		f.bucket.setFail(nil)
		f.bucket.pass(time.Hour)
		f.mustBackUp()
		f.wantWhole(f.bucketReader())
	})
}

func TestBucketIsLostDuringARun(t *testing.T) {
	inEachKind(t, func(t *testing.T, f *bucketFixture) {
		f.cfg.locks = &lockTimes{renew: time.Millisecond, again: time.Millisecond, stop: time.Hour, dead: 2 * time.Hour, release: 5 * time.Second}
		f.file(2, rootID, 1, "a", false, "one", "two")
		f.server.setAnswer(func(_ http.ResponseWriter, r *http.Request, _ int) bool {
			if !strings.Contains(r.URL.Path, "/chunks/") {
				return false
			}
			f.bucket.mu.Lock()
			f.bucket.objects["locks/other-000001"] = fakeObject{modified: f.bucket.now()}
			f.bucket.mu.Unlock()
			<-r.Context().Done() // The run stops waiting for it.
			return true
		})
		if err := f.run(); !errors.Is(err, errInUse) {
			t.Errorf("err = %v, want it to say another run is using the bucket", err)
		}
		if n := len(f.found().finished); n != 0 {
			t.Errorf("%d snapshots were finished", n)
		}
	})
}

// TestBucketThatCantBeRead checks that a bucket that fails is never taken for
// a damaged or missing file.
func TestBucketThatCantBeRead(t *testing.T) {
	f := newBucketFixture(t, false)
	f.file(2, rootID, 1, "a", false, "one", "two")
	m := f.mustBackUp()
	failing := func(at string) { f.bucket.setFail(func(call string) error { return failAt(call, at) }) }
	records, manifest := path.Join(snapshotsDir, m.ID+recordsSuffix), path.Join(snapshotsDir, m.ID+manifestSuffix)

	for _, at := range []string{"get " + identityFile, "list " + snapshotsDir, "get " + manifest, "get " + records, "get " + keysDir, "get " + checksumsDir, "list " + chunksDir} {
		failing(at)
		if err := f.run(); !errors.Is(err, errStore) {
			t.Errorf("a run, when it can't %s: %v", at, err)
		}
		if strings.Contains(f.log.String(), "exporting in full") {
			t.Errorf("a run exported in full when it couldn't %s", at)
		}
	}
	f.bucket.setFail(nil)
	r := f.bucketReader()
	for _, at := range []string{"list " + snapshotsDir, "get " + manifest, "get " + records, "get " + keysDir, "get " + checksumsDir, "list " + chunksDir, "get " + chunksDir} {
		failing(at)
		if problems, _, err := verify(t, r, VerifyConfig{Read: true, Master: &f.master}); !errors.Is(err, errStore) || len(problems) != 0 {
			t.Errorf("a check, when it can't %s: %v, with the problems %q", at, err, problems)
		}
	}
	f.bucket.setFail(nil)
	s, err := r.Snapshot(t.Context(), "", f.master)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	failing("get " + chunksDir)
	if done, _, err := f.restoreTo(s, t.TempDir(), false); !errors.Is(err, errStore) || done.Skipped != 0 {
		t.Errorf("a restore: %v, with %d files skipped", err, done.Skipped)
	}
}

// TestBucketFailsPartway checks a bucket that fails once something else has
// gone wrong, or partway through a snapshot's records.
func TestBucketFailsPartway(t *testing.T) {
	f := newBucketFixture(t, false)
	f.file(2, rootID, 1, "a", false, "one", "two")
	m := f.mustBackUp()
	r := f.bucketReader()
	check := func(what string) {
		t.Helper()
		if problems, _, err := verify(t, r, VerifyConfig{Read: true}); !errors.Is(err, errStore) || len(problems) != 0 {
			t.Errorf("a check, %s: %v, with the problems %q", what, err, problems)
		}
	}
	f.bucket.breaks = path.Join(snapshotsDir, m.ID+recordsSuffix)
	for _, at := range []int{0, len(recordsMagic), len(recordsMagic) + 1} {
		f.bucket.breaksAt = at
		check(fmt.Sprintf("when the records can't be read past byte %d", at))
	}
	f.bucket.breaks = ""

	s, err := r.Snapshot(t.Context(), "", f.master)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	delete(f.bucket.objects, f.object("one"))
	f.bucket.setFail(func(call string) error { return failAt(call, "size "+snapshotsDir) })
	check("when it can't tell whether the snapshot is still there")
	if done, _, err := f.restoreTo(s, t.TempDir(), false); !errors.Is(err, errStore) || done.Skipped != 0 {
		t.Errorf("a restore that can't tell: %v, with %d files skipped", err, done.Skipped)
	}
}

func failAt(call, at string) error {
	if strings.HasPrefix(call, at) {
		return errGone
	}
	return nil
}

func TestRepairFromABucket(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one", "two")
	f.mustRun()
	b := newFakeBucket(true)
	b.loadFrom(t, f.dir)
	s := newRepairServer(t, "one")
	r, err := newBucketReader(t.Context(), b, Bucket{Name: "backups"}, f.cfg.Logger)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := f.repairFrom(r, s, testAdminToken, false); err != nil || done.Repaired != 1 || string(s.sent["one"]) != "sealed one" {
		t.Errorf("repaired %+v, sending %q: %v", done, s.sent, err)
	}
	b.setFail(func(call string) error { return failAt(call, "get "+chunksDir) })
	if done, err := f.repairFrom(r, s, testAdminToken, false); !errors.Is(err, errStore) || done.Lacking != 0 {
		t.Errorf("with a bucket that can't be read: %+v, %v", done, err)
	}
}

// TestLeavesOtherPrefixesAlone checks that a prefix that isn't a Backup's
// gets nothing.
func TestLeavesOtherPrefixesAlone(t *testing.T) {
	f := newBucketFixture(t, false)
	f.bucket.objects["photo.jpg"] = fakeObject{b: []byte("mine")}
	if err := f.run(); err == nil || !strings.Contains(err.Error(), "isn't a Backup") {
		t.Errorf("err = %v, want it refused", err)
	}
	if names := f.bucket.names(""); !slices.Equal(names, []string{"photo.jpg"}) {
		t.Errorf("the bucket has %q", names)
	}
}

// TestKeyWrappedAgain checks a master key that wraps the Volume's key another
// time, which a locked bucket doesn't let replace the old one.
func TestKeyWrappedAgain(t *testing.T) {
	inEachKind(t, func(t *testing.T, f *bucketFixture) {
		f.file(2, rootID, 1, "a", false, "one")
		f.mustBackUp()
		f.wrapBy(f.master)
		f.mustBackUp()
		f.wantWhole(f.bucketReader())
	})
}

// TestStoresPutAllOfIt checks that put starts from the start of what it's
// given, whichever store it is.
func TestStoresPutAllOfIt(t *testing.T) {
	dir := &folder{dir: t.TempDir()}
	if err := dir.layOut(); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]store{"folder": dir, "bucket": newFakeBucket(false)} {
		body := strings.NewReader("content")
		if _, err := body.Seek(0, io.SeekEnd); err != nil {
			t.Fatal(err)
		}
		if err := s.put(t.Context(), "keys/a", body, 7); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if b, err := readAll(t.Context(), s, "keys/a", 100); err != nil || string(b) != "content" {
			t.Errorf("%s: it has %q, %v", name, b, err)
		}
	}
}

func TestEachOfStopsAtAnError(t *testing.T) {
	broken := errors.New("broken")
	calls := make(chan int, 100)
	err := eachOf(t.Context(), 100, 1, func(_ context.Context, i int) error {
		calls <- i
		if i == 3 {
			return broken
		}
		return nil
	})
	if !errors.Is(err, broken) || len(calls) != 4 {
		t.Errorf("err = %v after %d calls, want it after 4", err, len(calls))
	}
}
