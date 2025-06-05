package metadata

import (
	"fmt"
	"time"

	"github.com/andrewheberle/flarefs/pkg/chunked"
	"github.com/winfsp/cgofuse/fuse"
)

type Metadata struct {
	name  string
	atime time.Time
	ctime time.Time
	mtime time.Time
	isdir bool
	nlink uint32

	chunks []chunked.Chunk
}

func NewMetadata(name string, chunks []chunked.Chunk) *Metadata {
	// basic metadata values
	meta := &Metadata{
		name:   name,
		chunks: chunks,
		atime:  time.Now(),
		ctime:  time.Now(),
		mtime:  time.Now(),
		nlink:  1,
	}

	// set values for a directory
	if chunks == nil {
		meta.isdir = true
		meta.nlink = 2
	}
	return meta
}

func (m *Metadata) Name() string {
	return m.name
}

func (m *Metadata) IsDir() bool {
	return m.isdir
}

func (m *Metadata) Atime() time.Time {
	return m.atime
}

func (m *Metadata) Ctime() time.Time {
	return m.ctime
}

func (m *Metadata) Mtime() time.Time {
	return m.mtime
}

func (m *Metadata) Chunks() []chunked.Chunk {
	return m.chunks
}

func (m *Metadata) Update(chunks []chunked.Chunk) {
	m.chunks = chunks
}

func (m *Metadata) File(store chunked.Store) *chunked.File {
	if m.isdir {
		return nil
	}

	return chunked.NewFile(m, store)
}

func (m *Metadata) WritableFile(store chunked.Store) (*chunked.WritableFile, error) {
	if m.isdir {
		return nil, fmt.Errorf("not a file")
	}

	return chunked.NewFile(m, store).Writable()
}

func (m *Metadata) Size() int64 {
	if m.isdir {
		return 0
	}

	chunks := m.Chunks()

	return int64(chunks[len(chunks)-1].Offset + chunks[len(chunks)-1].Length)
}

func (m *Metadata) Mode() uint32 {
	if m.isdir {
		return fuse.S_IFDIR | 0777
	}

	return fuse.S_IFREG | 0666
}

func (m *Metadata) Flags() uint32 {
	if m.isdir {
		return DirFlags()
	}

	return FileFlags()
}

func (m *Metadata) Nlink() uint32 {
	return m.nlink
}

func (m *Metadata) Stat_t() fuse.Stat_t {
	return fuse.Stat_t{
		Mode:     m.Mode(),
		Size:     m.Size(),
		Flags:    m.Flags(),
		Nlink:    m.Nlink(),
		Atim:     fuse.NewTimespec(m.Atime()),
		Ctim:     fuse.NewTimespec(m.Ctime()),
		Mtim:     fuse.NewTimespec(m.Mtime()),
		Birthtim: fuse.NewTimespec(m.Ctime()),
	}
}
