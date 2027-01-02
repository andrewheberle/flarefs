package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// event is a line of the log. It names programs and the harness's own
// files, and nothing else: the maintainer posts it in public.
type event struct {
	Time    string `json:"time"`
	Op      string `json:"op"` // start, mark, open, close or stop
	Section string `json:"section,omitempty"`
	ID      uint64 `json:"id,omitempty"`
	Program string `json:"program,omitempty"`
	File    string `json:"file,omitempty"`
	Folder  bool   `json:"folder,omitempty"`
	// Data is whether the open asked to read or write the content, rather
	// than only the attributes.
	Data bool `json:"data,omitempty"`
	// Bytes is what was read through the open, and Covered how much of the
	// file that was, counting nothing twice.
	Bytes   uint64 `json:"bytes,omitempty"`
	Covered uint64 `json:"covered,omitempty"`
	Size    uint64 `json:"size,omitempty"`
	Listed  bool   `json:"listed,omitempty"`
	Wrote   bool   `json:"wrote,omitempty"`
	Note    string `json:"note,omitempty"`
}

type recorder struct {
	mu      sync.Mutex
	enc     *json.Encoder
	tree    *tree
	section string
	last    uint64
	opens   map[uint64]*handle
	onStop  func() // called once, by the mark "stop"
}

func newRecorder(w io.Writer, t *tree) *recorder {
	return &recorder{enc: json.NewEncoder(w), tree: t, section: "start", opens: map[uint64]*handle{}}
}

func (r *recorder) writeLocked(e event) {
	e.Time = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	// The log is a local file. If it can't be written there's nobody to tell.
	_ = r.enc.Encode(e)
}

func (r *recorder) note(op, note string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writeLocked(event{Op: op, Note: note})
}

// mark starts a section of the log: an open belongs to the section it was
// made in, however long it lasts.
func (r *recorder) mark(section string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.section == section {
		return
	}
	r.section = section
	r.writeLocked(event{Op: "mark", Section: section})
	if section == "stop" && r.onStop != nil {
		r.onStop()
		r.onStop = nil
	}
}

// shown is the name of n in the log.
func (r *recorder) shown(n *node) string {
	if n.label != "" {
		return n.label
	}
	r.tree.mu.Lock()
	defer r.tree.mu.Unlock()
	if n.dir {
		return "(other folder)"
	}
	ext := strings.ToLower(path.Ext(n.name))
	if !knownExt[ext] {
		ext = ""
	}
	return "(other file)" + ext
}

// knownExt is the extensions the log may show. Anything else could be part of
// somebody's name for a file, as in ".jane".
var knownExt = map[string]bool{
	".docx": true, ".xlsx": true, ".pdf": true, ".txt": true, ".jpg": true, ".png": true,
	".exe": true, ".com": true, ".ini": true, ".db": true, ".inf": true, ".lnk": true, ".tmp": true,
}

// handle is an open file or folder.
type handle struct {
	r     *recorder
	e     event
	node  *node
	pages map[uint64]bool
}

const pageSize = 4096

func (r *recorder) open(program string, n *node, data bool) *handle {
	file := r.shown(n)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last++
	h := &handle{r: r, node: n, pages: map[uint64]bool{}, e: event{
		ID: r.last, Section: r.section, Program: program, File: file, Folder: n.dir, Data: data}}
	r.opens[h.e.ID] = h
	e := h.e
	e.Op = "open"
	r.writeLocked(e)
	return h
}

// read records n bytes read at off.
func (h *handle) read(off uint64, n int) {
	if n <= 0 {
		return
	}
	h.r.mu.Lock()
	defer h.r.mu.Unlock()
	h.e.Bytes += uint64(n)
	for p := off / pageSize; p <= (off+uint64(n)-1)/pageSize; p++ {
		h.pages[p] = true
	}
}

func (h *handle) listed() { h.r.mu.Lock(); h.e.Listed = true; h.r.mu.Unlock() }
func (h *handle) wrote()  { h.r.mu.Lock(); h.e.Wrote = true; h.r.mu.Unlock() }

func (h *handle) close() {
	h.r.tree.mu.Lock()
	size := uint64(len(h.node.data))
	h.r.tree.mu.Unlock()
	h.r.mu.Lock()
	defer h.r.mu.Unlock()
	if h.r.opens[h.e.ID] == nil {
		return
	}
	delete(h.r.opens, h.e.ID)
	e := h.e
	e.Op = "close"
	e.Size = size
	e.Covered = min(uint64(len(h.pages))*pageSize, e.Bytes, size)
	h.r.writeLocked(e)
}

// finish records what the opens that were never closed have read.
func (r *recorder) finish() {
	r.mu.Lock()
	var left []*handle
	for _, h := range r.opens {
		left = append(left, h)
	}
	r.mu.Unlock()
	for _, h := range left {
		h.close()
	}
	r.note("stop", "")
}

const markPrefix = "s9-mark-"

var markName = regexp.MustCompile(`^[\\/]` + markPrefix + `([a-z0-9-]{1,40})$`)

// markIn returns the section that looking for name starts, if any. Looking
// for a file is the one thing any program can do on any system, so it's how
// the scripts tell the program where they are.
func markIn(name string) string {
	m := markName.FindStringSubmatch(name)
	if m == nil {
		return ""
	}
	return m[1]
}

// row is what one program did in one section.
type row struct {
	Section, Program string
	Opens            int
	Files            int // different files opened
	ReadFiles        int // of those, how many it read from
	WholeFiles       int // and how many one open read whole
	Folders          int // different folders listed
	Bytes            uint64
}

// summarize adds up a log.
func summarize(rd io.Reader) ([]row, error) {
	type key struct{ section, program string }
	type seen struct{ files, read, whole, folders map[string]bool }
	rows := map[key]*row{}
	sets := map[key]*seen{}
	sc := bufio.NewScanner(rd)
	for sc.Scan() {
		var e event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("reading the log: %w", err)
		}
		if e.Op != "close" {
			continue
		}
		k := key{e.Section, e.Program}
		if rows[k] == nil {
			rows[k] = &row{Section: e.Section, Program: e.Program}
			sets[k] = &seen{map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}}
		}
		w, s := rows[k], sets[k]
		w.Opens++
		w.Bytes += e.Bytes
		if e.Folder {
			if e.Listed {
				s.folders[e.File] = true
			}
			continue
		}
		s.files[e.File] = true
		if e.Bytes > 0 {
			s.read[e.File] = true
			if e.Covered >= e.Size {
				s.whole[e.File] = true
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading the log: %w", err)
	}
	var out []row
	for k, w := range rows {
		s := sets[k]
		w.Files, w.ReadFiles, w.WholeFiles, w.Folders = len(s.files), len(s.read), len(s.whole), len(s.folders)
		out = append(out, *w)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Section != out[j].Section {
			return out[i].Section < out[j].Section
		}
		return out[i].Program < out[j].Program
	})
	return out, nil
}

func printRows(w io.Writer, rows []row) {
	fmt.Fprintln(w, "| Section | Program | Opens | Files opened | Files read | Read whole | Folders listed | MB read |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|")
	for _, r := range rows {
		fmt.Fprintf(w, "| %s | %s | %d | %d | %d | %d | %d | %.2f |\n",
			r.Section, r.Program, r.Opens, r.Files, r.ReadFiles, r.WholeFiles, r.Folders, float64(r.Bytes)/1e6)
	}
}
