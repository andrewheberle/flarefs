package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/printable"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"go.opentelemetry.io/otel/attribute"
)

// ErrLeft is a prune that couldn't delete everything it meant to, such as a
// file that's locked.
var ErrLeft = errors.New("some files couldn't be deleted, and were left")

// PruneConfig is what a prune needs.
type PruneConfig struct {
	Folder string
	// Daily and Monthly are how many days and months, up to today, each keep
	// a snapshot.
	Daily, Monthly int
	// DryRun deletes nothing, and takes no lock.
	DryRun bool
	// Report is called with each snapshot before any is deleted. An error
	// from it stops the prune.
	Report func(Planned) error
	Logger *slog.Logger

	// now and remove stand in for time.Now and os.Remove, in tests.
	now    func() time.Time
	remove func(path string) error
}

// Planned is what a prune means to do with a snapshot.
type Planned struct {
	SnapshotInfo

	// Keep is why it's kept, or empty if it's to be deleted.
	Keep string
}

// Pruned counts what a prune deleted, or would have.
type Pruned struct {
	// Kept and Deleted count snapshots.
	Kept, Deleted int
	Chunks        int
	Bytes         int64
	// Keys is how many wrapped keys of older master keys.
	Keys int
	// Left is how many files couldn't be deleted.
	Left int
}

// Any reports whether anything was deleted, or would have been.
func (p Pruned) Any() bool { return p.Deleted > 0 || p.Chunks > 0 || p.Keys > 0 || p.Bytes > 0 }

// Prune deletes the snapshots that the schedule doesn't keep, and then the
// chunks that none of the rest needs (ADR 0028). It needs no master key. A
// prune that's stopped leaves only files that the next one deletes. Its error
// wraps ErrLeft if there were files it couldn't delete. With any error, it
// returns the counts as far as it got.
func Prune(ctx context.Context, cfg PruneConfig) (_ Pruned, err error) {
	ctx, span := tracing.Start(ctx, "backup prune")
	defer tracing.End(span, &err)
	r, err := Open(ctx, cfg.Folder, cfg.Logger)
	if err != nil {
		return Pruned{}, err
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	if cfg.remove == nil {
		cfg.remove = os.Remove
	}
	p := &prune{cfg: cfg, reader: r, oldKeys: map[string]bool{}, reported: time.Now()}
	if !cfg.DryRun {
		// The run's own lock, as a run counts on the chunks it found.
		if p.backup, err = openFolder(ctx, cfg.Folder, r.id.Volume, cfg.Logger); err != nil {
			return Pruned{}, err
		}
		defer p.backup.close(ctx)
	}
	err = p.run(ctx)
	span.SetAttributes(attribute.Int("flarefs.snapshots", p.done.Deleted), attribute.Int("flarefs.chunks", p.done.Chunks), attribute.Int64("flarefs.bytes", p.done.Bytes))
	if err == nil && p.done.Left > 0 {
		err = ErrLeft
	}
	return p.done, err
}

// prune is a prune in progress.
type prune struct {
	cfg    PruneConfig
	reader *Reader
	// backup is nil in a dry run. It's always a folder on this machine.
	backup *writer

	// chunks are those the folder has, in order, and needed those that a
	// snapshot that stays needs.
	chunks []chunkName
	needed bitset
	// missing are chunks they need that the folder lacks.
	missing map[chunkName]bool
	// oldKeys are the master keys whose wrapped key it has tried to delete.
	oldKeys map[string]bool

	done     Pruned
	reported time.Time
}

func (p *prune) run(ctx context.Context) error {
	found, err := p.reader.find(ctx)
	if err != nil {
		return err
	}
	// Without its manifest, what a snapshot needs isn't known for certain.
	if len(found.unreadable) > 0 {
		u := found.unreadable[0]
		return fmt.Errorf("the manifest %s can't be read, so nothing was deleted: put it back from another copy, or delete it to give its snapshot up: %w", path.Join(snapshotsDir, printable.Line(u.name)), u.err)
	}
	if len(found.finished) == 0 {
		return errors.New("the Backup has no finished snapshot, so nothing was deleted")
	}
	staying, going, err := p.plan(found)
	if err != nil {
		return err
	}
	if p.chunks, _, err = p.reader.listChunks(ctx); err != nil {
		return err
	}
	p.needed, p.missing = newBitset(len(p.chunks)), map[chunkName]bool{}
	// Before anything is deleted, so that nothing is if one can't be read.
	for _, m := range staying {
		if err := p.need(ctx, m); err != nil {
			return fmt.Errorf("nothing was deleted: %w", err)
		}
	}
	// Keys first, as the manifests that are going say which they were.
	if err := p.keys(ctx, staying, going); err != nil {
		return err
	}
	if err := p.snapshots(ctx, staying, going); err != nil {
		return err
	}
	return p.unneeded(ctx)
}

// plan reports what's to be done with each snapshot, newest first, and
// returns the manifests of those that stay and those that go.
func (p *prune) plan(found foundSnapshots) (staying, going []manifest, err error) {
	keep := schedule(found.finished, p.cfg.now(), p.cfg.Daily, p.cfg.Monthly)
	if found.partial != nil {
		keep[found.partial.ID] = "unfinished"
	}
	all := found.all()
	slices.SortFunc(all, func(a, b manifest) int { return strings.Compare(b.ID, a.ID) })
	for _, m := range all {
		if keep[m.ID] != "" {
			staying = append(staying, m)
		} else {
			going = append(going, m)
		}
		if err := p.cfg.Report(Planned{SnapshotInfo: m.describe(), Keep: keep[m.ID]}); err != nil {
			return nil, nil, err
		}
	}
	p.done.Kept = len(staying)
	return staying, going, nil
}

// schedule returns why each finished snapshot that's kept is, by ID: it's the
// newest of one of the last days or months, in UTC, or the newest of all. In
// each, one that's incomplete counts only if none is complete. The newest
// stays whatever its age, as otherwise a Backup that stopped being taken
// would be pruned away.
func schedule(finished []manifest, now time.Time, days, months int) map[string]string {
	now = now.UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	firstDay := today.AddDate(0, 0, 1-days)
	firstMonth := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, -months, 0)

	newest := map[string]manifest{}
	offer := func(period string, m manifest) {
		if best, ok := newest[period]; !ok || (m.Complete && !best.Complete) || (m.Complete == best.Complete && m.ID > best.ID) {
			newest[period] = m
		}
	}
	for _, m := range finished {
		at := m.Started.UTC()
		offer("newest", m)
		if days > 0 && !at.Before(firstDay) {
			offer("day "+at.Format(time.DateOnly), m)
		}
		if months > 0 && !at.Before(firstMonth) {
			offer("month "+at.Format("2006-01"), m)
		}
	}
	keep := map[string]string{}
	for _, period := range slices.Sorted(maps.Keys(newest)) {
		id := newest[period].ID
		if keep[id] != "" {
			keep[id] += ", "
		}
		keep[id] += period
	}
	return keep
}

