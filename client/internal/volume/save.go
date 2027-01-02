package volume

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/andrewheberle/flarefs/client/internal/data"
	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/meta"
	"github.com/andrewheberle/flarefs/client/internal/session"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"github.com/andrewheberle/flarefs/client/internal/work"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// saver gives a file new content: it uploads the chunks the Volume lacks,
// commits, and finds out what became of a Commit whose reply was lost. What
// the answer means for Conflicted copies, free space and the file's other
// opens is its caller's to work out.
type saver struct {
	call    meta.Caller
	chunks  *data.Store
	extents *data.ExtentCache
	upload  data.Uploader
	caches  saveCaches
	counts  *counts
	log     *slog.Logger
	// maxChunks is the most chunks a file can have.
	maxChunks int
	// holdsCommits is Options.HoldsCommits, and can be nil. takesAttributes
	// and deltaOf are FS's.
	holdsCommits    func() bool
	takesAttributes func() bool
	deltaOf         func(id, base uint64, pieces []work.Piece) *flarefsv1.Delta
}

// saver returns the saver of f's files.
func (f *FS) saver() *saver {
	return &saver{
		call: f.call, chunks: f.chunks, extents: f.extents, upload: f.upload, caches: f, counts: f.counts, log: f.log, maxChunks: f.maxChunks(),
		holdsCommits: f.holdsCommits, takesAttributes: f.takesAttributes, deltaOf: f.deltaOf,
	}
}

// maxChunks returns the most chunks a file can have.
func (f *FS) maxChunks() int {
	if f.work == nil {
		return work.MaxChunks
	}
	return f.work.MaxChunks()
}

// saveCaches are told of a file's new content as the server's answer is
// recorded, so they must not block for long or make calls. FS is one.
type saveCaches interface {
	// Saved records the file as a Commit's answer has it.
	Saved(e vfs.Entry)
	// Apply drops what's known of the files changed.
	Apply(changes []*flarefsv1.Change)
	// Amend changes what's kept of a file that Apply couldn't drop.
	Amend(id uint64, change func(*vfs.Entry))
}

// advancer is the Working copy a save's content is from.
type advancer interface {
	// Advance moves the copy on to Generation gen.
	Advance(gen uint64)
	// View returns what the copy has, and false if it has no content.
	View() (work.View, bool)
}

// body is a file's content: size bytes, cut into pieces.
type body struct {
	content io.ReaderAt
	size    int64
	pieces  []work.Piece
}

// save is new content for the file id, to commit through handle.
type save struct {
	body
	id, handle uint64
	// base is the Generation the content is based on.
	base uint64
	// copy goes on to the new Generation as the answer is recorded, before
	// the caches have it. An open made from then on, though the save hasn't
	// returned, so shares it, and isn't taken for one of another Session's
	// version (#685).
	copy advancer
	// times and attributes go with the Commit, if they're set.
	times      work.Times
	attributes *work.Attributes
	// doubts are the earlier Commits of the copy that are in doubt.
	doubts []work.Doubt
}

// saved is where a save ended up.
type saved struct {
	// gen is the Generation that has the content, if the save landed.
	gen uint64
	// base is the Generation the content went on, whether or not the save
	// landed: the save's own, or that of an earlier Commit in doubt which
	// turned out to have landed.
	base uint64
	// attributes says the server's answer shows the file has the save's
	// attributes. It may not: a Commit can wait for a reconnect, and reach
	// an older server than the one its overwrite was made on.
	attributes bool
	// earlier says an earlier Commit in doubt had saved this content
	// already, so none was made now, and the save's times weren't set.
	earlier bool
}

