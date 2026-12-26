package backup

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// verify checks the Backup, and returns the problems as "<snapshot>: <text>".
func verify(t *testing.T, r *Reader, cfg VerifyConfig) ([]string, Verified, error) {
	t.Helper()
	var problems []string
	cfg.Report = func(p Problem) error {
		problems = append(problems, p.Snapshot+": "+p.Text)
		return nil
	}
	done, err := r.Verify(t.Context(), cfg)
	if done.Problems != len(problems) || (err == nil && len(problems) > 0) {
		t.Errorf("it counted %d problems, and reported %q, with the error %v", done.Problems, problems, err)
	}
	return problems, done, err
}

// wantProblems checks that each problem holds the text wanted at its place.
func wantProblems(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("problems %q, want %d: %q", got, len(want), want)
	}
	for i, w := range want {
		if !strings.Contains(got[i], w) {
			t.Errorf("problem %q, want one with %q", got[i], w)
		}
	}
}

// chunkOfContent returns the name of the chunk with this content, and its
// path in the Backup.
func (f *sealedFixture) chunkOfContent(content string) (name, file string) {
	dir, base := chunkPath(f.cipher.chunkName(sha256.Sum256([]byte(content))))
	return base, filepath.Join(f.dir, chunksDir, dir, base)
}

// twoSnapshots is a Backup with two snapshots, which share the chunk "one".
func twoSnapshots(t *testing.T) (f *sealedFixture, first, second manifest) {
	t.Helper()
	f = newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one", "two")
	first = f.mustRun()
	f.file(2, rootID, 2, "a", true, "one", "three")
	return f, first, f.mustRun()
}

func TestVerifyAGoodBackup(t *testing.T) {
	f, first, _ := twoSnapshots(t)
	// One that's unfinished is left out.
	f.file(3, rootID, 1, "b", false, "four")
	f.stopped()
	f.lockReadOnly()

	var mu sync.Mutex
	opened := map[string]int{}
	r := f.reader()
	r.files = openHook{FS: r.files, before: func(name string) {
		mu.Lock()
		defer mu.Unlock()
		opened[name]++
	}}
	size := int64(len("one")+len("two")+len("three")) + 3*sealOverhead
	for _, tt := range []struct {
		name string
		cfg  VerifyConfig
		want Verified
		// opens is how many times each chunk is opened.
		opens int
	}{
		{name: "by default", want: Verified{Snapshots: 2, Chunks: 3}},
		{name: "one snapshot", cfg: VerifyConfig{Snapshot: first.ID}, want: Verified{Snapshots: 1, Chunks: 2}},
		{name: "reading", cfg: VerifyConfig{Read: true}, want: Verified{Snapshots: 2, Chunks: 3, Read: 3, Bytes: size}, opens: 1},
		// A root, a file and its extent list in the first, and two pages as
		// well in the second.
		{name: "with the key", cfg: VerifyConfig{Master: &f.master}, want: Verified{Snapshots: 2, Chunks: 3, Records: 8, Opened: 3}, opens: 1},
		{name: "both", cfg: VerifyConfig{Read: true, Master: &f.master}, want: Verified{Snapshots: 2, Chunks: 3, Read: 3, Bytes: size, Records: 8, Opened: 3}, opens: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clear(opened)
			problems, done, err := verify(t, r, tt.cfg)
			if err != nil || len(problems) > 0 || done != tt.want {
				t.Errorf("%+v, %q, %v, want %+v", done, problems, err, tt.want)
			}
			for _, c := range []string{"one", "two", "three"} {
				name, _ := f.chunkOfContent(c)
				if got := opened["chunks/"+name[:2]+"/"+name]; got != tt.opens {
					t.Errorf("the chunk %q was opened %d times, want %d", c, got, tt.opens)
				}
			}
		})
	}
}

