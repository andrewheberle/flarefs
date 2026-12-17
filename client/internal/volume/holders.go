package volume

import (
	"context"
	"log/slog"
	"sync"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// holdersEvery is how often a refused open of one file looks up and logs
// who has it open: once is enough to find who to ask, and a program that
// retries its open shouldn't double its calls.
const holdersEvery = time.Minute

// holdersLogged notes when each file's holders were last logged.
type holdersLogged struct {
	mu   sync.Mutex
	last map[uint64]time.Time
}

// due reports whether id's holders are due to be logged at now, and notes
// that they are.
func (l *holdersLogged) due(id uint64, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil {
		l.last = map[uint64]time.Time{}
	}
	if t, ok := l.last[id]; ok && now.Sub(t) < holdersEvery {
		return false
	}
	if len(l.last) >= 1024 {
		for k, t := range l.last {
			if now.Sub(t) >= holdersEvery {
				delete(l.last, k)
			}
		}
	}
	l.last[id] = now
	return true
}

// logHolders logs who has the file id at path open, after the server
// refused to open it for writing here with a Sharing violation: another
// Session has it open for writing (ADR 0043), or its Share mode denies
// this open. Only the file's holders with write access, or all of them if
// none has it, are named.
func (f *FS) logHolders(ctx context.Context, id uint64, path []string) {
	if id == 0 || !f.holdersLogged.due(id, f.now()) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	reply, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ListHolders{ListHolders: &flarefsv1.ListHolders{Id: id}}})
	if err != nil {
		f.log.DebugContext(ctx, "can't find who has a file open", tracing.LogPath("file", path), slog.Any("err", err))
		return
	}
	all := reply.GetListHolders().GetHolders()
	var writers []*flarefsv1.Holder
	for _, h := range all {
		if h.GetAccess().GetWrite() {
			writers = append(writers, h)
		}
	}
	if len(writers) > 0 {
		for _, h := range writers {
			f.log.InfoContext(ctx, "can't open a file for writing: another machine has it open for writing, and one at a time can",
				tracing.LogPath("file", path), slog.String("principal", h.GetPrincipal()), slog.String("machine", h.GetMachine()))
		}
		return
	}
	for _, h := range all {
		f.log.InfoContext(ctx, "can't open a file for writing: another machine has it open, and its sharing doesn't allow it",
			tracing.LogPath("file", path), slog.String("principal", h.GetPrincipal()), slog.String("machine", h.GetMachine()))
	}
}

// refusedWriter logs who holds the file at path, if err is the server's
// Sharing violation for an open for writing; id is the file's ID, or 0 to
// find it from the path.
func (f *FS) refusedWriter(ctx context.Context, err error, id uint64, path []string) {
	if code(err) != flarefsv1.Code_CODE_SHARING_VIOLATION {
		return
	}
	if id == 0 {
		e, rerr := f.Resolve(ctx, path)
		if rerr != nil {
			return
		}
		id = e.ID
	}
	f.logHolders(ctx, id, path)
}