// save saves sv. The error says how it went:
//   - nil: it landed. The file had exactly this content at saved.gen.
//   - a *work.InDoubtError: it was sent, and may have landed.
//   - any other: it was refused, as a *session.RefusalError says, or
//     couldn't be sent, so it changed nothing. Only an earlier Commit in
//     doubt can have put this content in the file.
//
// A Commit that's refused as stale while earlier ones are in doubt may have
// been refused for one of those (#605). If the file holds what one sent, its
// Generation is this Session's own, and the content is committed on top of
// it, or if it's that content, is saved already. So CODE_STALE_GENERATION
// says that another Session changed the file. If that can't be found out, the
// error is the check's instead, and the earlier Commits are still in doubt.
func (s *saver) save(ctx context.Context, sv save) (saved, error) {
	r, err := s.commitPieces(ctx, sv)
	if code(err) != flarefsv1.Code_CODE_STALE_GENERATION || len(sv.doubts) == 0 {
		return r, err
	}
	gen, d, landed, cerr := s.landed(ctx, sv.id, sv.copy, sv.doubts)
	if cerr != nil {
		return saved{base: sv.base}, cerr
	}
	if !landed {
		return saved{base: sv.base}, err
	}
	s.log.InfoContext(ctx, "a save whose reply was lost had landed: carrying on from it", slog.Uint64("id", sv.id), slog.Uint64("generation", gen))
	if sv.size == d.Size && samePieces(sv.pieces, d.Pieces) {
		return saved{gen: gen, base: gen, earlier: true}, nil
	}
	if sv.attributes == d.Attributes {
		// They went with it, and something else may have set the file's
		// since, so they aren't sent again: saved.attributes stays false, for
		// the caller to confirm them.
		sv.attributes = nil
	}
	sv.base = gen
	return s.commitPieces(ctx, sv)
}

// commitPieces uploads what the server lacks, and commits.
func (s *saver) commitPieces(ctx context.Context, sv save) (saved, error) {
	r := saved{base: sv.base} // if no Commit is made
	err := s.withChunks(ctx, sv.id, sv.pieces, func(plan uploadPlan) (err error) {
		r, err = s.uploadAndCommit(ctx, sv, plan)
		return err
	})
	return r, err
}

// withChunks plans which chunks of pieces, new content for the file id or 0
// for a new file, to upload, and has send upload them and make the call that
// needs them. If that's refused as a chunk seen in the Volume has gone from
// it, such as after garbage collection condemned it, it runs send once more,
// with a plan that asks about every chunk, trusting neither the chunk cache
// nor the file's cached extents (ADR 0022).
//
// Content with more chunks than a file can have is refused, as a
// *work.TooLargeError, before anything is asked or uploaded.
func (s *saver) withChunks(ctx context.Context, id uint64, pieces []work.Piece, send func(uploadPlan) error) error {
	if len(pieces) > s.maxChunks {
		return &work.TooLargeError{Chunks: len(pieces), Max: s.maxChunks}
	}
	plan, err := s.planUploads(ctx, id, pieces, false)
	if err != nil {
		return err
	}
	// Counted once: a retry checks the same chunks again.
	s.counts.reused.Add(uint64(plan.reused))
	err = send(plan)
	if code(err) != flarefsv1.Code_CODE_MISSING_CHUNK {
		return err
	}
	if plan, err = s.planUploads(ctx, id, pieces, true); err != nil {
		return err
	}
	return send(plan)
}