// TestVerifyFindsDamage damages a Backup in one way at a time, and checks
// which level finds it.
func TestVerifyFindsDamage(t *testing.T) {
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
	remove := func(t *testing.T, path string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	flip := func(b []byte) []byte { b[len(b)-1] ^= 1; return b }
	type levels struct{ plain, read, key []string }
	same := func(want ...string) levels { return levels{want, want, want} }
	for _, tt := range []struct {
		name   string
		damage func(t *testing.T, f *sealedFixture, first, second manifest)
		// want is what each level finds. In it, 1 and 2 stand for the
		// snapshots' IDs.
		want levels
	}{
		{
			name: "a missing chunk that both need",
			damage: func(t *testing.T, f *sealedFixture, _, _ manifest) {
				_, file := f.chunkOfContent("one")
				remove(t, file)
			},
			want: same("1: the chunk <one> is missing", "2: the chunk <one> is missing"),
		},
		{
			name: "a damaged chunk that both need",
			damage: func(t *testing.T, f *sealedFixture, _, _ manifest) {
				_, file := f.chunkOfContent("one")
				change(t, file, flip)
			},
			want: levels{
				read: []string{"1: the chunk <one> is damaged", "2: the chunk <one> is damaged"},
				key:  []string{"1: the chunk <one> can't be opened", "2: the chunk <one> can't be opened"},
			},
		},
		{
			name: "a chunk cut short",
			damage: func(t *testing.T, f *sealedFixture, _, _ manifest) {
				_, file := f.chunkOfContent("two")
				change(t, file, func(b []byte) []byte { return b[:len(b)-1] })
			},
			want: levels{read: []string{"1: the chunk <two> is damaged"}, key: []string{"1: the chunk <two> is damaged: it has the wrong size"}},
		},
		{
			name: "records cut short",
			damage: func(t *testing.T, f *sealedFixture, _, second manifest) {
				change(t, filepath.Join(f.dir, snapshotsDir, second.ID+recordsSuffix), func(b []byte) []byte { return b[:len(b)-1] })
			},
			want: same("2: its records can't be read: it's damaged"),
		},
		{
			name: "missing records",
			damage: func(t *testing.T, f *sealedFixture, first, _ manifest) {
				remove(t, filepath.Join(f.dir, snapshotsDir, first.ID+recordsSuffix))
			},
			want: same("1: its records can't be read"),
		},
		{
			name: "a missing record",
			damage: func(t *testing.T, f *sealedFixture, _, second manifest) {
				key := f.cipher.recordKey("extents 2 2")
				f.rewriteRecords(second, func(r recordRef) bool { return r.key == key })
			},
			want: same("2: it needs the record "),
		},
		{
			name: "no root folder",
			damage: func(t *testing.T, f *sealedFixture, _, second manifest) {
				key := f.cipher.recordKey("entry 1")
				f.rewriteRecords(second, func(r recordRef) bool { return r.key == key })
			},
			want: levels{key: []string{"2: it has no root folder"}},
		},
		{
			name: "a damaged manifest",
			damage: func(t *testing.T, f *sealedFixture, first, _ manifest) {
				change(t, filepath.Join(f.dir, snapshotsDir, first.ID+manifestSuffix), func([]byte) []byte { return []byte("{") })
			},
			want: same("1: its manifest can't be read"),
		},
		{
			name: "a manifest that disagrees",
			damage: func(t *testing.T, f *sealedFixture, _, second manifest) {
				second.Chunks.Count++
				second.Complete = false
				if err := f.onDisk().writeJSON(t.Context(), second, snapshotsDir+"/"+second.ID+manifestSuffix); err != nil {
					t.Fatal(err)
				}
			},
			want: same("2: its records need 2 chunks, and its manifest says 3", "2: its manifest says complete is false, and names 0"),
		},
		{
			name: "another Volume's snapshot",
			damage: func(t *testing.T, f *sealedFixture, first, _ manifest) {
				first.KeyID = "other"
				if err := f.onDisk().writeJSON(t.Context(), first, snapshotsDir+"/"+first.ID+manifestSuffix); err != nil {
					t.Fatal(err)
				}
			},
			want: same("1: it's of another Volume"),
		},
		{
			name: "missing checksums",
			damage: func(t *testing.T, f *sealedFixture, _, second manifest) {
				for _, file := range f.files("checksums/" + second.ID + "-*") {
					remove(t, file)
				}
			},
			want: same("2: the chunk <three> has no checksum"),
		},
		{
			name: "a missing wrapped key",
			damage: func(t *testing.T, f *sealedFixture, _, _ manifest) {
				remove(t, filepath.Join(f.dir, keysDir, f.master.ID()+".json"))
			},
			want: same(": no snapshot can be restored, as the Volume's wrapped key can't be read"),
		},
		{
			name: "a wrapped key with nothing in it",
			damage: func(t *testing.T, f *sealedFixture, _, _ manifest) {
				if err := f.onDisk().keepKey(t.Context(), wrappedKey{KeyID: f.server.keyID, MasterKeyID: f.master.ID()}); err != nil {
					t.Fatal(err)
				}
			},
			want: same(": no snapshot can be restored with "),
		},
		{
			name: "a damaged wrapped key",
			damage: func(t *testing.T, f *sealedFixture, _, _ manifest) {
				w := wrappedKey{KeyID: f.server.keyID, MasterKeyID: f.master.ID(), Wrapped: flip(slices.Clone(f.server.wrapped))}
				if err := f.onDisk().keepKey(t.Context(), w); err != nil {
					t.Fatal(err)
				}
			},
			want: levels{key: []string{": no snapshot can be restored with "}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, first, second := twoSnapshots(t)
			tt.damage(t, f, first, second)
			names := []string{"1: ", first.ID + ": ", "2: ", second.ID + ": "}
			for _, c := range []string{"one", "two", "three"} {
				name, _ := f.chunkOfContent(c)
				names = append(names, "<"+c+">", name)
			}
			for level, want := range map[string]struct {
				cfg  VerifyConfig
				want []string
			}{
				"by default":   {VerifyConfig{}, tt.want.plain},
				"reading":      {VerifyConfig{Read: true}, tt.want.read},
				"with the key": {VerifyConfig{Master: &f.master}, tt.want.key},
			} {
				problems, _, err := verify(t, f.reader(), want.cfg)
				if (len(want.want) > 0) != errors.Is(err, ErrProblems) || (len(want.want) == 0 && err != nil) {
					t.Errorf("%s: err = %v", level, err)
				}
				var texts []string
				for _, w := range want.want {
					texts = append(texts, strings.NewReplacer(names...).Replace(w))
				}
				t.Run(level, func(t *testing.T) { wantProblems(t, problems, texts...) })
			}
		})
	}
}

func (f *fixture) onDisk() *writer {
	d := &folder{dir: f.dir}
	return &writer{store: d, folder: d, where: f.dir, log: slog.New(slog.DiscardHandler)}
}

// rewriteRecords leaves out the records that drop picks, and has the
// manifest agree, as if the server had never given them.
func (f *fixture) rewriteRecords(m manifest, drop func(recordRef) bool) {
	f.t.Helper()
	d := f.onDisk()
	file, refs, _, err := d.records(f.t.Context(), m)
	if err != nil {
		f.t.Fatal(err)
	}
	refs = slices.DeleteFunc(refs, drop)
	var b strings.Builder
	m.Records, err = writeRecords(f.t.Context(), &b, refs)
	_ = file.Close()
	if err != nil {
		f.t.Fatal(err)
	}
	// Its chunks are counted from what's left.
	if err := d.writeBytes(f.t.Context(), []byte(b.String()), snapshotsDir+"/"+m.ID+recordsSuffix); err != nil {
		f.t.Fatal(err)
	}
	file, _, chunks, err := d.records(f.t.Context(), m)
	if err != nil {
		f.t.Fatal(err)
	}
	_ = file.Close()
	m.Chunks.Count = len(chunks)
	if err := d.writeJSON(f.t.Context(), m, snapshotsDir+"/"+m.ID+manifestSuffix); err != nil {
		f.t.Fatal(err)
	}
}

func TestVerifyKnownMissingChunks(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one", "two")
	name, _ := f.chunkOfContent("two")
	sum := f.cipher.chunkName(sha256.Sum256([]byte("two")))
	sealed := f.server.chunks[sum]
	delete(f.server.chunks, sum)
	if err := f.run(); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("err = %v", err)
	}
	problems, _, err := verify(t, f.reader(), VerifyConfig{Master: &f.master})
	if !errors.Is(err, ErrProblems) {
		t.Errorf("err = %v", err)
	}
	wantProblems(t, problems, "the chunk "+name+" is missing, as it was when the snapshot was taken")

	// Once a later run has it, the earlier snapshot can be restored too.
	f.server.chunks[sum] = sealed
	f.mustRun()
	if problems, _, err := verify(t, f.reader(), VerifyConfig{Read: true, Master: &f.master}); err != nil {
		t.Errorf("%v: %q", err, problems)
	}
}

