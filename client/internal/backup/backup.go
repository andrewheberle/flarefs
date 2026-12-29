// Package backup takes Backups: copies of a Volume kept in a folder or an
// S3-compatible bucket outside the Cloudflare account, still encrypted (ADR
// 0028).
//
// A run reads the Volume's export, which is sealed records, and merges it
// into the last snapshot's. It then downloads the chunks the records name
// that the folder lacks. It never has the master key, so it can't read what
// it copies.
//
// A Reader reads a Backup, and with the master key opens its snapshots,
// whose files can be restored to a folder.
package backup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path"
	"slices"
	"sync"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// ErrIncomplete is a run that finished its snapshot without some of the
// chunks it needs. The next run tries them again.
var ErrIncomplete = errors.New("the snapshot is incomplete")

// errTooOld is a snapshot the server may no longer keep every chunk of.
var errTooOld = errors.New("the snapshot's chunks took over 29 days to copy, and the server may soon delete some: run it again, which starts a new snapshot and keeps the chunks copied so far")

const (
	// keptFor is how long after its export started a snapshot's chunks can
	// be copied: a day less than the server keeps them (ADR 0022).
	keptFor = 29 * 24 * time.Hour
	// lockedFor is how long the bucket lock keeps a new chunk (ADR 0030),
	// so the longest Backups should be apart.
	lockedFor = 7 * 24 * time.Hour

	// sumsEvery is how many chunks are copied before their checksums are
	// written, and sumsAfter how long they wait at most. A run that's
	// killed copies the chunks since again.
	sumsEvery = 4096
	sumsAfter = time.Minute

	// lastSums is how long a run that's stopped takes at most to write them.
	lastSums = 30 * time.Second

	progressEvery = 5 * time.Minute
	// missingLogged is how many missing chunks a run logs one by one.
	missingLogged = 10
)

// Config is what a run needs.
type Config struct {
	Server *url.URL
	Volume string
	// ServiceKey is a service account's, with the backup scope.
	ServiceKey string
	// Folder is where the Backup is kept. It has to exist.
	Folder string
	// Bucket is where it's kept instead, unless it's nil.
	Bucket *Bucket
	// Concurrency is how many chunks are downloaded at once.
	Concurrency int
	// Rate limits downloads, in bytes a second. 0 doesn't.
	Rate uint64
	// Full asks for a full export, rather than what changed since the last
	// snapshot.
	Full   bool
	Logger *slog.Logger

	// now is the clock; nil means time.Now.
	now func() time.Time
	// client overrides the timings of requests, or their transport, in tests.
	client func(*client)
	// store stands in for the bucket, and locks for its lock's times.
	store store
	locks *lockTimes
}

// run is a run in progress.
type run struct {
	cfg    Config
	log    *slog.Logger
	now    func() time.Time
	client *client
	backup *writer
	// id names what the run writes.
	id string
}

// Run takes a Backup, or finishes one that was interrupted. Its error wraps
// ErrIncomplete if the snapshot lacks chunks, and ErrRefused if the server
// refused the service key.
func Run(ctx context.Context, cfg Config) error {
	if cfg.Concurrency < 1 {
		return fmt.Errorf("the concurrency must be at least 1, not %d", cfg.Concurrency)
	}
	r := &run{cfg: cfg, log: cfg.Logger, now: cfg.now}
	if r.now == nil {
		r.now = time.Now
	}
	var err error
	var closeClient func()
	if r.client, closeClient, err = newClient(cfg.Server, cfg.Volume, cfg.ServiceKey, cfg.Concurrency, cfg.Logger); err != nil {
		return err
	}
	defer closeClient()
	r.client.limit = newLimiter(cfg.Rate)
	if cfg.client != nil {
		cfg.client(r.client)
	}

	r.log.Info("taking a Backup", slog.String("server", cfg.Server.String()), slog.String("volume", cfg.Volume))

	var running context.Context
	if r.backup, running, err = openWriter(ctx, cfg); err != nil {
		return err
	}
	defer r.backup.close(ctx)
	err = r.run(running)
	if err != nil && ctx.Err() == nil && running.Err() != nil {
		// Why the lock was lost, rather than that it stopped the run.
		return context.Cause(running) //nolint:wrapcheck // it says what happened.
	}
	return err
}