// uploadAndCommit uploads plan's chunks and commits.
// When there are chunks to upload and the server holds Commits, the Commit
// goes alongside the uploads, marked await_chunks and listing them, and the
// server holds it until they're recorded (ADR 0021). It refuses the Commit at
// once if another chunk is missing, such as one the chunk cache wrongly said
// it had (ADR 0022). Otherwise the Commit goes after the uploads.
func (s *saver) uploadAndCommit(ctx context.Context, sv save, plan uploadPlan) (r saved, err error) {
	var upErr error
	if len(plan.upload) == 0 || s.holdsCommits == nil || !s.holdsCommits() {
		if err := s.uploadChunks(ctx, sv.content, plan); err != nil {
			return saved{base: sv.base}, err
		}
		r, err = s.commitCall(ctx, sv, nil)
	} else {
		trace.SpanFromContext(ctx).SetAttributes(attribute.Bool("flarefs.alongside", true))
		uploaded := make(chan error, 1)
		go func() { uploaded <- s.uploadChunks(ctx, sv.content, plan) }()
		r, err = s.commitCall(ctx, sv, plan.upload)
		// Wait for both, and believe the Commit's reply over the uploads': an
		// upload that reported failure may still have recorded its chunk, for
		// instance when its response was lost, and the Commit can land on it.
		upErr = <-uploaded
	}
	switch {
	case err == nil:
		return r, nil
	case errors.Is(err, session.ErrConnectionLost):
		// The connection dropped before the Commit's reply arrived.
		return s.afterLostReply(ctx, sv, upErr)
	case upErr != nil && code(err) == flarefsv1.Code_CODE_MISSING_CHUNK:
		// Refused for the chunk that failed to upload.
		return saved{base: sv.base}, upErr
	}
	return saved{base: sv.base}, inDoubt(sv.base, err)
}

// inDoubt returns err, a Commit's on top of base, as a work.InDoubtError
// if it says the Commit was sent and whether it landed isn't known: its
// connection dropped, or no reply came within the reply timeout. The
// Working copy then remembers what it sent, for the next save or open to
// find out (#605). One that failed with session.ErrDisconnected wasn't
// sent.
func inDoubt(base uint64, err error) error {
	if errors.Is(err, session.ErrConnectionLost) || errors.Is(err, session.ErrNoReply) {
		return &work.InDoubtError{Base: base, Err: err}
	}
	return err
}

// afterLostReply finishes a Commit whose connection dropped before its
// reply arrived, once any uploads alongside it have finished, upErr being
// their error. The server drops a held Commit with its connection, but one
// that landed just before may have lost only its reply, even if an upload
// reported failure after storing its chunk; a Commit the server didn't
// hold may have landed too. So if the file has moved on from sv.base to
// exactly this content, the Commit landed. Otherwise it returns upErr if
// an upload failed, or commits again; after a reconnect, the old Handle is
// refused with CODE_NO_HANDLE, and Flush commits through the Handle
// registered in its place. If the check fails, or the Commit sent again
// loses its reply too, the Commit is in doubt (inDoubt).
func (s *saver) afterLostReply(ctx context.Context, sv save, upErr error) (r saved, err error) {
	gen, _, landed, err := s.landed(ctx, sv.id, sv.copy, []work.Doubt{{Base: sv.base, Size: sv.size, Pieces: sv.pieces}})
	switch {
	case err != nil:
		return saved{base: sv.base}, &work.InDoubtError{Base: sv.base, Err: err}
	case landed:
		return saved{gen: gen, base: sv.base}, nil
	case upErr != nil:
		return saved{base: sv.base}, upErr
	}
	r, err = s.commitCall(ctx, sv, nil)
	return r, inDoubt(sv.base, err)
}