func TestVerifyNeedsTheNewestMasterKey(t *testing.T) {
	f := newSealedFixture(t)
	old := f.master
	f.mustRun()
	rotated := newMaster(t)
	f.wrapBy(rotated)
	f.mustRun()
	if problems, _, err := verify(t, f.reader(), VerifyConfig{Master: &rotated}); err != nil {
		t.Errorf("%v: %q", err, problems)
	}
	stray := newMaster(t)
	for _, k := range []MasterKey{old, stray} {
		_, _, err := verify(t, f.reader(), VerifyConfig{Master: &k})
		if err == nil || errors.Is(err, ErrProblems) || !strings.Contains(err.Error(), rotated.ID()) || !strings.Contains(err.Error(), k.ID()) {
			t.Errorf("err = %v, want one naming %s and %s", err, rotated.ID(), k.ID())
		}
	}
}

func TestVerifyNeedsASnapshot(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one")
	f.stopped()
	if _, _, err := verify(t, f.reader(), VerifyConfig{}); err == nil || !strings.Contains(err.Error(), "no finished snapshot") {
		t.Errorf("err = %v", err)
	}
	f.mustRun()
	if _, _, err := verify(t, f.reader(), VerifyConfig{Snapshot: "20200101T000000Z"}); err == nil || !strings.Contains(err.Error(), "no snapshot 20200101T000000Z") {
		t.Errorf("err = %v", err)
	}
	// A damaged one that's named, and not the others.
	for _, id := range []string{"20990101T000000Z", "20990102T000000Z"} {
		if err := os.WriteFile(filepath.Join(f.dir, snapshotsDir, id+manifestSuffix), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	problems, done, err := verify(t, f.reader(), VerifyConfig{Snapshot: "20990101T000000Z"})
	if !errors.Is(err, ErrProblems) || done.Snapshots != 1 {
		t.Errorf("%+v, %v", done, err)
	}
	wantProblems(t, problems, "20990101T000000Z: its manifest can't be read")
}

// TestVerifyWhileASnapshotIsPruned removes a snapshot, then a chunk only it
// needs, as the chunks are read.
func TestVerifyWhileASnapshotIsPruned(t *testing.T) {
	for _, pruned := range []bool{true, false} {
		t.Run(fmt.Sprintf("the snapshot too: %t", pruned), func(t *testing.T) {
			f, first, _ := twoSnapshots(t)
			name, file := f.chunkOfContent("two")
			r := f.reader()
			r.files = openHook{FS: r.files, before: func(opened string) {
				if !strings.HasSuffix(opened, name) {
					return
				}
				if pruned {
					if err := os.Remove(filepath.Join(f.dir, snapshotsDir, first.ID+manifestSuffix)); err != nil {
						t.Error(err)
					}
				}
				if err := os.Remove(file); err != nil {
					t.Error(err)
				}
			}}
			problems, _, err := verify(t, r, VerifyConfig{Read: true})
			if !errors.Is(err, ErrProblems) {
				t.Errorf("err = %v", err)
			}
			want := "the chunk " + name + " went while the Backup was being checked"
			if pruned {
				want = "it was removed while the Backup was being checked"
			}
			wantProblems(t, problems, first.ID+": "+want)
		})
	}
}

// TestVerifyReportsARemovedSnapshotOnce removes a snapshot that lacks a chunk
// and has a damaged one, so that each phase finds something wrong with it.
func TestVerifyReportsARemovedSnapshotOnce(t *testing.T) {
	f, first, second := twoSnapshots(t)
	_, missing := f.chunkOfContent("two")
	if err := os.Remove(missing); err != nil {
		t.Fatal(err)
	}
	name, damaged := f.chunkOfContent("one")
	if err := os.WriteFile(damaged, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := f.reader()
	r.files = openHook{FS: r.files, before: func(opened string) {
		if strings.HasSuffix(opened, first.ID+recordsSuffix) {
			if err := os.Remove(filepath.Join(f.dir, snapshotsDir, first.ID+manifestSuffix)); err != nil {
				t.Error(err)
			}
		}
	}}
	problems, _, _ := verify(t, r, VerifyConfig{Read: true})
	wantProblems(t, problems, first.ID+": it was removed", second.ID+": the chunk "+name+" is damaged")
}

func TestVerifyStops(t *testing.T) {
	f, _, _ := twoSnapshots(t)
	_, file := f.chunkOfContent("one")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	// When a problem can't be reported.
	calls := 0
	_, err := f.reader().Verify(t.Context(), VerifyConfig{Report: func(Problem) error { calls++; return fs.ErrClosed }})
	if !errors.Is(err, fs.ErrClosed) || calls != 1 {
		t.Errorf("err = %v, after %d reports", err, calls)
	}
	// When it's cancelled, wherever it has got to.
	for _, at := range []string{recordsSuffix, checksumSuffix, "chunks/"} {
		ctx, cancel := context.WithCancel(t.Context())
		r := f.reader()
		r.files = openHook{FS: r.files, before: func(name string) {
			if strings.Contains(name, at) {
				cancel()
			}
		}}
		_, err := r.Verify(ctx, VerifyConfig{Read: true, Report: func(Problem) error { return nil }})
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled at %s: %v", at, err)
		}
	}
}

// TestVerifySamples checks that a sample is no larger than it should be, and
// that every record is opened.
func TestVerifySamples(t *testing.T) {
	f := newSealedFixture(t)
	var contents []string
	for i := range sampledChunks + 30 {
		contents = append(contents, fmt.Sprintf("chunk %d", i))
	}
	f.file(2, rootID, 1, "a", false, contents...)
	f.record("history 2", true, &flarefsv1.ExportedRecord{Kind: &flarefsv1.ExportedRecord_History{History: &flarefsv1.ExportedHistory{Lineage: 2}}}, nil)
	f.mustRun()
	_, done, err := verify(t, f.reader(), VerifyConfig{Master: &f.master})
	if want := (Verified{Snapshots: 1, Chunks: sampledChunks + 30, Records: 4, Opened: sampledChunks}); err != nil || done != want {
		t.Errorf("%+v, %v, want %+v", done, err, want)
	}
}

func TestBitset(t *testing.T) {
	b, other := newBitset(130), newBitset(130)
	for _, i := range []int{0, 63, 64, 129} {
		b.add(i)
	}
	other.add(1)
	b.union(other)
	if got := slices.Collect(b.all()); !slices.Equal(got, []int{0, 1, 63, 64, 129}) || b.count() != 5 || b.has(2) || !b.has(129) {
		t.Errorf("it holds %v, %d", got, b.count())
	}
	for i := range b.all() {
		if i == 1 {
			break
		}
	}
}
