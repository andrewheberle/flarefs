package meta

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"github.com/andrewheberle/flarefs/client/internal/vfs"
	"google.golang.org/protobuf/proto"
)

// A Cache's folder listings can be kept across restarts (ADR 0048):
// ExportListings encodes them, and ImportListings loads them into the
// Cache of a later mount, which catches them up from the changes log. The
// encoding is the root's entry, if it's known, then each listing as its
// folder's ID, its number of entries, and each entry as the server sends
// it, each number a uvarint and each entry after its length:
//
//	root    = 0 | 1 len entry
//	listing = folder count (len entry){count}
//
// A change to it needs a new version of the file it's kept in.

// maxKept is the most entries ExportListings keeps. The limit stands
// until the Cache itself is bounded (ADR 0048).
const maxKept = 200_000

// errKept is kept listings that don't decode.
var errKept = errors.New("the kept listings are damaged")

// keptListing is a folder's listing as it's kept.
type keptListing struct {
	folder  uint64
	entries []vfs.Entry
}

// ExportListings encodes the folder listings the Cache holds whole, with
// their entries, and the root's entry, for ImportListings. It takes the
// most recently used first, up to maxKept entries, leaving out whole a
// listing that would pass the limit, as one with names missing would
// answer "not found" wrongly.
func (c *Cache) ExportListings() []byte {
	c.mu.Lock()
	var root *vfs.Entry
	if n := c.nodes[vfs.RootID]; n != nil && n.entry != nil {
		e := *n.entry
		root = &e
	}
	type cached struct {
		folder uint64
		l      *listing
	}
	byUse := make([]cached, 0, len(c.dirs))
	for folder, l := range c.dirs {
		byUse = append(byUse, cached{folder, l})
	}
	slices.SortFunc(byUse, func(a, b cached) int { return cmp.Compare(b.l.used, a.l.used) })
	var listings []keptListing
	n := 0
	for _, k := range byUse {
		if n+len(k.l.order) > maxKept {
			continue
		}
		if entries, ok := c.entriesLocked(k.folder, k.l); ok {
			listings = append(listings, keptListing{k.folder, entries})
			n += len(entries)
		}
	}
	c.mu.Unlock()

	var b []byte
	if root == nil {
		b = binary.AppendUvarint(b, 0)
	} else {
		b = appendEntry(binary.AppendUvarint(b, 1), *root)
	}
	for _, l := range listings {
		b = binary.AppendUvarint(b, l.folder)
		b = binary.AppendUvarint(b, uint64(len(l.entries)))
		for _, e := range l.entries {
			b = appendEntry(b, e)
		}
	}
	return b
}

// entriesLocked returns the entries of the folder's listing l, if it has
// every one, each placed in it. c.mu is held.
func (c *Cache) entriesLocked(folder uint64, l *listing) ([]vfs.Entry, bool) {
	entries := make([]vfs.Entry, 0, len(l.order))
	for _, id := range l.order {
		n := c.nodes[id]
		if n == nil || n.entry == nil || n.entry.Parent != folder || n.entry.Name != n.name {
			return nil, false
		}
		entries = append(entries, *n.entry)
	}
	return entries, true
}

// ImportListings loads listings ExportListings encoded into the Cache, in
// place of any it has of the same folders, in the order they were last
// used in. If they don't decode, it loads none.
func (c *Cache) ImportListings(b []byte) error {
	d := decoder{b: b}
	var root *vfs.Entry
	if d.uvarint() == 1 {
		e := d.entry()
		root = &e
	}
	var listings []keptListing
	for d.err == nil && len(d.b) > 0 {
		folder, count := d.uvarint(), d.uvarint()
		if count > uint64(len(d.b)) {
			d.fail()
		}
		l := keptListing{folder: folder}
		for range count {
			e := d.entry()
			if d.err == nil && e.Parent != folder {
				d.fail()
			}
			if d.err != nil {
				break
			}
			l.entries = append(l.entries, e)
		}
		listings = append(listings, l)
	}
	if d.err != nil {
		return d.err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	if root != nil {
		if n := c.nodes[vfs.RootID]; n != nil {
			n.entry = root
		}
	}
	// The least recently used first, so each is stored as used after it.
	for _, l := range slices.Backward(listings) {
		c.storeListing(l.folder, l.entries)
	}
	return nil
}

// appendEntry appends e, as the server sends it, after its length.
func appendEntry(b []byte, e vfs.Entry) []byte {
	pb := &flarefsv1.Entry{
		Id:            e.ID,
		Parent:        e.Parent,
		Name:          e.Name,
		Kind:          flarefsv1.Kind_KIND_FILE,
		Size:          e.Size,
		Generation:    e.Generation,
		Attributes:    e.Attributes,
		CreatedNs:     e.Created.UnixNano(),
		WrittenNs:     e.Written.UnixNano(),
		ChangedNs:     e.Changed.UnixNano(),
		DeletePending: e.DeletePending,
	}
	if e.Folder {
		pb.Kind = flarefsv1.Kind_KIND_FOLDER
	}
	b = binary.AppendUvarint(b, uint64(proto.Size(pb)))
	b, _ = proto.MarshalOptions{}.MarshalAppend(b, pb) // an Entry always encodes
	return b
}

// decoder reads what ExportListings encoded, keeping the first error.
type decoder struct {
	b   []byte
	err error
}

func (d *decoder) fail() {
	if d.err == nil {
		d.err = errKept
	}
	d.b = nil
}

func (d *decoder) uvarint() uint64 {
	v, n := binary.Uvarint(d.b)
	if n <= 0 {
		d.fail()
		return 0
	}
	d.b = d.b[n:]
	return v
}

func (d *decoder) entry() vfs.Entry {
	size := d.uvarint()
	if d.err != nil || size > uint64(len(d.b)) {
		d.fail()
		return vfs.Entry{}
	}
	var pb flarefsv1.Entry
	if err := proto.Unmarshal(d.b[:size], &pb); err != nil {
		d.err = fmt.Errorf("%w: %w", errKept, err)
		d.b = nil
		return vfs.Entry{}
	}
	d.b = d.b[size:]
	if pb.GetId() == 0 || (pb.GetId() != vfs.RootID && pb.GetName() == "") {
		d.fail()
	}
	return toEntry(&pb)
}