// landed asks for the file's extents, and whether it holds what one of
// the Commits sent, on top of its base: if so, that one landed, and the
// file's Generation is this Session's own. It returns the file's
// Generation, and the Commit that landed, which goes in the caches as the
// answer arrives. c, the Working copy the Commits are of, goes on to
// that Generation first, as in commitCall. An answer that says one landed
// counts even if the connection failed as it came: asked again, the file may
// have another Session's content by then.
func (s *saver) landed(ctx context.Context, id uint64, c advancer, sent []work.Doubt) (gen uint64, which work.Doubt, landed bool, err error) {
	match := func(r *flarefsv1.GetExtentsResult) (work.Doubt, bool) {
		for _, d := range sent {
			if r.GetGeneration() > d.Base && holds(r, d.Size, d.Pieces) {
				return d, true
			}
		}
		return work.Doubt{}, false
	}
	type found struct {
		gen uint64
		d   work.Doubt
	}
	var recorded atomic.Pointer[found] // as in commitCall
	reply, err := s.callRecording(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_GetExtents{GetExtents: &flarefsv1.GetExtents{Id: id}}}, func(reply *flarefsv1.Reply) {
		r := reply.GetGetExtents()
		if r == nil {
			return
		}
		if d, ok := match(r); ok {
			c.Advance(r.GetGeneration())
			// The Commit's reply, with its entry, is lost, so drop the
			// cached one. A file without a name can't be asked for again, so
			// it keeps the times it was shown with unsaved (#817).
			s.caches.Apply([]*flarefsv1.Change{{Id: id, Kind: flarefsv1.ChangeKind_CHANGE_KIND_CONTENT}})
			s.caches.Amend(id, func(e *vfs.Entry) {
				if v, ok := c.View(); ok && v.Dirty {
					*e = withUnsaved(*e, v)
				}
				e.Generation, e.Size = r.GetGeneration(), uint64(d.Size)
			})
			s.extents.Put(id, data.Content{Generation: r.GetGeneration(), Size: d.Size, Extents: cachedExtents(d.Pieces)})
			recorded.Store(&found{r.GetGeneration(), d})
		}
	})
	if l := recorded.Load(); l != nil {
		return l.gen, l.d, true, nil
	}
	if err != nil {
		return 0, work.Doubt{}, false, fmt.Errorf("checking whether the Commit of %d landed: %w", id, err)
	}
	r := reply.GetGetExtents()
	if r == nil {
		return 0, work.Doubt{}, false, errors.New("the server answered GetExtents with something else")
	}
	return r.GetGeneration(), work.Doubt{}, false, nil
}

// commitCall makes the Commit, and records the new content. The server sets
// the written and change times it isn't given to now. With chunks uploading
// alongside it, the Commit is marked await_chunks and lists them, and the
// server holds it until they're recorded. It carries only what changed since
// sv.base if it can (deltaOf).
//
// Once sv.copy and the caches have the answer, the Commit has landed, even if
// the connection fails before the call returns: trying it again on top of
// sv.base would make a Conflicted copy.
func (s *saver) commitCall(ctx context.Context, sv save, uploading []work.Piece) (saved, error) {
	var hashes [][]byte
	if len(uploading) > 0 {
		hashes = make([][]byte, len(uploading))
		for i, p := range uploading {
			hashes[i] = p.Hash[:]
		}
	}
	extents := cachedExtents(sv.pieces)
	// Set on another goroutine, which can still be recording the answer when
	// a call whose connection failed returns.
	var recorded atomic.Pointer[vfs.Entry]
	record := func(reply *flarefsv1.Reply) {
		if r := reply.GetCommit(); r != nil {
			e := meta.EntryOf(r)
			sv.copy.Advance(e.Generation)
			s.caches.Saved(e)
			s.extents.Put(sv.id, data.Content{Generation: e.Generation, Size: sv.size, Extents: extents})
			recorded.Store(&e)
		}
	}
	send := func(delta *flarefsv1.Delta) (*flarefsv1.Reply, error) {
		cm := &flarefsv1.Commit{
			Id: sv.id, Handle: sv.handle, BaseGeneration: sv.base, Size: uint64(sv.size), Delta: delta,
			CreatedNs: nsOf(sv.times.Created), WrittenNs: nsOf(sv.times.Written), ChangedNs: nsOf(sv.times.Changed),
			AwaitChunks: len(uploading) > 0, Uploading: hashes,
		}
		if delta == nil {
			cm.Extents = extentsOf(sv.pieces)
		}
		if sv.attributes != nil && !sv.attributes.Sent && s.takesAttributes() {
			cm.Attributes = &sv.attributes.Set
		}
		trace.SpanFromContext(ctx).SetAttributes(attribute.Bool("flarefs.delta", delta != nil))
		return s.callRecording(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_Commit{Commit: cm}}, record)
	}
	landed := func(e vfs.Entry) saved {
		return saved{
			gen: e.Generation, base: sv.base,
			attributes: sv.attributes != nil && sameAttributes(e.Attributes, sv.attributes.Set),
		}
	}
	delta := s.deltaOf(sv.id, sv.base, sv.pieces)
	reply, err := send(delta)
	if delta != nil && code(err) == flarefsv1.Code_CODE_INVALID_ARGUMENT {
		// Such as by an older server, reached by a reconnect since it was
		// asked: it sees a Commit of no extents, whose size is wrong.
		s.log.WarnContext(ctx, "the server refused a Commit of only what changed: sending the whole list", slog.Uint64("id", sv.id), slog.Any("err", err))
		reply, err = send(nil)
	}
	if err != nil {
		if e := recorded.Load(); e != nil {
			s.log.DebugContext(ctx, "a save's connection failed as its answer came: it landed", slog.Uint64("id", sv.id), slog.Any("err", err))
			return landed(*e), nil
		}
		return saved{base: sv.base}, fmt.Errorf("committing %d: %w", sv.id, err)
	}
	r := reply.GetCommit()
	if r == nil {
		return saved{base: sv.base}, errors.New("the server answered Commit with something else")
	}
	return landed(meta.EntryOf(r)), nil
}

