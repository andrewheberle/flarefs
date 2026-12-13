package data

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/andrewheberle/flarefs/client/internal/tracing"
	"go.opentelemetry.io/otel/attribute"
)

// Holder gives the chunks a chunk cache holds, without fetching them.
type Holder interface {
	// Cached returns the chunk, or ErrNotCached if it isn't held.
	Cached(ctx context.Context, hash [32]byte) ([]byte, error)
}

// Healer uploads the chunks a Volume has lost that this Device still holds
// in its chunk cache, when the server asks after a garbage collection run
// (ADR 0030). The server stores each afresh. Healing is best effort: a
// chunk it doesn't hold is ignored, and one that fails to upload is logged
// and dropped, as the server asks again after its next run if it's still
// lost.
type Healer struct {
	chunks Holder
	up     Uploader
	log    *slog.Logger

	// busy is set while a list is being worked through.
	busy atomic.Bool
	wg   sync.WaitGroup
}

// NewHealer returns a Healer that uploads chunks from chunks through up.
func NewHealer(chunks Holder, up Uploader, logger *slog.Logger) *Healer {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Healer{chunks: chunks, up: up, log: logger}
}

// Heal starts uploading, in the background, each chunk of hashes, the lost
// chunks' SHA-256, that the chunk cache holds, one at a time, and returns at
// once. A list that arrives while an earlier one is still being worked
// through is dropped: the server sends the chunks still lost again after
// its next run. The uploads stop when ctx ends.
func (h *Healer) Heal(ctx context.Context, hashes [][]byte) {
	if len(hashes) == 0 || !h.busy.CompareAndSwap(false, true) {
		return
	}
	h.wg.Go(func() {
		defer h.busy.Store(false)
		h.heal(ctx, hashes)
	})
}

// Wait returns once the uploads Heal started have finished.
func (h *Healer) Wait() {
	h.wg.Wait()
}

// heal uploads each chunk of hashes the chunk cache holds, and logs what it
// did. A chunk's hash stays out of the log, as it would confirm a known file.
func (h *Healer) heal(ctx context.Context, hashes [][]byte) {
	var err error
	ctx, span := tracing.Start(ctx, "heal lost chunks")
	defer tracing.End(span, &err)
	var held, uploaded, failed int
	for _, raw := range hashes {
		if ctx.Err() != nil {
			err = ctx.Err()
			break
		}
		var hash [32]byte
		if len(raw) != len(hash) {
			h.log.WarnContext(ctx, "ignoring a lost chunk the server named with a bad hash", slog.Int("bytes", len(raw)))
			continue
		}
		copy(hash[:], raw)
		b, cerr := h.chunks.Cached(ctx, hash)
		if errors.Is(cerr, ErrNotCached) {
			continue
		}
		held++
		if cerr != nil {
			failed++
			h.log.WarnContext(ctx, "reading a lost chunk from the cache", slog.Any("err", cerr))
			continue
		}
		if uerr := h.up.Upload(ctx, hash, b); uerr != nil {
			failed++
			h.log.WarnContext(ctx, "uploading a lost chunk", slog.String("err", withoutHash(uerr, hash)))
			continue
		}
		uploaded++
	}
	if span.IsRecording() {
		span.SetAttributes(attribute.Int("flarefs.chunks", len(hashes)), attribute.Int("flarefs.held", held),
			attribute.Int("flarefs.uploaded", uploaded), attribute.Int("flarefs.failed", failed))
	}
	h.log.InfoContext(ctx, "the server asked for lost chunks",
		slog.Int("lost", len(hashes)), slog.Int("held", held), slog.Int("uploaded", uploaded), slog.Int("failed", failed))
}

// withoutHash is err's text with the chunk's hash taken out, as an upload's
// error can name it, in its own text or its URL, and a hash in the log
// would confirm a known file.
func withoutHash(err error, hash [32]byte) string {
	return strings.ReplaceAll(err.Error(), hex.EncodeToString(hash[:]), "<chunk>")
}