// openWriter opens the Backup that cfg names. The context it returns ends if
// the run has to stop.
func openWriter(ctx context.Context, cfg Config) (*writer, context.Context, error) {
	if cfg.Bucket == nil {
		w, err := openFolder(ctx, cfg.Folder, cfg.Volume, cfg.Logger)
		return w, ctx, err
	}
	s, times := cfg.store, bucketLockTimes
	if s == nil {
		var err error
		if s, err = newBucket(*cfg.Bucket, cfg.Concurrency, cfg.Logger); err != nil {
			return nil, nil, err
		}
	}
	if cfg.locks != nil {
		times = *cfg.locks
	}
	return openInBucket(ctx, s, *cfg.Bucket, cfg.Volume, times, cfg.Concurrency, cfg.Logger)
}

func (r *run) run(ctx context.Context) error {
	if id := r.backup.id; id != nil && id.Server != r.cfg.Server.String() {
		r.log.Warn("the Backup's snapshots came from another address: going on, as the Volume's key says whether it's the same Volume",
			slog.String("was", id.Server), slog.String("server", r.cfg.Server.String()))
	}
	finished, partial, err := r.backup.snapshots(ctx)
	if err != nil {
		return err
	}
	r.warnIfBehind(finished)
	r.id = r.newID(finished, partial)
	r.backup.run = r.id

	var last *manifest
	if len(finished) > 0 {
		last = &finished[len(finished)-1]
	}
	if partial != nil {
		chunks, ok, err := r.resume(ctx, partial)
		if err != nil {
			return err
		}
		if ok {
			return r.finish(ctx, *partial, last, chunks)
		}
		// Its chunks stay, so a new snapshot copies only the others.
		for _, suffix := range []string{partialSuffix, recordsSuffix} {
			if err := r.backup.remove(ctx, path.Join(snapshotsDir, partial.ID+suffix)); err != nil {
				return err
			}
		}
	}
	m, chunks, err := r.snapshot(ctx, last)
	if err != nil {
		return err
	}
	return r.finish(ctx, m, last, chunks)
}

// warnIfBehind logs a warning if the last complete snapshot is older than
// the bucket lock covers.
func (r *run) warnIfBehind(finished []manifest) {
	if len(finished) == 0 {
		return
	}
	at := finished[0].Started
	message := "the Backup has no complete snapshot"
	for _, m := range finished {
		if m.Complete {
			at, message = m.Started, "the last complete snapshot is old"
		}
	}
	if age := r.now().Sub(at); age > lockedFor {
		r.log.Warn(message+": the bucket lock keeps a new chunk for only 7 days, so take a Backup at least that often",
			slog.Time("since", at), slog.Duration("age", age.Round(time.Minute)))
	}
}

// newID returns an ID for what this run writes, later than every snapshot's
// even if the clock went back.
func (r *run) newID(finished []manifest, partial *manifest) string {
	newest := ""
	if len(finished) > 0 {
		newest = finished[len(finished)-1].ID
	}
	if partial != nil {
		newest = max(newest, partial.ID)
	}
	at := r.now().UTC()
	if last, err := time.Parse(idLayout, newest); err == nil && !at.Truncate(time.Second).After(last) {
		at = last.Add(time.Second)
	}
	return at.Format(idLayout)
}

// resume returns the chunks the interrupted snapshot m needs, and whether
// it can still be finished. It also keeps the Volume's key as it's wrapped
// now: the master key may have changed since the export, and once a run
// succeeds, the operator may throw the old one away.
func (r *run) resume(ctx context.Context, m *manifest) ([]chunkName, bool, error) {
	log := r.log.With(slog.String("snapshot", m.ID))
	if r.cfg.Full {
		log.Info("leaving an interrupted snapshot for a full export")
		return nil, false, nil
	}
	if r.now().Sub(m.Started) >= keptFor {
		log.Warn("an interrupted snapshot is over 29 days old: starting a new one")
		return nil, false, nil
	}
	file, _, chunks, err := r.backup.records(ctx, *m)
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if errors.Is(err, errStore) {
		return nil, false, err
	}
	if err != nil {
		log.Error("an interrupted snapshot can't be finished: starting a new one", slog.Any("err", err))
		return nil, false, nil
	}
	_ = file.Close()
	log.Info("going on with an interrupted snapshot")
	k, err := r.client.currentKey(ctx, m.Next)
	if err != nil {
		return nil, false, fmt.Errorf("reading the Volume's key: %w", err)
	}
	if err := r.keepKey(ctx, m, k); err != nil {
		return nil, false, err
	}
	return chunks, true, nil
}