// callRecording is FS.callRecording.
func (s *saver) callRecording(ctx context.Context, msg *flarefsv1.ClientMessage, record func(*flarefsv1.Reply)) (*flarefsv1.Reply, error) {
	return s.call.Call(session.WithRecord(ctx, record), msg)
}

// askAbove is the most a Commit uploads of chunks it hasn't seen in the
// Volume without first asking which the Volume lacks. A small edit's new
// chunks then cost no MissingChunks round trip. If the Volume has one
// already, its PUT stores nothing, wasting only the upload; with seen
// chunks skipped, that's rare (#136, ADR 0013).
const askAbove = 1 << 20

// uploadPlan is which of a Commit's chunks to upload, and how it decided.
type uploadPlan struct {
	upload []work.Piece
	// reused is how many of the distinct chunks needn't be uploaded.
	reused int
	// distinct and unseen count the chunks, and those not seen in the
	// Volume; asked says the Volume was asked which it lacks.
	distinct, unseen int
	asked            bool
}

// planUploads decides which chunks of pieces to upload: those the Volume
// may lack. A chunk in the chunk cache, which holds this Volume's chunks,
// or in the file's cached extents has been seen in the Volume, and is
// skipped. Unseen chunks totalling up to askAbove are uploaded straight
// away; above that, the Volume is asked which it lacks first. With askAll,
// every chunk is asked about.
func (s *saver) planUploads(ctx context.Context, id uint64, pieces []work.Piece, askAll bool) (uploadPlan, error) {
	inExtents := map[[32]byte]bool{}
	if c, ok := s.extents.Peek(id); ok && !askAll {
		for _, e := range c.Extents {
			inExtents[e.Hash] = true
		}
	}
	distinct := map[[32]byte]bool{}
	var unseen []work.Piece
	var unseenBytes int64
	for _, p := range pieces {
		if distinct[p.Hash] {
			continue
		}
		distinct[p.Hash] = true
		if !askAll && (inExtents[p.Hash] || (s.chunks != nil && s.chunks.Has(p.Hash))) {
			continue
		}
		unseen = append(unseen, p)
		unseenBytes += int64(p.Length)
	}
	plan := uploadPlan{upload: unseen, distinct: len(distinct), unseen: len(unseen)}
	plan.asked = len(unseen) > 0 && (askAll || unseenBytes > askAbove)
	if plan.asked {
		var err error
		if plan.upload, err = s.missingOf(ctx, unseen); err != nil {
			return uploadPlan{}, err
		}
		s.noteSeen(unseen, plan.upload)
	}
	plan.reused = max(len(distinct)-len(plan.upload), 0)
	return plan, nil
}

