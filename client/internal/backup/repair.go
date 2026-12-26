package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"go.opentelemetry.io/otel/attribute"
)

// ErrAdminRefused is the server refusing the admin token.
var ErrAdminRefused = errors.New("the server refused the admin token")

// ErrUnrepaired is a repair that left chunks lost: the Backup lacks them, or
// the bucket lock holds them.
var ErrUnrepaired = errors.New("some chunks are still lost")

// errNoChecksum is a chunk the Backup has no checksum of.
var errNoChecksum = errors.New("the Backup has no checksum of it, as a run that was stopped leaves")

// chunkRef is what a lost chunk's ref looks like, and is safe in a path.
var chunkRef = regexp.MustCompile(`^[0-9A-Za-z_-]+$`)

// RepairConfig is what a repair needs.
type RepairConfig struct {
	// Server is never taken from the Backup's folder, as anyone who can write
	// to the folder could then have the admin token sent elsewhere.
	Server     *url.URL
	AdminToken string
	// Concurrency is how many chunks are sent at once.
	Concurrency int
	// DryRun sends nothing.
	DryRun bool

	// client overrides the timings of requests, or their transport, in tests.
	client func(*client)
}

// Repaired counts a Volume's lost chunks by what a repair did with them.
type Repaired struct {
	// Lost is how many the Volume listed.
	Lost int
	// Repaired were put back, or in a dry run could be, and Bytes is their
	// size.
	Repaired int
	Bytes    int64
	// NotLost were no longer lost by the time they were sent: a client had
	// healed them, an earlier try whose answer didn't arrive had repaired
	// them, or the Volume no longer needed them.
	NotLost int
	// Lacking are those the Backup lacks, or has only damaged.
	Lacking int
	// Locked are those whose damaged object the bucket lock still keeps
	// (ADR 0030).
	Locked int
}

// lostChunk is a chunk the Volume has lost.
type lostChunk struct {
	name chunkName
	// ref is what the server knows it by.
	ref string
	// sums are the SHA-256s the Backup has for it. There can be two for a
	// while, as a run drops an old one only after it writes the new.
	sums [][sha256.Size]byte
}

// Repair puts the lost chunks of the Volume the Backup is of back from it
// (ADR 0030), sending each as the Backup holds it, so it needs no master
// key. It writes nothing to the folder. Its error wraps ErrUnrepaired if any
// are still lost, and ErrAdminRefused if the server refused
// the admin token. With any error, it returns the counts of the chunks it got
// to.
func (r *Reader) Repair(ctx context.Context, cfg RepairConfig) (_ Repaired, err error) {
	ctx, span := tracing.Start(ctx, "backup repair")
	defer tracing.End(span, &err)
	if cfg.Concurrency < 1 {
		return Repaired{}, fmt.Errorf("the concurrency must be at least 1, not %d", cfg.Concurrency)
	}
	c, closeClient, err := newClient(cfg.Server, r.id.Volume, cfg.AdminToken, cfg.Concurrency, r.log)
	if err != nil {
		return Repaired{}, err
	}
	defer closeClient()
	c.refused = ErrAdminRefused
	if cfg.client != nil {
		cfg.client(c)
	}

	// All of them first, so the checksums are read once, however many pages
	// there are, and only those needed are kept.
	lost, err := c.lostChunks(ctx, r.id.KeyID)
	if err != nil {
		return Repaired{}, err
	}
	span.SetAttributes(attribute.Int("flarefs.chunks", len(lost)))
	if err := r.addSums(ctx, lost); err != nil {
		return Repaired{}, err
	}
	p := &repair{reader: r, client: c, dryRun: cfg.DryRun, total: len(lost), reported: time.Now()}
	if err := p.all(ctx, lost, cfg.Concurrency); err != nil {
		return p.done, err
	}
	if p.done.Lacking+p.done.Locked > 0 {
		return p.done, ErrUnrepaired
	}
	return p.done, nil
}

// repair is a repair in progress.
type repair struct {
	reader *Reader
	client *client
	dryRun bool
	total  int

	mu       sync.Mutex
	done     Repaired
	reported time.Time
}

// all repairs the chunks, several at once. It stops at the first error,
// which a chunk that can't be repaired isn't.
func (p *repair) all(ctx context.Context, lost []lostChunk, concurrency int) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	next := make(chan lostChunk)
	var workers sync.WaitGroup
	for range min(concurrency, len(lost)) {
		workers.Go(func() {
			for chunk := range next {
				if err := p.one(ctx, chunk); err != nil {
					cancel(err)
					return
				}
			}
		})
	}
feeding:
	for _, chunk := range lost {
		select {
		case next <- chunk:
		case <-ctx.Done():
			break feeding
		}
	}
	close(next)
	workers.Wait()
	return context.Cause(ctx) //nolint:wrapcheck // the worker's error, or why the caller stopped it.
}

