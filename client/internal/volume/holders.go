package volume

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/logattr"
	"github.com/andrewheberle/flarefs/client/internal/tracing"
)

// holdersEvery is how often a refused open of one file looks up and logs
// who has it open: once is enough to find who to ask, and a program that
// retries its open shouldn't double its calls.
const holdersEvery = time.Minute

// holdersLogged notes when each file's holders were last logged, by its
// ID or, before the ID is known, its path.
type holdersLogged struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// due reports whether key's holders are due to be logged at now, and notes
// that they are.
func (l *holdersLogged) due(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last == nil {
		l.last = map[string]time.Time{}
	}
	if t, ok := l.last[key]; ok && now.Sub(t) < holdersEvery {
		return false
	}
	if len(l.last) >= 1024 {
		for k, t := range l.last {
			if now.Sub(t) >= holdersEvery {
				delete(l.last, k)
			}
		}
	}
	l.last[key] = now
	return true
}

// logHolders logs who has the file id at path open, in the background,
// after the server refused to open it for writing here with a Sharing
// violation: another Session has it open for writing (ADR 0043), or a Share
// mode denies this open. The list includes this Session's own Handles, and doesn't say which
// Session's caused the refusal, so each holder is logged with its access.
func (f *FS) logHolders(ctx context.Context, id uint64, path []string) {
	if id == 0 || !f.holdersLogged.due("id:"+strconv.FormatUint(id, 10), f.now()) {
		return
	}
	f.listHolders(ctx, id, path)
}

// listHolders asks the server who has the file id open and logs them, in
// the background: only the log needs the answer, so the refused open
// doesn't wait a round trip for it (#472). It goes on after ctx is
// cancelled, as the open's is once it's answered.
func (f *FS) listHolders(ctx context.Context, id uint64, path []string) {
	ctx = context.WithoutCancel(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		f.logHoldersOf(ctx, id, path)
	}()
}

// logHoldersOf is listHolders' call and its log lines.
func (f *FS) logHoldersOf(ctx context.Context, id uint64, path []string) {
	reply, err := f.call.Call(ctx, &flarefsv1.ClientMessage{Call: &flarefsv1.ClientMessage_ListHolders{ListHolders: &flarefsv1.ListHolders{Id: id}}})
	if err != nil {
		f.log.DebugContext(ctx, "can't find who has a file open", tracing.LogPath("file", path), slog.Any("err", err))
		return
	}
	for _, h := range reply.GetListHolders().GetHolders() {
		access := "reading"
		if h.GetAccess().GetWrite() {
			access = "writing"
		}
		f.log.InfoContext(ctx, "can't open a file for writing, as it's open elsewhere: one machine at a time can write it, and Share modes can refuse others",
			tracing.LogPath("file", path), logattr.Local("principal", h.GetPrincipal()), logattr.Local("machine", h.GetMachine()), slog.String("open_for", access))
	}
}

// refusedWriter logs who holds the file at path, if err is the server's
// Sharing violation for an open for writing; id is the file's ID, or 0 to
// find it from the path, which it does before it returns, while the caller
// still has the folder cached. It's limited before any lookup, so a program
// retrying a refused open doesn't list the folder or the holders each time.
func (f *FS) refusedWriter(ctx context.Context, err error, id uint64, path []string) {
	if code(err) != flarefsv1.Code_CODE_SHARING_VIOLATION {
		return
	}
	if id != 0 {
		f.logHolders(ctx, id, path)
		return
	}
	if !f.holdersLogged.due("path:"+strings.Join(path, "/"), f.now()) {
		return
	}
	e, rerr := f.Resolve(ctx, path)
	if rerr != nil {
		return
	}
	f.listHolders(ctx, e.ID, path)
}
