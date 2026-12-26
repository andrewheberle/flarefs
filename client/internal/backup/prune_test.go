package backup

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// prune prunes the Backup, keeping only its newest snapshot unless change
// says otherwise, and returns why each snapshot was kept, by ID.
func (f *fixture) prune(change func(*PruneConfig)) (map[string]string, Pruned, error) {
	f.t.Helper()
	plan := map[string]string{}
	cfg := PruneConfig{
		Folder: f.dir, Logger: slog.New(slog.NewTextHandler(&f.log, nil)), now: func() time.Time { return f.clock },
		Report: func(s Planned) error { plan[s.ID] = s.Keep; return nil },
	}
	if change != nil {
		change(&cfg)
	}
	done, err := Prune(f.t.Context(), cfg)
	return plan, done, err
}

// tree returns the content of every file in the folder, by its path.
func (f *fixture) tree() map[string]string {
	f.t.Helper()
	files := map[string]string{}
	err := fs.WalkDir(os.DirFS(f.dir), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == lockFile {
			return err
		}
		b, err := os.ReadFile(filepath.Join(f.dir, filepath.FromSlash(path)))
		files[path] = string(b)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return files
}

// wantChunks checks which chunks the folder holds, and that it has the
// checksum of each, and no others.
func (f *fixture) wantChunks(contents ...string) {
	f.t.Helper()
	var got, summed, want []string
	for _, file := range f.files("chunks/*/*") {
		got = append(got, filepath.Base(file))
	}
	for _, line := range f.checksumLines() {
		if line == "" {
			continue // A file that was emptied, and couldn't be removed.
		}
		summed = append(summed, line[strings.LastIndex(line, "/")+1:])
	}
	for _, name := range namesOf(contents...) {
		want = append(want, name.String())
	}
	slices.Sort(summed)
	if !slices.Equal(got, want) || !slices.Equal(summed, want) {
		f.t.Errorf("the folder has the chunks %q, and the checksums of %q, want those of %q", got, summed, contents)
	}
}

func TestSchedule(t *testing.T) {
	now := time.Date(2027, 3, 31, 12, 0, 0, 0, time.UTC)
	snapshot := func(at string, complete bool) manifest {
		started, err := time.Parse("2006-01-02 15:04", at)
		if err != nil {
			t.Fatal(err)
		}
		return manifest{ID: started.Format(idLayout), Started: started, Complete: complete}
	}
	var daily []manifest
	for at := now.AddDate(-2, 0, 0); !at.After(now); at = at.AddDate(0, 0, 1) {
		daily = append(daily, manifest{ID: at.Format(idLayout), Started: at, Complete: true})
	}
	for _, tt := range []struct {
		name         string
		finished     []manifest
		days, months int
		// want are the days and times of those kept.
		want []string
	}{
		{name: "none"},
		{
			name: "the newest of each day", days: 2,
			finished: []manifest{snapshot("2027-03-29 23:59", true), snapshot("2027-03-30 00:00", true), snapshot("2027-03-30 23:59", true), snapshot("2027-03-31 01:00", true)},
			want:     []string{"0330T2359", "0331T0100"},
		},
		{
			name: "the newest of each month", months: 2,
			finished: []manifest{snapshot("2027-01-31 23:59", true), snapshot("2027-02-01 00:00", true), snapshot("2027-02-28 23:59", true), snapshot("2027-03-02 01:00", true)},
			want:     []string{"0228T2359", "0302T0100"},
		},
		{
			name: "a complete one over a newer incomplete one", days: 3,
			finished: []manifest{snapshot("2027-03-30 01:00", true), snapshot("2027-03-30 02:00", false), snapshot("2027-03-31 01:00", false), snapshot("2027-03-31 02:00", false)},
			want:     []string{"0330T0100", "0331T0200"},
		},
		{
			name: "the newest complete one, however old", days: 30, months: 12,
			finished: []manifest{snapshot("2020-01-01 01:00", true), snapshot("2020-01-02 01:00", true), snapshot("2020-01-03 01:00", false)},
			want:     []string{"0102T0100"},
		},
		{
			name: "the newest, if none is complete", days: 30,
			finished: []manifest{snapshot("2020-01-01 01:00", false), snapshot("2020-01-02 01:00", false)},
			want:     []string{"0102T0100"},
		},
		{
			name: "one from a clock that was ahead", days: 1,
			finished: []manifest{snapshot("2027-03-31 01:00", true), snapshot("2027-04-02 01:00", true)},
			want:     []string{"0331T0100", "0402T0100"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, id := range slices.Sorted(maps.Keys(schedule(tt.finished, now, tt.days, tt.months))) {
				got = append(got, id[4:13])
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("it keeps %q, want %q", got, tt.want)
			}
		})
	}

	// Two years of daily ones: 30 days to the 2nd of March, and the last of
	// each of the 11 months before March.
	keep := schedule(daily, now, 30, 12)
	if len(keep) != 41 {
		t.Errorf("it keeps %d of the daily ones, want 41: %q", len(keep), slices.Sorted(maps.Keys(keep)))
	}
	for _, id := range []string{"20270302T120000Z", "20270228T120000Z", "20260430T120000Z"} {
		if keep[id] == "" {
			t.Errorf("it doesn't keep %s", id)
		}
	}
	if got := keep["20270331T120000Z"]; got != "day 2027-03-31, month 2027-03, newest" {
		t.Errorf("it keeps the newest for %q", got)
	}
}

func TestPrune(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one", "two")
	first := f.mustRun()
	f.file(2, rootID, 2, "a", false, "one", "three")
	f.mustRun()
	f.file(2, rootID, 3, "a", false, "one", "four")
	last := f.mustRun()

	// Three days, which the default schedule keeps.
	before := f.tree()
	plan, done, err := f.prune(func(c *PruneConfig) { c.Daily = 30 })
	if err != nil || done != (Pruned{Kept: 3}) || plan[first.ID] != "day 2027-01-03" {
		t.Errorf("%q, %+v, %v", plan, done, err)
	}
	if !maps.Equal(f.tree(), before) {
		t.Error("it changed a folder with nothing to prune")
	}

	_, want, err := f.prune(func(c *PruneConfig) { c.DryRun = true })
	if err != nil || want.Kept != 1 || want.Deleted != 2 || want.Chunks != 2 {
		t.Errorf("the dry run gave %+v, %v", want, err)
	}
	if !maps.Equal(f.tree(), before) {
		t.Error("the dry run changed the folder")
	}
	plan, done, err = f.prune(nil)
	if err != nil || done != want {
		t.Errorf("%+v, %v, want %+v as the dry run said", done, err, want)
	}
	if len(plan) != 3 || plan[last.ID] != "newest" || plan[first.ID] != "" {
		t.Errorf("the plan was %q", plan)
	}
	var size int64
	for _, b := range before {
		size += int64(len(b))
	}
	for _, b := range f.tree() {
		size -= int64(len(b))
	}
	// The rest is manifests and lines of checksums.
	if done.Bytes <= 0 || done.Bytes >= size {
		t.Errorf("it says it freed %d bytes, of %d", done.Bytes, size)
	}
	if got := f.files("snapshots/*"); len(got) != 2 {
		t.Errorf("snapshots/ holds %q", got)
	}
	if got := len(f.files("chunks/*/*")); got != 2 || len(f.checksumLines()) != 2 {
		t.Errorf("there are %d chunks, and the checksums %q", got, f.checksumLines())
	}

	// What's kept is whole, restores, and is what the next run builds on.
	if problems, _, err := verify(t, f.reader(), VerifyConfig{Read: true, Master: &f.master}); err != nil {
		t.Errorf("%v: %q", err, problems)
	}
	if got := content(t, f.open(""), "a"); got != "onefour" {
		t.Errorf("the file holds %q", got)
	}
	f.server.took()
	f.file(3, rootID, 1, "b", false, "two")
	if m := f.mustRun(); m.Full || m.Chunks.Added != 1 {
		t.Errorf("the next run took %+v", m)
	}
	if got := content(t, f.open(""), "b"); got != "two" {
		t.Errorf("the new file holds %q", got)
	}
}

func TestPruneKeepsAnUnfinishedSnapshot(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one")
	f.mustRun()
	f.server.save("a", 2, "two")
	f.mustRun()
	f.server.save("b", 1, "three", "four")
	f.server.took()
	f.interrupt()
	_, fetched := f.server.took()
	keys := f.files("keys/*")
	if err := f.onDisk().keepKey(t.Context(), wrappedKey{KeyID: f.server.keyID, MasterKeyID: "newer"}); err != nil {
		t.Fatal(err)
	}

	plan, done, err := f.prune(nil)
	if err != nil || done.Kept != 2 || done.Deleted != 1 || done.Chunks != 1 {
		t.Errorf("%q, %+v, %v", plan, done, err)
	}
	if !slices.Contains(slices.Collect(maps.Values(plan)), "unfinished") {
		t.Errorf("the plan was %q", plan)
	}
	if got := f.files("keys/*"); len(got) != len(keys)+1 {
		t.Errorf("it deleted a key: %q", got)
	}
	// The next run goes on from there, without what was fetched already.
	f.mustRun()
	_, rest := f.server.took()
	if all := append(fetched, rest...); len(fetched) == 0 || len(rest) == 0 || len(all) != 2 {
		t.Errorf("it fetched %d chunks, then %d, want 2 in all", len(fetched), len(rest))
	}
	f.wantChunks("two", "three", "four")
}

// TestPruneLeavesLockedFiles has the folder refuse to delete some files.
func TestPruneLeavesLockedFiles(t *testing.T) {
	setUp := func(t *testing.T) (f *fixture, first manifest) {
		t.Helper()
		f = newFixture(t)
		f.server.save("a", 1, "one", "two")
		first = f.mustRun()
		f.server.save("a", 2, "three")
		f.mustRun()
		return f, first
	}
	locked := func(file string) func(*PruneConfig) {
		return func(c *PruneConfig) {
			c.remove = func(path string) error {
				if strings.HasSuffix(path, file) {
					return &fs.PathError{Op: "remove", Path: path, Err: fs.ErrPermission}
				}
				return os.Remove(path)
			}
		}
	}
	// unlocked checks that the next prune, with nothing locked, finishes it.
	unlocked := func(t *testing.T, f *fixture) {
		t.Helper()
		if _, done, err := f.prune(nil); err != nil || done.Left != 0 {
			t.Errorf("once it's unlocked: %+v, %v", done, err)
		}
		f.wantChunks("three")
		if got := f.files("snapshots/*"); len(got) != 2 {
			t.Errorf("snapshots/ holds %q", got)
		}
	}
	t.Run("a chunk", func(t *testing.T) {
		f, _ := setUp(t)
		name, _ := chunkOf("two")
		_, done, err := f.prune(locked(name.String()))
		if !errors.Is(err, ErrLeft) || done.Deleted != 1 || done.Chunks != 1 || done.Left != 1 {
			t.Errorf("%+v, %v", done, err)
		}
		if !strings.Contains(f.log.String(), name.String()) {
			t.Errorf("it didn't name the chunk: %s", f.log.String())
		}
		// Its checksum stays, so a run that needs it again needn't copy it.
		f.wantChunks("two", "three")
		unlocked(t, f)
	})
	t.Run("a snapshot", func(t *testing.T) {
		f, first := setUp(t)
		_, done, err := f.prune(locked(first.ID + manifestSuffix))
		if !errors.Is(err, ErrLeft) || done != (Pruned{Kept: 2, Left: 1}) {
			t.Errorf("%+v, %v", done, err)
		}
		f.wantChunks("one", "two", "three")
		f.wantSnapshot(first, []string{"file a", "list a 1"}, "one", "two")
		unlocked(t, f)
	})
	t.Run("a snapshot's records", func(t *testing.T) {
		f, first := setUp(t)
		_, done, err := f.prune(locked(first.ID + recordsSuffix))
		if !errors.Is(err, ErrLeft) || done.Deleted != 1 || done.Chunks != 2 || done.Left != 1 {
			t.Errorf("%+v, %v", done, err)
		}
		f.wantChunks("three")
		unlocked(t, f)
	})
	t.Run("checksums", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can write to a read-only file")
		}
		f, first := setUp(t)
		files := f.files("checksums/*")
		file := files[slices.IndexFunc(files, func(s string) bool { return strings.Contains(s, first.ID) })]
		if err := os.Chmod(file, 0o400); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, done, err := f.prune(nil); !errors.Is(err, ErrLeft) || done.Left != 1 {
				t.Errorf("%+v, %v", done, err)
			}
			if got := f.files("checksums/*"); !slices.Equal(got, files) {
				t.Errorf("checksums/ holds %q, want %q", got, files)
			}
		}
		if err := os.Chmod(file, 0o600); err != nil { //nolint:gosec // as the run wrote it.
			t.Fatal(err)
		}
		unlocked(t, f)
	})
	t.Run("a folder of checksums", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs a folder that can't be written to")
		}
		f, first := setUp(t)
		dir := filepath.Join(f.dir, checksumsDir)
		if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // a folder needs it.
			t.Fatal(err)
		}
		writable := func() {
			if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // as above.
				t.Error(err)
			}
		}
		t.Cleanup(writable)
		// The old snapshot's file is emptied, and can't be removed. Each prune
		// says so, and a run goes on regardless.
		for range 2 {
			if _, done, err := f.prune(nil); !errors.Is(err, ErrLeft) || done.Left != 1 {
				t.Errorf("%+v, %v", done, err)
			}
			f.wantChunks("three")
		}
		f.mustRun()
		if got := f.files("checksums/" + first.ID + "-*"); len(got) != 1 {
			t.Errorf("the old checksums are %q", got)
		}
		writable()
		unlocked(t, f)
		if got := f.files("checksums/*"); len(got) != 1 {
			t.Errorf("checksums/ holds %q", got)
		}
	})
	t.Run("a failing disk", func(t *testing.T) {
		if !isDiskFault(syscall.EIO) {
			t.Skip("Windows has other errors for it")
		}
		f, _ := setUp(t)
		_, done, err := f.prune(func(c *PruneConfig) { c.remove = func(string) error { return syscall.EIO } })
		if !errors.Is(err, syscall.EIO) || errors.Is(err, ErrLeft) || done.Chunks != 0 {
			t.Errorf("%+v, %v", done, err)
		}
	})
}