// one repairs a chunk, and counts what came of it.
func (p *repair) one(ctx context.Context, chunk lostChunk) error {
	sealed, err := p.reader.sealedChunk(ctx, chunk)
	if ctx.Err() != nil {
		return context.Cause(ctx) //nolint:wrapcheck // as above.
	}
	if errors.Is(err, errStore) {
		return err
	}
	if err != nil {
		p.lacks(chunk, err)
		return nil
	}
	result := http.StatusCreated
	if !p.dryRun {
		if result, err = p.client.repairChunk(ctx, chunk.ref, sealed); err != nil {
			return err
		}
	}
	if result == http.StatusUnprocessableEntity {
		p.lacks(chunk, errors.New("the Volume's key doesn't open the Backup's copy"))
		return nil
	}
	p.count(func(done *Repaired) {
		switch result {
		case http.StatusConflict:
			done.NotLost++
		case http.StatusLocked:
			done.Locked++
		default:
			done.Repaired++
			done.Bytes += int64(len(sealed))
		}
	})
	return nil
}

// lacks counts a chunk the Backup can't repair, and logs the first few.
func (p *repair) lacks(chunk lostChunk, err error) {
	p.count(func(done *Repaired) {
		done.Lacking++
		if done.Lacking <= missingLogged {
			p.reader.log.Warn("the Backup can't repair a lost chunk", slog.String("chunk", chunk.name.String()), slog.Any("err", err))
		}
	})
}

// count updates the counts, and logs them now and then.
func (p *repair) count(update func(*Repaired)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	update(&p.done)
	p.done.Lost = p.done.Repaired + p.done.NotLost + p.done.Lacking + p.done.Locked
	if now := time.Now(); now.Sub(p.reported) >= progressEvery {
		p.reported = now
		p.reader.log.Info("repairing lost chunks", slog.Int("done", p.done.Lost), slog.Int("of", p.total), slog.Int("repaired", p.done.Repaired))
	}
}

// addSums gives each chunk the checksums the Backup has of it.
func (r *Reader) addSums(ctx context.Context, lost []lostChunk) error {
	if len(lost) == 0 {
		return nil
	}
	slices.SortFunc(lost, func(a, b lostChunk) int { return compareNames(a.name, b.name) })
	return r.eachChecksum(ctx, func(sum checksum) {
		i, found := slices.BinarySearchFunc(lost, sum.name, func(c lostChunk, name chunkName) int { return compareNames(c.name, name) })
		if found && !slices.Contains(lost[i].sums, sum.sum) {
			lost[i].sums = append(lost[i].sums, sum.sum)
		}
	})
}

// eachChecksum calls each with every checksum in the Backup. A run can
// replace a file of them meanwhile: it writes the new one, then empties the
// old one and removes it. So this lists the files again until there's none it
// hasn't read, and can give the same checksum twice.
func (r *Reader) eachChecksum(ctx context.Context, each func(checksum)) error {
	read := map[sumsFile]bool{}
	for range listTries {
		for {
			n, err := r.readSums(ctx, read, each)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("reading the checksums: %w", err)
			}
			if err == nil && n == 0 {
				return nil
			}
			if n == 0 {
				break // Only ones that have gone: they should be off the next list.
			}
		}
	}
	return errors.New("reading the checksums: some that are listed can't be opened")
}

// sumsFile tells a file of checksums from a later one with its name, which a
// run can use again, and from itself once it's emptied.
type sumsFile struct {
	name     string
	size     int64
	modified time.Time
}

// readSums reads the files of checksums that aren't in read, adds them to it,
// calls each with what they hold, and returns how many there were. If any went before it could be read, the
// error wraps fs.ErrNotExist, once the rest are read.
func (r *Reader) readSums(ctx context.Context, read map[sumsFile]bool, each func(checksum)) (n int, gone error) {
	files, err := fs.ReadDir(r.files, checksumsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil // No run has copied a chunk yet.
	}
	if err != nil {
		return 0, err //nolint:wrapcheck // eachChecksum says what failed.
	}
	for _, entry := range files {
		if !strings.HasSuffix(entry.Name(), checksumSuffix) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return n, err //nolint:wrapcheck // as above.
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			gone = err
			continue
		}
		if err != nil {
			return n, err //nolint:wrapcheck // as above.
		}
		file := sumsFile{name: entry.Name(), size: info.Size(), modified: info.ModTime()}
		if read[file] {
			continue
		}
		b, err := fs.ReadFile(r.files, path.Join(checksumsDir, entry.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			gone = err
			continue
		}
		if err != nil {
			return n, err //nolint:wrapcheck // as above.
		}
		read[file] = true
		n++
		for line := range strings.Lines(string(b)) {
			if sum, ok := parseChecksum(line); ok {
				each(sum)
			}
		}
	}
	return n, gone
}

// sealedChunk reads a chunk from the Backup as it holds it, and checks it
// against its checksum.
func (r *Reader) sealedChunk(ctx context.Context, chunk lostChunk) ([]byte, error) {
	if len(chunk.sums) == 0 {
		// There's nothing to check it against, so it only matters if it opens.
		file, err := r.openChunk(ctx, chunk.name)
		if err != nil {
			return nil, err
		}
		_ = file.Close()
		return nil, errNoChecksum
	}
	sealed, err := r.readChunk(ctx, chunk.name)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(chunk.sums, sha256.Sum256(sealed)) {
		return nil, errDamaged
	}
	return sealed, nil
}

