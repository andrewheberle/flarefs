package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

const defaultAt = "/tmp/s9"

func systemInfo() string { return "Linux" }

func probe([]string) error { return fmt.Errorf("the probes are for Windows") }

type linuxMount struct{ s *fuse.Server }

func (m linuxMount) unmount() {
	if err := m.s.Unmount(); err != nil {
		fmt.Fprintln(os.Stderr, "s9: unmounting:", err)
	}
}

func mount(o options, t *tree, r *recorder) (mounted, error) {
	s, err := fs.Mount(o.at, &fuseNode{t: t, r: r, n: t.root}, &fs.Options{
		MountOptions: fuse.MountOptions{
			FsName: "s9", Name: o.fsType,
			Options:       []string{"default_permissions"},
			DisableXAttrs: true,
		},
		UID: uint32(os.Getuid()), GID: uint32(os.Getgid()),
	})
	if err != nil {
		return nil, fmt.Errorf("mounting %s: %w", o.at, err)
	}
	return linuxMount{s}, nil
}

// fuseNode serves the tree, read-only.
type fuseNode struct {
	fs.Inode
	t *tree
	r *recorder
	n *node
}

var (
	_ fs.NodeLookuper  = (*fuseNode)(nil)
	_ fs.NodeGetattrer = (*fuseNode)(nil)
	_ fs.NodeReaddirer = (*fuseNode)(nil)
	_ fs.NodeOpener    = (*fuseNode)(nil)
)

// program returns the name of the program making the call.
func program(ctx context.Context) string {
	c, ok := fuse.FromContext(ctx)
	if !ok || c.Pid == 0 {
		return "(unknown)"
	}
	if exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", c.Pid)); err == nil {
		return strings.TrimSuffix(filepath.Base(exe), " (deleted)")
	}
	if comm, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", c.Pid)); err == nil {
		return strings.TrimSpace(string(comm))
	}
	return "(unknown)"
}

func (f *fuseNode) fill(n *node, a *fuse.Attr) {
	f.t.mu.Lock()
	defer f.t.mu.Unlock()
	a.Ino = n.id
	a.Mode = syscall.S_IFREG | 0o600
	if n.dir {
		a.Mode = syscall.S_IFDIR | 0o700
	}
	a.Size = uint64(len(n.data))
	a.SetTimes(nil, &n.written, &n.written)
}

func (f *fuseNode) Getattr(_ context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	f.fill(f.n, &out.Attr)
	return 0
}

func (f *fuseNode) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if f.n == f.t.root {
		if m := markIn("/" + name); m != "" {
			f.r.mark(m)
			return nil, syscall.ENOENT
		}
	}
	for _, c := range f.t.list(f.n) {
		if c.name == name {
			f.fill(c, &out.Attr)
			return f.NewInode(ctx, &fuseNode{t: f.t, r: f.r, n: c}, fs.StableAttr{Mode: out.Mode, Ino: c.id}), 0
		}
	}
	return nil, syscall.ENOENT
}

func (f *fuseNode) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	h := f.r.open(program(ctx), f.n, false)
	h.listed()
	h.close()
	var out []fuse.DirEntry
	for _, c := range f.t.list(f.n) {
		mode := uint32(syscall.S_IFREG)
		if c.dir {
			mode = syscall.S_IFDIR
		}
		out = append(out, fuse.DirEntry{Name: c.name, Mode: mode, Ino: c.id})
	}
	return fs.NewListDirStream(out), 0
}

func (f *fuseNode) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	if flags&syscall.O_ACCMODE != syscall.O_RDONLY {
		return nil, 0, syscall.EROFS
	}
	// The kernel drops what it cached of a file at each open, so every open
	// that reads is seen to.
	return &fuseFile{f: f, h: f.r.open(program(ctx), f.n, true)}, 0, 0
}

type fuseFile struct {
	f *fuseNode
	h *handle
}

var (
	_ fs.FileReader   = (*fuseFile)(nil)
	_ fs.FileReleaser = (*fuseFile)(nil)
)

func (x *fuseFile) Read(_ context.Context, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	n := x.f.t.read(x.f.n, dest, uint64(off))
	x.h.read(uint64(off), n)
	return fuse.ReadResultData(dest[:n]), 0
}

func (x *fuseFile) Release(context.Context) syscall.Errno { x.h.close(); return 0 }