func TestPruneKeys(t *testing.T) {
	f := newSealedFixture(t)
	old := f.master
	first := f.mustRun()
	f.master = newMaster(t)
	f.wrapBy(f.master)
	f.mustRun()
	has := func(k MasterKey) bool { return len(f.files("keys/"+k.ID()+".json")) == 1 }

	if _, done, err := f.prune(func(c *PruneConfig) { c.Daily = 30 }); err != nil || done.Keys != 0 || !has(old) || !has(f.master) {
		t.Errorf("with a snapshot of each: %+v, %v", done, err)
	}
	if plan, done, err := f.prune(nil); err != nil || done.Keys != 1 || has(old) || !has(f.master) || plan[first.ID] != "" {
		t.Errorf("without the old one's: %+v, %v", done, err)
	}
	f.open("")
}

// TestPruneKeepsTheNewestKey has the master key change, and the only snapshot
// made under the new one be incomplete, so that it goes.
func TestPruneKeepsTheNewestKey(t *testing.T) {
	f := newSealedFixture(t)
	f.file(2, rootID, 1, "a", false, "one")
	complete := f.mustRun()
	old := f.master
	f.master = newMaster(t)
	f.wrapBy(f.master)
	f.file(2, rootID, 2, "a", false, "two")
	delete(f.server.chunks, f.cipher.chunkName(sha256.Sum256([]byte("two"))))
	if err := f.run(); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("err = %v", err)
	}
	// Twice, as no manifest names it after the first.
	for i := range 2 {
		plan, done, err := f.prune(nil)
		if err != nil || done.Keys != 0 || done.Deleted != 1-i || plan[complete.ID] != "newest" {
			t.Errorf("%q, %+v, %v", plan, done, err)
		}
		for _, k := range []MasterKey{old, f.master} {
			s, err := f.reader().Snapshot(t.Context(), "", k)
			if err != nil {
				t.Fatalf("after %d prunes: %v", i+1, err)
			}
			_ = s.Close()
		}
	}
}