// errTooLong is a chunk that's longer than any can be, which the server would
// refuse too.
var errTooLong = errors.New("it's damaged: it's longer than any chunk can be")

// readChunk reads a chunk as the Backup holds it.
func (r *Reader) readChunk(ctx context.Context, chunk chunkName) ([]byte, error) {
	file, err := r.openChunk(ctx, chunk)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	// One byte more than the most it can have shows one that's too long.
	sealed, err := io.ReadAll(io.LimitReader(file, maxSealedChunk+1))
	if err != nil {
		return nil, fmt.Errorf("reading a chunk: %w", err)
	}
	if len(sealed) > maxSealedChunk {
		return nil, errTooLong
	}
	return sealed, nil
}

// openChunk opens a chunk's file. The caller closes it.
func (r *Reader) openChunk(ctx context.Context, chunk chunkName) (fs.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("reading a chunk: %w", err)
	}
	dir, name := chunkPath(chunk)
	file, err := r.files.Open(path.Join(chunksDir, dir, name))
	if err != nil {
		return nil, fmt.Errorf("opening a chunk: %w", err)
	}
	return file, nil
}

// lostPage is a page of the server's listing of lost chunks.
type lostPage struct {
	// Key is the ID of the Volume's key.
	Key    string `json:"key"`
	Chunks []struct {
		Name string `json:"name"`
		Ref  string `json:"ref"`
	} `json:"chunks"`
	// Next is the next page's cursor, or nil on the last.
	Next *string `json:"next"`
}

// lostChunks lists every chunk the Volume has lost, each once. It refuses a
// Volume whose key isn't keyID, as the Backup is then of another.
func (c *client) lostChunks(ctx context.Context, keyID string) ([]lostChunk, error) {
	var lost []lostChunk
	var query url.Values
	for {
		p, err := c.lostPage(ctx, query)
		if err != nil {
			return nil, fmt.Errorf("listing the lost chunks: %w", err)
		}
		if p.Key != keyID {
			return nil, fmt.Errorf("the Volume %s at %s isn't the one the Backup is of, as its key is a different one", c.volume, c.server)
		}
		for _, l := range p.Chunks {
			name, err := hex.DecodeString(l.Name)
			if err != nil || len(name) != len(chunkName{}) || !chunkRef.MatchString(l.Ref) {
				return nil, errors.New("listing the lost chunks: the server doesn't name one properly")
			}
			lost = append(lost, lostChunk{name: chunkName(name), ref: l.Ref})
		}
		if p.Next == nil {
			break
		}
		if *p.Next == "" || *p.Next == query.Get("cursor") {
			return nil, errors.New("listing the lost chunks: a page doesn't say where the next one starts")
		}
		query = url.Values{"cursor": {*p.Next}}
	}
	// One that was healed and lost again meanwhile is listed twice.
	slices.SortStableFunc(lost, func(a, b lostChunk) int { return compareNames(a.name, b.name) })
	return slices.CompactFunc(lost, func(a, b lostChunk) bool { return a.name == b.name }), nil
}

func (c *client) lostPage(ctx context.Context, query url.Values) (_ lostPage, err error) {
	ctx, span := tracing.Start(ctx, "backup lost chunks page")
	defer tracing.End(span, &err)
	a, err := c.do(ctx, request{method: http.MethodGet, path: c.lostPath(), query: query, limit: maxPage})
	if err != nil {
		return lostPage{}, err
	}
	switch a.status {
	case http.StatusOK:
	case http.StatusNotFound:
		return lostPage{}, fmt.Errorf("the server has no Volume %q, or no admin token set, or is older than this client", c.volume)
	default:
		return lostPage{}, fmt.Errorf("the server answered %d %s", a.status, http.StatusText(a.status))
	}
	var p lostPage
	if err := json.Unmarshal(a.body, &p); err != nil {
		return lostPage{}, fmt.Errorf("decoding a page: %w", err)
	}
	return p, nil
}

// repairChunk sends a lost chunk, and returns what the server answered: 201
// once it's repaired, 409 if it isn't lost, 422 if it doesn't open, or 423 if
// the bucket lock holds it.
func (c *client) repairChunk(ctx context.Context, ref string, sealed []byte) (_ int, err error) {
	ctx, span := tracing.Start(ctx, "backup lost chunk PUT")
	defer tracing.End(span, &err)
	span.SetAttributes(attribute.Int("flarefs.bytes", len(sealed)))
	a, err := c.do(ctx, request{method: http.MethodPut, path: c.lostPath() + "/" + ref, body: sealed, limit: maxAnswer})
	if err != nil {
		return 0, fmt.Errorf("sending a chunk: %w", err)
	}
	switch a.status {
	case http.StatusCreated, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusLocked:
		return a.status, nil
	default:
		return 0, fmt.Errorf("sending a chunk: the server answered %d %s", a.status, http.StatusText(a.status))
	}
}

// maxAnswer is more than any answer to a chunk that's sent.
const maxAnswer = 64 << 10

func (c *client) lostPath() string { return "/v1/admin/volumes/" + c.volume + "/lost-chunks" }
