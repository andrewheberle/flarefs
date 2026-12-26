package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sync"
	"time"
)

// store keeps a Backup's files by name: a folder on this machine, or a
// bucket. Names have / between their parts, as in io/fs. The error for a file
// that isn't there wraps fs.ErrNotExist.
type store interface {
	// put writes a file, over any that has the name, with all of body: it
	// starts from body's start, wherever body is. Once it returns, the file is
	// durable, and until then the name has what it had.
	put(ctx context.Context, name string, body io.ReadSeeker, size int64) error
	// get reads n bytes of a file from the offset at, or up to its end if n
	// is negative. The caller closes it.
	get(ctx context.Context, name string, at, n int64) (io.ReadCloser, error)
	// size returns a file's size.
	size(ctx context.Context, name string) (int64, error)
	// delete deletes a file, if it's there.
	delete(ctx context.Context, name string) error
	// list returns what's directly in a folder: nothing if it isn't there.
	list(ctx context.Context, dir string) ([]stored, error)
}

// stored is a file or folder that a store lists.
type stored struct {
	name string
	// The rest is what a bucket says. A folder on this machine leaves it out,
	// as it would have to look at each file.
	folder   bool
	size     int64
	modified time.Time
}

// errStore is a store that didn't do what was asked, as when a bucket can't
// be reached. It says nothing about the Backup, so it's never taken for a
// missing or damaged file.
var errStore = errors.New("using the bucket")

// errLocked is a bucket refusing to delete or replace an object, as one that
// locks objects does.
var errLocked = errors.New("the bucket refused it")

// readAll reads a whole file of at most limit bytes.
func readAll(ctx context.Context, s store, name string, limit int64) ([]byte, error) {
	body, err := s.get(ctx, name, 0, -1)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store says what failed.
	}
	defer func() { _ = body.Close() }()
	b, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err //nolint:wrapcheck // as above.
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("it has over %d bytes", limit)
	}
	return b, nil
}

// maxSmallFile is more than any file of a Backup that's read into memory: the
// largest is a manifest that names every chunk as missing.
const maxSmallFile = 1 << 30

// storeFS reads a store as an fs.FS, for a Reader. Its files can be read at
// an offset.
type storeFS struct {
	// ctx is the command's, as io/fs has no place for one.
	ctx   context.Context //nolint:containedctx // see above.
	store store
}

// within returns files, reading a bucket only until ctx ends, which can be
// before the command's does: a restore is stopped by itself, and a bucket that
// doesn't answer is asked again for minutes.
func within(ctx context.Context, files fs.FS) fs.FS {
	if s, ok := files.(storeFS); ok {
		s.ctx = ctx
		return s
	}
	return files
}

func (s storeFS) Open(name string) (fs.File, error) {
	body, err := s.store.get(s.ctx, name, 0, -1)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store says what failed.
	}
	return &storeFile{ReadCloser: body, fs: s, name: name}, nil
}

func (s storeFS) ReadFile(name string) ([]byte, error) {
	return readAll(s.ctx, s.store, name, maxSmallFile)
}

func (s storeFS) Stat(name string) (fs.FileInfo, error) {
	size, err := s.store.size(s.ctx, name)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store says what failed.
	}
	return storedInfo{stored{name: name, size: size}}, nil
}

func (s storeFS) ReadDir(name string) ([]fs.DirEntry, error) {
	files, err := s.store.list(s.ctx, name)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store says what failed.
	}
	entries := make([]fs.DirEntry, len(files))
	for i, f := range files {
		entries[i] = fs.FileInfoToDirEntry(storedInfo{f})
	}
	return entries, nil
}

// storeFile is a file of a storeFS.
type storeFile struct {
	io.ReadCloser

	fs   storeFS
	name string
}

func (f *storeFile) Stat() (fs.FileInfo, error) { return f.fs.Stat(f.name) }

func (f *storeFile) ReadAt(b []byte, at int64) (int, error) {
	body, err := f.fs.store.get(f.fs.ctx, f.name, at, int64(len(b)))
	if err != nil {
		return 0, err //nolint:wrapcheck // the store says what failed.
	}
	defer func() { _ = body.Close() }()
	n, err := io.ReadFull(body, b)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = io.EOF
	}
	return n, err //nolint:wrapcheck // io.EOF has to reach the caller as it is.
}

// storedInfo is a stored file as io/fs describes one.
type storedInfo struct{ f stored }

func (i storedInfo) Name() string       { return i.f.name }
func (i storedInfo) Size() int64        { return i.f.size }
func (i storedInfo) ModTime() time.Time { return i.f.modified }
func (i storedInfo) IsDir() bool        { return i.f.folder }
func (i storedInfo) Sys() any           { return nil }
func (i storedInfo) Mode() fs.FileMode {
	if i.f.folder {
		return fs.ModeDir
	}
	return 0
}

// tempFile is a file on this machine that goes once it's closed.
type tempFile struct{ *os.File }

// newTempFile makes one in dir, or in the system's temporary folder if dir is
// empty. Only this user can read it.
func newTempFile(dir string) (tempFile, error) {
	f, err := os.CreateTemp(dir, "flarefs-backup-*")
	if err != nil {
		return tempFile{}, fmt.Errorf("making a temporary file: %w", err)
	}
	// Where a file can be removed while it's open, as on Linux, a run that's
	// killed leaves nothing. Elsewhere this fails, and Close removes it.
	_ = os.Remove(f.Name())
	return tempFile{f}, nil
}

func (f tempFile) Close() error {
	err := f.File.Close()
	_ = os.Remove(f.Name())
	return err //nolint:wrapcheck // the file says what failed.
}

// copyToTemp copies a store's file to a temporary one, and returns it at its
// start.
func copyToTemp(ctx context.Context, s store, name, dir string) (_ tempFile, err error) {
	body, err := s.get(ctx, name, 0, -1)
	if err != nil {
		return tempFile{}, err //nolint:wrapcheck // the store says what failed.
	}
	defer func() { _ = body.Close() }()
	f, err := newTempFile(dir)
	if err != nil {
		return tempFile{}, fmt.Errorf("%w: %w", errStore, err)
	}
	defer func() {
		if err != nil {
			_ = f.Close()
		}
	}()
	if _, err := io.Copy(f, body); err != nil {
		return tempFile{}, fmt.Errorf("%w: making a temporary copy: %w", errStore, err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return tempFile{}, fmt.Errorf("%w: reading a temporary copy: %w", errStore, err)
	}
	return f, nil
}

// eachOf calls do with each number under n, up to atOnce at a time, and
// returns the first error, which stops the rest.
func eachOf(ctx context.Context, n, atOnce int, do func(ctx context.Context, i int) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	next := make(chan int)
	var workers sync.WaitGroup
	for range min(max(atOnce, 1), n) {
		workers.Go(func() {
			for i := range next {
				if err := do(ctx, i); err != nil {
					cancel(err)
					return
				}
			}
		})
	}
feeding:
	for i := range n {
		select {
		case next <- i:
		case <-ctx.Done():
			break feeding
		}
	}
	close(next)
	workers.Wait()
	return context.Cause(ctx) //nolint:wrapcheck // do's error, or why the caller stopped it.
}