// TestPruneKeepsOldKeysWithoutTheNewest has the newest one's file missing.
func TestPruneKeepsOldKeysWithoutTheNewest(t *testing.T) {
	f := newSealedFixture(t)
	f.mustRun()
	f.master = newMaster(t)
	f.wrapBy(f.master)
	f.mustRun()
	if err := os.Remove(filepath.Join(f.dir, keysDir, f.master.ID()+".json")); err != nil {
		t.Fatal(err)
	}
	if _, done, err := f.prune(nil); err != nil || done.Keys != 0 || len(f.files("keys/*")) != 1 {
		t.Errorf("%+v, %v, and the keys are %q", done, err, f.files("keys/*"))
	}
}

// TestPruneCleansUp has a folder with what a run or a prune that was stopped
// leaves.
func TestPruneCleansUp(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one", "two")
	f.mustRun()
	d := f.onDisk()
	stray, sealed := chunkOf("stray")
	if err := d.writeChunk(t.Context(), checksum{name: stray}, sealed); err != nil {
		t.Fatal(err)
	}
	gone, _ := chunkOf("gone")
	if err := d.addSums(t.Context(), "20260101T000000Z", []checksum{{name: gone}, {name: stray}}); err != nil {
		t.Fatal(err)
	}
	if err := d.writeBytes(t.Context(), []byte("records"), snapshotsDir+"/"+"20260101T000000Z"+recordsSuffix); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(f.dir, chunksDir, "README")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, done, err := f.prune(nil)
	if want := (Pruned{Kept: 1, Chunks: 1, Bytes: int64(len("records") + len(sealed))}); err != nil || done != want {
		t.Errorf("%+v, %v, want %+v", done, err, want)
	}
	f.wantChunks("one", "two")
	if got := f.files("snapshots/*"); len(got) != 2 {
		t.Errorf("snapshots/ holds %q", got)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("it deleted a file that isn't a chunk: %v", err)
	}

	// A chunk that's needed and missing keeps its checksum, for a copy of it
	// that's put back.
	lines := f.checksumLines()
	if err := os.Remove(f.chunkFile("one")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.prune(nil); err != nil || !slices.Equal(f.checksumLines(), lines) {
		t.Errorf("%v, and the checksums are %q", err, f.checksumLines())
	}
}

func TestPruneDeletesNothingUnlessSure(t *testing.T) {
	for _, tt := range []struct {
		name   string
		damage func(t *testing.T, f *fixture, first, last manifest)
		want   string
	}{
		{
			name: "a manifest that can't be read",
			damage: func(t *testing.T, f *fixture, first, _ manifest) {
				if err := os.WriteFile(filepath.Join(f.dir, snapshotsDir, first.ID+manifestSuffix), []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			want: "can't be read, so nothing was deleted",
		},
		{
			name: "records that can't be read",
			damage: func(t *testing.T, f *fixture, _, last manifest) {
				if err := os.Truncate(filepath.Join(f.dir, snapshotsDir, last.ID+recordsSuffix), 40); err != nil {
					t.Fatal(err)
				}
			},
			want: "nothing was deleted: reading the records",
		},
		{
			name: "records that are missing",
			damage: func(t *testing.T, f *fixture, _, last manifest) {
				if err := os.Remove(filepath.Join(f.dir, snapshotsDir, last.ID+recordsSuffix)); err != nil {
					t.Fatal(err)
				}
			},
			want: "nothing was deleted: opening the records",
		},
		{
			name: "no manifests",
			damage: func(t *testing.T, f *fixture, _, _ manifest) {
				for _, file := range f.files("snapshots/*.json") {
					if err := os.Remove(file); err != nil {
						t.Fatal(err)
					}
				}
			},
			want: "no finished snapshot",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.server.save("a", 1, "one")
			first := f.mustRun()
			f.server.save("a", 2, "two")
			last := f.mustRun()
			tt.damage(t, f, first, last)
			before := f.tree()
			_, done, err := f.prune(nil)
			if err == nil || errors.Is(err, ErrLeft) || !strings.Contains(err.Error(), tt.want) || done.Deleted+done.Chunks != 0 {
				t.Errorf("%+v, %v, want %q", done, err, tt.want)
			}
			if !maps.Equal(f.tree(), before) {
				t.Error("it changed the folder")
			}
		})
	}
}

func TestPruneStops(t *testing.T) {
	f := newFixture(t)
	f.server.save("a", 1, "one")
	f.mustRun()
	f.server.save("a", 2, "two")
	f.mustRun()
	before := f.tree()
	if _, _, err := f.prune(func(c *PruneConfig) { c.Report = func(Planned) error { return fs.ErrClosed } }); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("when a snapshot can't be reported: %v", err)
	}
	if !maps.Equal(f.tree(), before) {
		t.Error("it changed the folder")
	}

	// Cancelled once the old snapshot has gone. The next one finishes it.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := Prune(ctx, PruneConfig{
		Folder: f.dir, Logger: f.cfg.Logger, Report: func(Planned) error { return nil },
		remove: func(path string) error {
			if strings.HasSuffix(path, recordsSuffix) {
				cancel()
			}
			return os.Remove(path)
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("when cancelled: %v", err)
	}
	f.wantChunks("one", "two")
	if _, done, err := f.prune(nil); err != nil || done.Chunks != 1 {
		t.Errorf("after that: %+v, %v", done, err)
	}
	f.wantChunks("two")

	// Cancelled at the last file there is to delete, or the only one.
	for _, at := range []string{"records", "key"} {
		g := newSealedFixture(t)
		g.mustRun()
		if at == "records" {
			if err := g.onDisk().writeBytes(t.Context(), nil, snapshotsDir+"/"+"20260101T000000Z"+recordsSuffix); err != nil {
				t.Fatal(err)
			}
			if err := g.onDisk().writeBytes(t.Context(), nil, snapshotsDir+"/"+"20260102T000000Z"+recordsSuffix); err != nil {
				t.Fatal(err)
			}
		} else {
			g.wrapBy(newMaster(t))
			g.mustRun()
		}
		ctx, cancel := context.WithCancel(t.Context())
		removed := 0
		_, err := Prune(ctx, PruneConfig{
			Folder: g.dir, Logger: g.cfg.Logger, Report: func(Planned) error { return nil },
			remove: func(path string) error { removed++; cancel(); return os.Remove(path) },
		})
		cancel()
		if !errors.Is(err, context.Canceled) || removed != 1 {
			t.Errorf("cancelled at the first of the %s: %v, after %d were removed", at, err, removed)
		}
	}
	for _, done := range []Pruned{{Deleted: 1}, {Chunks: 1}, {Keys: 1}, {Bytes: 1}} {
		if !done.Any() {
			t.Errorf("%+v deleted nothing", done)
		}
	}
	if (Pruned{Kept: 1, Left: 1}).Any() {
		t.Error("keeping and leaving count as deleting")
	}

	// While a run has the folder, only a dry run works.
	f.lockReadOnly()
	if _, _, err := f.prune(nil); !errors.Is(err, errInUse) {
		t.Errorf("during a run: %v", err)
	}
	if _, done, err := f.prune(func(c *PruneConfig) { c.DryRun = true }); err != nil || done.Kept != 1 {
		t.Errorf("a dry run during a run: %+v, %v", done, err)
	}
	if _, _, err := f.prune(func(c *PruneConfig) { c.Folder = t.TempDir() }); err == nil || !strings.Contains(err.Error(), "isn't a Backup") {
		t.Errorf("a folder that isn't a Backup: %v", err)
	}
}