// keepKey keeps the Volume's key as the server gave it, and names it in the
// snapshot's manifest.
func (r *run) keepKey(ctx context.Context, m *manifest, k *flarefsv1.WrappedKey) error {
	if err := r.backup.bind(ctx, m.Server, m.Volume, k.GetId()); err != nil {
		return err
	}
	m.KeyID, m.MasterKeyID = k.GetId(), k.GetMasterId()
	return r.backup.keepKey(ctx, wrappedKey{KeyID: k.GetId(), MasterKeyID: k.GetMasterId(), Wrapped: k.GetWrapped()})
}

// snapshot exports the Volume's metadata into a new snapshot, whose
// manifest says it's partial, and returns the chunks it needs. It exports
// what changed since the snapshot last where it can.
func (r *run) snapshot(ctx context.Context, last *manifest) (manifest, []chunkName, error) {
	if last != nil && !r.cfg.Full {
		file, base, _, err := r.backup.records(ctx, *last)
		if ctx.Err() != nil {
			return manifest{}, nil, ctx.Err()
		}
		if errors.Is(err, errStore) {
			return manifest{}, nil, err
		}
		if err != nil {
			r.log.Error("the last snapshot can't be built on: exporting in full", slog.Any("err", err))
		} else {
			defer func() { _ = file.Close() }()
			m, chunks, err := r.export(ctx, base, last.Next)
			switch {
			case errors.Is(err, errStartOver):
				r.log.Info("the last snapshot is too old, or the Volume was rolled back since: exporting in full")
			case errors.Is(err, errBroken):
				r.log.Error("the changes don't fit the last snapshot: exporting in full", slog.Any("err", err))
			default:
				return m, chunks, err
			}
		}
	}
	return r.export(ctx, nil, "")
}