// need notes the chunks that the snapshot m needs.
func (p *prune) need(ctx context.Context, m manifest) error {
	name := path.Join(snapshotsDir, m.ID+recordsSuffix)
	file, err := p.reader.files.Open(name)
	if err != nil {
		return fmt.Errorf("opening the records of the snapshot %s: %w", m.ID, err)
	}
	defer func() { _ = file.Close() }()
	records, ok := file.(recordsFile)
	if !ok {
		return errors.New("the Backup's files can't be read at an offset")
	}
	if _, err := scanRecords(ctx, records, m.Records, func(_ recordRef, r *flarefsv1.ExportRecord) error {
		for b := range slices.Chunk(r.GetChunks(), len(chunkName{})) {
			name := chunkName(b)
			if i, found := slices.BinarySearchFunc(p.chunks, name, compareNames); found {
				p.needed.add(i)
			} else {
				p.missing[name] = true
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("reading the records of the snapshot %s: %w", m.ID, err)
	}
	return nil
}

// snapshots deletes the manifests of those going, and then every records
// file without one, which a run or a prune that was stopped leaves too. One
// that can't be deleted is still a snapshot,
// so what it needs is kept.
func (p *prune) snapshots(ctx context.Context, staying, going []manifest) error {
	for _, m := range going {
		// A partial manifest that a stopped run left would make it look
		// unfinished, so that goes first.
		gone := true
		for _, suffix := range []string{partialSuffix, manifestSuffix} {
			var err error
			if gone, err = p.delete(ctx, snapshotsDir, m.ID+suffix); err != nil {
				return err
			}
			if !gone {
				break
			}
		}
		if gone {
			p.done.Deleted++
			continue
		}
		p.done.Kept++
		staying = append(staying, m)
		if err := p.need(ctx, m); err != nil {
			return fmt.Errorf("a snapshot couldn't be deleted, so no chunks were: %w", err)
		}
	}
	if p.backup != nil {
		// So that a power cut can't bring one back without its chunks.
		if err := syncDir(p.backup.folder.path(snapshotsDir)); err != nil {
			return err
		}
	}
	files, err := fs.ReadDir(p.reader.files, snapshotsDir)
	if err != nil {
		return fmt.Errorf("listing the snapshots: %w", err)
	}
	for _, file := range files {
		id, isRecords := strings.CutSuffix(file.Name(), recordsSuffix)
		if !isRecords || slices.ContainsFunc(staying, func(m manifest) bool { return m.ID == id }) {
			continue
		}
		size := sizeOfEntry(file)
		gone, err := p.delete(ctx, snapshotsDir, file.Name())
		if err != nil {
			return err
		}
		if gone {
			p.done.Bytes += size
		}
	}
	return nil
}

// unneeded deletes the chunks that no snapshot needs, and then the checksums
// of those that are gone, also from an earlier prune. A chunk goes before its
// checksum: a run drops a checksum without a chunk by itself, but would
// replace a chunk without a checksum, which one that's locked doesn't allow.
func (p *prune) unneeded(ctx context.Context) error {
	gone := newBitset(len(p.chunks))
	for i, name := range p.chunks {
		if p.needed.has(i) {
			continue
		}
		dir, file := chunkPath(name)
		var size int64
		if info, err := fs.Stat(p.reader.files, path.Join(chunksDir, dir, file)); err == nil {
			size = info.Size()
		}
		ok, err := p.delete(ctx, chunksDir, dir, file)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		gone.add(i)
		p.done.Chunks++
		p.done.Bytes += size
		if now := time.Now(); now.Sub(p.reported) >= progressEvery {
			p.reported = now
			p.cfg.Logger.Info("deleting chunks", slog.Int("deleted", p.done.Chunks), slog.Int64("bytes", p.done.Bytes), slog.Int("left", p.done.Left))
		}
	}
	if p.backup == nil {
		return nil
	}
	return p.backup.dropSums(ctx, func(name chunkName) bool {
		i, found := slices.BinarySearchFunc(p.chunks, name, compareNames)
		return (found && gone.has(i)) || (!found && !p.missing[name])
	}, p.leave)
}

// keys deletes the wrapped keys of older master keys that only snapshots that
// are going were made under. The newest snapshot's stays even if the snapshot
// goes, as it may be the only one the operator still has. So does one that no
// manifest names, as it may be newer: a run stores the key before it writes a
// manifest.
func (p *prune) keys(ctx context.Context, staying, going []manifest) error {
	newest := ""
	last := ""
	for _, m := range slices.Concat(staying, going) {
		if m.ID > last {
			last, newest = m.ID, m.MasterKeyID
		}
	}
	files, err := fs.ReadDir(p.reader.files, keysDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("listing the wrapped keys: %w", err)
	}
	if len(wrappings(files, newest)) == 0 {
		return nil // The older ones may be all there is.
	}
	for _, m := range going {
		id := m.MasterKeyID
		if id == newest || p.oldKeys[id] || slices.ContainsFunc(staying, func(s manifest) bool { return s.MasterKeyID == id }) {
			continue
		}
		p.oldKeys[id] = true
		// A copy of a bucket can have several.
		for _, name := range wrappings(files, id) {
			gone, err := p.delete(ctx, keysDir, name)
			if err != nil {
				return err
			}
			if gone {
				p.done.Keys++
			}
		}
	}
	return nil
}

// delete deletes a file, unless it's a dry run, and reports whether it's
// gone. One that can't be deleted is left, unless the disk is failing.
func (p *prune) delete(ctx context.Context, elem ...string) (gone bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("deleting files: %w", err)
	}
	if p.backup == nil {
		return true, nil
	}
	err = p.cfg.remove(p.backup.folder.path(elem...))
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return false, p.leave(path.Join(elem...), err)
}

// leave counts a file that can't be deleted, and logs the first few. It
// returns an error if the disk is failing.
func (p *prune) leave(file string, err error) error {
	if isDiskFault(err) {
		return fmt.Errorf("deleting %s: %w", file, err)
	}
	p.done.Left++
	if p.done.Left <= missingLogged {
		// Its path in the Backup, which holds no name from the Volume.
		p.cfg.Logger.Warn("a file can't be deleted: leaving it", slog.String("backup_file", file), slog.Any("err", err))
	}
	return nil
}

// sizeOfEntry returns the size of a file that was listed, or 0 if it can't be
// told.
func sizeOfEntry(file fs.DirEntry) int64 {
	info, err := file.Info()
	if err != nil {
		return 0
	}
	return info.Size()
}