// noteSeen notes that the Volume has those of the chunks asked about that
// aren't missing, so a Commit needn't ask again about one that's cached.
func (s *saver) noteSeen(asked, missing []work.Piece) {
	if s.chunks == nil {
		return
	}
	lacks := make(map[[32]byte]bool, len(missing))
	for _, p := range missing {
		lacks[p.Hash] = true
	}
	for _, p := range asked {
		if !lacks[p.Hash] {
			s.chunks.Seen(p.Hash)
		}
	}
}

// uploadChunks uploads plan's chunks, up to data.BulkTransfers at once.
// Each chunk uploaded goes into the chunk cache too, so reading it back
// needs no download.
func (s *saver) uploadChunks(ctx context.Context, content io.ReaderAt, plan uploadPlan) (err error) {
	ctx, span := tracing.Start(ctx, "upload missing chunks")
	defer tracing.End(span, &err)
	if span.IsRecording() {
		span.SetAttributes(attribute.Int("flarefs.chunks", plan.distinct), attribute.Int("flarefs.unseen", plan.unseen),
			attribute.Bool("flarefs.asked", plan.asked), attribute.Int("flarefs.missing", len(plan.upload)))
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	slots := make(chan struct{}, data.BulkTransfers)
	var wg sync.WaitGroup
	for _, p := range plan.upload {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			b := make([]byte, p.Length)
			if _, err := content.ReadAt(b, p.Offset); err != nil {
				cancel(fmt.Errorf("reading a chunk to upload: %w", err))
				return
			}
			if err := s.upload.Upload(ctx, p.Hash, b); err != nil {
				cancel(err)
				return
			}
			s.counts.uploaded.Add(1)
			if err := s.chunks.Put(p.Hash, b); err != nil {
				s.log.DebugContext(ctx, "caching an uploaded chunk", logattr.Local("err", err))
			}
		})
	}
	wg.Wait()
	return context.Cause(ctx)
}

// missingOf asks which of pieces' chunks the Volume lacks, and returns
// those pieces.
func (s *saver) missingOf(ctx context.Context, pieces []work.Piece) ([]work.Piece, error) {
	byHash := make(map[[32]byte]work.Piece, len(pieces))
	hashes := make([][]byte, len(pieces))
	for i, p := range pieces {
		byHash[p.Hash] = p
		hashes[i] = p.Hash[:]
	}
	reply, err := s.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_MissingChunks{MissingChunks: &flarefsv1.MissingChunks{Hashes: hashes}}})
	if err != nil {
		return nil, fmt.Errorf("asking which chunks are missing: %w", err)
	}
	missing := reply.GetMissingChunks().GetMissing()
	out := make([]work.Piece, 0, len(missing))
	for _, m := range missing {
		var h [32]byte
		if copy(h[:], m) != 32 {
			return nil, errors.New("the server listed a missing chunk with a bad hash")
		}
		p, ok := byHash[h]
		if !ok {
			return nil, errors.New("the server listed a missing chunk that wasn't asked about")
		}
		out = append(out, p)
	}
	return out, nil
}

// samePieces says whether a and b are the same content.
func samePieces(a, b []work.Piece) bool {
	return slices.EqualFunc(a, b, func(x, y work.Piece) bool {
		return x.Hash == y.Hash && x.Length == y.Length && x.Offset == y.Offset
	})
}

// cachedExtents returns pieces as the extent cache has them.
func cachedExtents(pieces []work.Piece) []data.Extent {
	extents := make([]data.Extent, len(pieces))
	for i, p := range pieces {
		extents[i] = data.Extent{Hash: p.Hash, Offset: p.Offset, Length: p.Length}
	}
	return extents
}

// holds says whether r's content is pieces, of size bytes.
func holds(r *flarefsv1.GetExtentsResult, size int64, pieces []work.Piece) bool {
	if r.GetSize() != uint64(size) || len(r.GetExtents()) != len(pieces) {
		return false
	}
	for i, e := range r.GetExtents() {
		if e.GetLength() != pieces[i].Length || !bytes.Equal(e.GetSha256(), pieces[i].Hash[:]) {
			return false
		}
	}
	return true
}