// export exports the Volume's metadata, merges it into base, and writes the
// snapshot's records and partial manifest.
func (r *run) export(ctx context.Context, base []recordRef, from string) (_ manifest, _ []chunkName, err error) {
	m := manifest{
		Format: format, Server: r.cfg.Server.String(), Volume: r.cfg.Volume,
		ID: r.id, Started: r.now().UTC(), Full: from == "", Missing: []string{},
	}
	var changes *spool
	defer func() {
		if changes != nil {
			_ = changes.f.Close()
		}
	}()
	var key *flarefsv1.WrappedKey
	m.Next, err = r.client.export(ctx, from, func(p *flarefsv1.ExportPage) error {
		key = p.GetKey()
		if err := r.backup.bind(ctx, m.Server, m.Volume, key.GetId()); err != nil {
			return err
		}
		if changes == nil {
			tmp, err := r.backup.tempFile()
			if err != nil {
				return fmt.Errorf("keeping the export: %w", err)
			}
			changes = newSpool(tmp)
		}
		for _, record := range p.GetRecords() {
			if err := changes.add(record); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return m, nil, err
	}
	newest, err := changes.newest()
	if err != nil {
		return m, nil, err
	}
	records, err := inUse(ctx, merge(base, newest))
	if err != nil {
		return m, nil, err
	}

	// The key comes first, as no snapshot can be restored without it.
	if err := r.keepKey(ctx, &m, key); err != nil {
		return m, nil, err
	}
	chunks, err := r.backup.addRecords(ctx, &m, records)
	if err != nil {
		return m, nil, err
	}
	m.Exported, m.Chunks.Count = r.now().UTC(), len(chunks)
	if err := r.backup.writeJSON(ctx, m, path.Join(snapshotsDir, m.ID+partialSuffix)); err != nil {
		return m, nil, err
	}
	r.log.Info("exported the Volume's metadata", slog.String("snapshot", m.ID), slog.Bool("full", m.Full),
		slog.Int("records_received", len(changes.refs)), slog.Int("records", m.Records.Count), slog.Int("chunks", m.Chunks.Count))
	return m, chunks, nil
}

// finish copies the chunks the folder lacks for the snapshot m, and then
// writes its manifest. last is the snapshot before it, if there's one.
func (r *run) finish(ctx context.Context, m manifest, last *manifest, chunks []chunkName) error {
	lacking, err := r.backup.lacking(ctx, chunks)
	if err != nil {
		return err
	}
	if len(lacking) > 0 {
		r.log.Info("copying the chunks the folder lacks", slog.Int("chunks", len(lacking)))
	}
	copied, err := r.copyChunks(ctx, m.Started.Add(keptFor), lacking)
	if err != nil {
		return fmt.Errorf("copying chunks, after %d of %d: %w", copied.added, len(lacking), err)
	}
	now := r.now().UTC()
	m.Finished = &now
	m.Chunks = chunksInfo{Count: len(chunks), Added: copied.added, AddedBytes: copied.bytes}
	m.Complete = len(copied.missing) == 0
	m.Missing = []string{}
	for _, name := range copied.missing {
		m.Missing = append(m.Missing, name.String())
	}
	if err := r.backup.writeJSON(ctx, m, path.Join(snapshotsDir, m.ID+manifestSuffix)); err != nil {
		return err
	}
	if err := r.backup.remove(ctx, path.Join(snapshotsDir, m.ID+partialSuffix)); err != nil {
		return err
	}
	if last != nil && last.MasterKeyID != m.MasterKeyID {
		r.log.Warn("the master key has changed: from now on, restoring any snapshot in this folder needs the new one",
			slog.String("was", last.MasterKeyID), slog.String("master_key", m.MasterKeyID))
	}
	r.log.Info("took a Backup", slog.String("snapshot", m.ID), slog.Bool("complete", m.Complete), slog.Bool("full", m.Full),
		slog.Int("records", m.Records.Count), slog.Int("chunks", m.Chunks.Count),
		slog.Int("chunks_added", m.Chunks.Added), slog.Int64("bytes_added", m.Chunks.AddedBytes), slog.Int("chunks_missing", len(m.Missing)),
		slog.String("master_key", m.MasterKeyID), slog.Duration("took", now.Sub(m.Started).Round(time.Second)))
	if !m.Complete {
		return fmt.Errorf("%w: %d of its %d chunks couldn't be had", ErrIncomplete, len(m.Missing), len(chunks))
	}
	return nil
}

// copied is what copyChunks did.
type copied struct {
	added   int
	bytes   int64
	missing []chunkName
}

// copyChunks downloads the chunks in names into the folder, stopping once
// it's past until. A chunk the server doesn't have, or has damaged, is
// counted as missing, and any other error stops it. What it copied stays
// either way.
func (r *run) copyChunks(ctx context.Context, until time.Time, names []chunkName) (copied, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	jobs := make(chan chunkName)
	type result struct {
		checksum
		size int
		err  error
	}
	results := make(chan result)
	go func() {
		defer close(jobs)
		for _, name := range names {
			if !r.now().Before(until) {
				cancel(errTooOld)
				return
			}
			select {
			case jobs <- name:
			case <-ctx.Done():
				return
			}
		}
	}()
	var workers sync.WaitGroup
	for range min(r.cfg.Concurrency, len(names)) {
		workers.Go(func() {
			for name := range jobs {
				b, sum, err := r.client.chunk(ctx, name)
				if err == nil {
					err = r.backup.writeChunk(ctx, checksum{sum: sum, name: name}, b)
				}
				results <- result{checksum: checksum{sum: sum, name: name}, size: len(b), err: err}
			}
		})
	}
	go func() {
		workers.Wait()
		close(results)
	}()

	var done copied
	var sums []checksum
	flush := func() {
		if len(sums) == 0 {
			return
		}
		ctx := ctx
		if ctx.Err() != nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), lastSums)
			defer cancel()
		}
		if err := r.backup.writeSums(ctx, r.id, sums); err != nil {
			cancel(err)
		}
		sums = sums[:0]
	}
	flushed, logged := time.Now(), time.Now()
	for res := range results {
		switch {
		case res.err == nil:
			done.added++
			done.bytes += int64(res.size)
			sums = append(sums, res.checksum)
		case errors.Is(res.err, errNoChunk) || errors.Is(res.err, errDamaged):
			done.missing = append(done.missing, res.name)
			if len(done.missing) <= missingLogged {
				r.log.Error("a chunk the snapshot needs can't be had", slog.String("chunk", res.name.String()), slog.Any("err", res.err))
			}
		default:
			// The first is the cause: the others follow from it.
			cancel(res.err)
		}
		if len(sums) >= sumsEvery || time.Since(flushed) >= sumsAfter {
			flush()
			flushed = time.Now()
		}
		if time.Since(logged) >= progressEvery {
			logged = time.Now()
			r.log.Info("copying chunks", slog.Int("done", done.added), slog.Int("of", len(names)), slog.Int64("bytes", done.bytes), slog.Int("missing", len(done.missing)))
		}
	}
	// After an error or an interruption too, so the next run needn't copy
	// them again.
	flush()
	slices.SortFunc(done.missing, compareNames)
	return done, context.Cause(ctx)
}
