package scenario

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ConvertOptions say how to turn a Process Monitor capture into a
// scenario.
type ConvertOptions struct {
	// Name is the scenario's name, and Office the Office version captured.
	Name, Office string
	// Root is the captured folder as Process Monitor shows it, such as
	// \\flarefs\VOLUME\Docs: by its UNC path, not the drive letter. It
	// becomes the scenario's working folder, and rows outside it are left
	// out.
	Root string
	// Document is the name of the document in Root, which becomes doc
	// with the same extension.
	Document string
	// Process, if set, keeps only that process's rows, such as
	// WINWORD.EXE. Marks count from any process.
	Process string
	// Repeat and Warmup go into the scenario's header.
	Repeat, Warmup int
}

// ConvertReport says what a conversion did, for the person reviewing it.
type ConvertReport struct {
	// Ops is how many operations the scenario has, and Guesses how many
	// of them chose between several open Handles on the same file.
	Ops, Guesses int
	// Dropped counts the rows left out, by operation or reason.
	Dropped map[string]int
}

// MarkPrefix starts the name a capture looks up to mark where an action
// begins: a lookup of .mark-save in the captured folder starts the action
// save. Process Monitor records the lookup, which fails.
const MarkPrefix = ".mark-"

// largestSeed is the largest seeded file whose upload count is fixed: a
// file of 64 KiB or less is one chunk.
const largestSeed = 64 << 10

// Convert reads a Process Monitor CSV export of Office working in a
// folder, and writes it as a scenario, with neutral names in place of the
// real ones. Process Monitor doesn't say which Handle a row used, so each
// row goes to the latest Handle opened on its file with the access it
// needs, and a comment marks each such guess for review.
func Convert(r io.Reader, w io.Writer, opt ConvertOptions) (*ConvertReport, error) {
	switch {
	case opt.Name == "":
		return nil, errors.New("the scenario needs a name")
	case opt.Root == "":
		return nil, errors.New("the captured folder (root) is needed")
	case opt.Document == "" || strings.ContainsAny(opt.Document, `\/`):
		return nil, errors.New("the document's name, without a folder, is needed")
	}
	// Process Monitor starts its CSV with a byte order mark, which the CSV
	// reader would take as part of the first field.
	br := bufio.NewReader(r)
	if b, err := br.Peek(3); err == nil && string(b) == "\ufeff" {
		_, _ = br.Discard(3)
	}
	cr := csv.NewReader(br)
	cr.FieldsPerRecord = -1
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("reading the capture's header: %w", err)
	}
	col := map[string]int{}
	for i, h := range header {
		col[h] = i
	}
	need := []string{"Operation", "Path", "Result", "Detail"}
	if opt.Process != "" {
		need = append(need, "Process Name")
	}
	for _, n := range need {
		if _, ok := col[n]; !ok {
			return nil, fmt.Errorf("the capture has no %q column: export it from Process Monitor as CSV", n)
		}
	}
	c := newConverter(opt)
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading the capture: %w", err)
		}
		get := func(name string) string {
			if i, ok := col[name]; ok && i < len(rec) {
				return rec[i]
			}
			return ""
		}
		line, _ := cr.FieldPos(0)
		row := pmRow{line: line, process: get("Process Name"), op: get("Operation"), path: get("Path"), result: get("Result"), detail: parseDetail(get("Detail"))}
		if err := c.row(row); err != nil {
			return nil, fmt.Errorf("capture line %d (%s): %w", line, row.op, err)
		}
	}
	if len(c.actions) == 0 {
		return nil, fmt.Errorf("the capture has no marks: look up %s<action> in the captured folder before each action (scenarios/README.md)", MarkPrefix)
	}
	if err := c.write(w); err != nil {
		return nil, err
	}
	return &ConvertReport{Ops: c.ops, Guesses: c.guesses, Dropped: c.dropped}, nil
}

// pmRow is one row of the capture.
type pmRow struct {
	line                      int
	process, op, path, result string
	detail                    map[string]string
}

type converter struct {
	opt ConvertOptions
	// root and doc are lower case, as Windows compares names.
	root, doc string
	actions   []*convAction
	cur       *convAction
	// names maps a lower-case name in the capture to its neutral name.
	names   map[string]string
	counter int
	// files are what's known of each path, by its lower-case path
	// relative to root, in the order first seen.
	files   map[string]*convFile
	order   []string
	handles []*convHandle
	dropped map[string]int
	ops     int
	guesses int
	// windowsOnly is set by a status Linux can't give.
	windowsOnly bool
}

type convAction struct {
	name  string
	lines []string
}

// convFile is what's known of a path in the capture.
type convFile struct {
	tmpl string
	// existed says it was there before the capture's first action, so the
	// setup makes it, a folder if dir.
	existed, dir bool
	// size is the largest size seen before the capture first wrote to or
	// replaced it: the size the setup seeds.
	size    int64
	written bool
}

// convHandle is a Handle open in the capture.
type convHandle struct {
	name string
	// rel is the file's lower-case path now, and opened its path when the
	// Handle was opened: Process Monitor may name a renamed file by
	// either.
	rel, opened string
	access      Bits
	listed      bool
	// wrote says the application wrote through this Handle.
	wrote bool
	// internal marks the open a rename makes of the folder it renames
	// into, which the replay's rename makes itself.
	internal bool
	// sized is a size this Handle set with nothing written after it, the
	// sign of content written through a mapped view.
	sized *sizedFile
}

// sizedFile is where a write goes if a Handle closes without writing
// after it set the file's size: a placeholder line in an action.
type sizedFile struct {
	action *convAction
	index  int
	line   int
	size   int64
}

func newConverter(opt ConvertOptions) *converter {
	return &converter{
		opt:     opt,
		root:    strings.TrimSuffix(strings.ToLower(opt.Root), `\`),
		doc:     strings.ToLower(opt.Document),
		names:   map[string]string{},
		files:   map[string]*convFile{},
		dropped: map[string]int{},
	}
}

// relative returns p's path relative to the captured folder, or false if
// it's outside it.
func (c *converter) relative(p string) (string, bool) {
	lp := strings.ToLower(p)
	switch {
	case lp == c.root:
		return "", true
	case strings.HasPrefix(lp, c.root+`\`):
		return p[len(c.root)+1:], true
	}
	return "", false
}

// The results whose rows are left out: the call is made again another
// way, it ends a listing, or the file system refused a name the scenario
// can't give.
var droppedResults = map[string]bool{
	"FAST IO DISALLOWED": true, "NO MORE FILES": true, "OPLOCK NOT GRANTED": true,
	"CANCELLED": true, "REPARSE": true,
	// Windows asks for POSIX deletes and renames with the Ex classes, and
	// makes the call again with the older class when a file system refuses.
	"INVALID PARAMETER": true,
	// A name the file system refused, which Process Monitor may show
	// without the part refused, such as a stream.
	"NAME INVALID": true,
}

var results = map[string]Status{
	"SUCCESS": OK, "END OF FILE": OK, "BUFFER OVERFLOW": OK,
	"NAME NOT FOUND": NotFound, "PATH NOT FOUND": NotFound, "NO SUCH FILE": NotFound,
	"NAME COLLISION": Exists, "SHARING VIOLATION": Sharing, "DELETE PENDING": DeletePending,
	"ACCESS DENIED": Denied, "CANNOT DELETE": Denied, "DIRECTORY NOT EMPTY": NotEmpty,
	"FILE IS A DIRECTORY": IsDir, "IS DIRECTORY": IsDir, "NOT A DIRECTORY": NotDir,
}

// The information classes a query becomes the scenario's query for, as
// GetFileInformationByHandle reads them.
var queries = map[string]bool{
	"QueryBasicInformationFile": true, "QueryStandardInformationFile": true,
	"QueryAllInformationFile": true, "QueryNetworkOpenInformationFile": true,
	"QueryAttributeTagFile": true, "QueryIdInformation": true,
	"QueryInternalInformationFile": true, "QueryFileInternalInformationFile": true,
}

// modelled says whether a scenario has an operation for op.
func modelled(op string) bool {
	switch op {
	case "CreateFile", "CloseFile", "ReadFile", "WriteFile", "SetEndOfFileInformationFile",
		"SetBasicInformationFile", "FlushBuffersFile", "QueryOpen", "QueryDirectory":
		return true
	}
	return queries[op] || strings.HasPrefix(op, "SetRenameInformation") || strings.HasPrefix(op, "SetDispositionInformation")
}

// searched splits a QueryDirectory row's path into the folder searched
// and the name searched for. Process Monitor shows a search for one name
// as the folder's path joined to the name, and the name as the Filter.
func searched(p, filter string) (folder, name string) {
	i := strings.LastIndex(p, `\`)
	if filter == "" || strings.ContainsAny(filter, `*?<>"`) || i < 0 || !strings.EqualFold(p[i+1:], filter) {
		return p, ""
	}
	return p[:i], p[i+1:]
}

func (c *converter) row(r pmRow) error {
	p, name := r.path, ""
	if r.op == "QueryDirectory" {
		p, name = searched(r.path, r.detail["Filter"])
	}
	rel, ok := c.relative(p)
	if !ok {
		return nil
	}
	if base := path.Base(strings.ReplaceAll(rel, `\`, "/")); strings.HasPrefix(strings.ToLower(base), MarkPrefix) {
		return c.mark(base[len(MarkPrefix):])
	}
	if c.opt.Process != "" && !strings.EqualFold(r.process, c.opt.Process) {
		return nil
	}
	if c.cur == nil {
		c.dropped["before the first mark"]++
		return nil
	}
	if !modelled(r.op) {
		c.dropped[r.op]++
		return nil
	}
	if strings.Contains(rel, ":") {
		// An alternate data stream, which a scenario doesn't model.
		c.dropped[r.op+", a stream"]++
		return nil
	}
	if droppedResults[r.result] {
		c.dropped[r.op+" "+strings.ToLower(r.result)]++
		return nil
	}
	if r.op == "CreateFile" && r.result == "ACCESS DENIED" && slices.Contains(items(r.detail["Desired Access"]), "Access System Security") {
		// Refused for want of the privilege to read the audit settings,
		// which a scenario's opens don't ask for. Office opens again
		// without it.
		c.dropped["CreateFile denied Access System Security"]++
		return nil
	}
	st, ok := results[r.result]
	if !ok {
		return fmt.Errorf("the result %q has no status", r.result)
	}
	key := strings.ToLower(rel)
	switch {
	case r.op == "CreateFile":
		return c.create(r, rel, key, st)
	case r.op == "CloseFile":
		if h := c.latest(key); h != nil && h.internal {
			c.dropped["CloseFile, a rename's folder"]++
			c.forget(h)
			return nil
		}
		if h := c.handle(r, key, 0); h != nil {
			c.fillSized(h)
			c.emit("close %s %s", h.name, st)
			c.forget(h)
		}
	case r.op == "ReadFile" || r.op == "WriteFile":
		return c.readWrite(r, key, st)
	case r.op == "SetEndOfFileInformationFile":
		n, err := number(r.detail["EndOfFile"])
		if err != nil {
			return err
		}
		if h := c.handle(r, key, Write); h != nil {
			c.emit("truncate %s %d %s", h.name, n, st)
			c.file(key).written = true
			if st == OK && n > 0 && !h.wrote {
				// Office may write the content through a mapped view, which
				// Process Monitor shows only as the System process's paging
				// writes. Hold a line for the write, filled if the Handle
				// closes without writing.
				h.sized = &sizedFile{action: c.cur, index: len(c.cur.lines), line: r.line, size: n}
				c.cur.lines = append(c.cur.lines, "")
			}
		}
	case r.op == "SetBasicInformationFile":
		if h := c.handle(r, key, WriteAttrs); h != nil {
			c.emit("setbasic %s %s", h.name, st)
		}
	case r.op == "FlushBuffersFile":
		if h := c.handle(r, key, Write); h != nil {
			c.emit("flush %s %s", h.name, st)
		}
	case queries[r.op]:
		return c.query(r, rel, key, st)
	case r.op == "QueryOpen":
		c.see(rel, key, st == OK, false)
		c.emit("stat %s %s", c.tmpl(rel), st)
		c.sizeHint(r, key, st)
	case strings.HasPrefix(r.op, "SetRenameInformation"):
		return c.rename(r, key, st)
	case strings.HasPrefix(r.op, "SetDispositionInformation"):
		on := r.detail["Delete"] == "True" || strings.Contains(r.detail["Flags"], "FILE_DISPOSITION_DELETE")
		if h := c.handle(r, key, Delete); h != nil {
			c.emit("delete %s %s %s", h.name, onOff(on), st)
		}
	case r.op == "QueryDirectory" && name != "":
		nrel := name
		if rel != "" {
			nrel = rel + `\` + name
		}
		c.see(nrel, strings.ToLower(nrel), st == OK, false)
		c.emit("find %s %s", c.tmpl(nrel), st)
	case r.op == "QueryDirectory":
		h := c.handle(r, key, 0)
		switch {
		case h == nil:
		case h.listed:
			c.dropped["QueryDirectory, continued"]++
		default:
			h.listed = true
			c.emit("list %s %s", c.tmpl(h.rel), OK)
		}
	}
	return nil
}

var actionName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// mark starts the action name, unless it's the action already under way.
func (c *converter) mark(name string) error {
	if !actionName.MatchString(name) {
		return fmt.Errorf("the mark %q needs an action name of letters, digits, - and _", MarkPrefix+name)
	}
	if c.cur != nil && c.cur.name == name {
		return nil
	}
	for _, a := range c.actions {
		if a.name == name {
			return fmt.Errorf("a second mark for the action %s", name)
		}
	}
	c.cur = &convAction{name: name}
	c.actions = append(c.actions, c.cur)
	return nil
}

func (c *converter) emit(format string, args ...any) {
	c.cur.lines = append(c.cur.lines, fmt.Sprintf(format, args...))
	c.ops++
}

func (c *converter) comment(format string, args ...any) {
	c.cur.lines = append(c.cur.lines, "# "+fmt.Sprintf(format, args...))
}

var dispositionNames = map[string]Disposition{
	"Open": Open, "Create": Create, "OpenIf": OpenIf, "Overwrite": Overwrite,
	"OverwriteIf": OverwriteIf, "Supersede": Supersede,
}

func (c *converter) create(r pmRow, rel, key string, st Status) error {
	access, err := parseAccess(r.detail["Desired Access"])
	if err != nil {
		return err
	}
	share, err := parseShare(r.detail["ShareMode"])
	if err != nil {
		return err
	}
	disp, ok := dispositionNames[r.detail["Disposition"]]
	if !ok {
		return fmt.Errorf("the disposition %q isn't one a scenario has", r.detail["Disposition"])
	}
	var flags []string
	options := items(r.detail["Options"])
	nonDir := slices.Contains(options, "Non-Directory File")
	dir := slices.Contains(options, "Directory") || slices.Contains(options, "Directory File") || (key == "" && !nonDir)
	if dir {
		flags = append(flags, "dir")
	}
	if nonDir {
		flags = append(flags, "file")
	}
	if slices.Contains(options, "Delete On Close") {
		flags = append(flags, "deleteonclose")
		access |= Delete
	}
	if res := r.detail["OpenResult"]; st == OK && (res == "Exists" || res == "DoesNotExist") {
		// The folder a rename opens to rename into, which says whether
		// the new name exists. The replay's rename opens it itself.
		c.handles = append(c.handles, &convHandle{rel: key, opened: key, internal: true})
		c.dropped["CreateFile, a rename's folder"]++
		return nil
	}
	existed := st == Exists || st == Sharing || st == DeletePending || st == Denied ||
		(st == OK && r.detail["OpenResult"] != "Created")
	c.see(rel, key, existed, dir)
	if st == Sharing || st == DeletePending {
		c.windowsOnly = true
	}
	name := c.free()
	flagText := ""
	if len(flags) > 0 {
		flagText = " " + strings.Join(flags, " ")
	}
	c.emit("open %s %s %s %s %s%s %s", name, c.tmpl(rel), disp, access, share, flagText, st)
	if st == OK {
		c.handles = append(c.handles, &convHandle{name: name, rel: key, opened: key, access: access})
		if r.detail["OpenResult"] != "Opened" {
			// Created, overwritten or superseded: empty now.
			c.file(key).written = true
		}
	}
	return nil
}

func (c *converter) readWrite(r pmRow, key string, st Status) error {
	if strings.Contains(r.detail["I/O Flags"], "Paging I/O") {
		// The cache manager's own I/O, not the application's.
		c.dropped[r.op+", paging"]++
		return nil
	}
	off, err := number(r.detail["Offset"])
	if err != nil {
		return err
	}
	n, err := number(r.detail["Length"])
	if err != nil {
		return err
	}
	f := c.file(key)
	if r.op == "WriteFile" {
		if h := c.handle(r, key, Write); h != nil {
			c.emit("write %s %d %d %s", h.name, off, n, st)
			f.written = true
			h.wrote, h.sized = true, nil
		}
		return nil
	}
	if h := c.handle(r, key, Read); h != nil {
		c.emit("read %s %d %d %s", h.name, off, n, st)
		if r.result == "SUCCESS" && !f.written {
			f.size = max(f.size, off+n)
		}
	}
	return nil
}

func (c *converter) query(r pmRow, rel, key string, st Status) error {
	if !c.hasHandle(key) {
		// Asked by name, without a Handle of the application's.
		c.see(rel, key, st == OK, false)
		c.emit("stat %s %s", c.tmpl(rel), st)
		c.sizeHint(r, key, st)
		return nil
	}
	c.sizeHint(r, key, st)
	h := c.handle(r, key, 0)
	line := fmt.Sprintf("query %s %s", h.name, st)
	if l := c.cur.lines; len(l) > 0 && l[len(l)-1] == line {
		// One GetFileInformationByHandle reads several classes.
		c.dropped[r.op+", repeated"]++
		return nil
	}
	c.emit("%s", line)
	return nil
}

// sizeHint records the size a query showed for a file the capture hasn't
// written to, as what the setup seeds.
func (c *converter) sizeHint(r pmRow, key string, st Status) {
	s := r.detail["EndOfFile"]
	if s == "" || st != OK || c.file(key).written {
		return
	}
	// Process Monitor shows some classes' sizes as dates, which are no
	// hint.
	if n, err := number(s); err == nil {
		c.file(key).size = max(c.file(key).size, n)
	}
}

func (c *converter) rename(r pmRow, key string, st Status) error {
	target, ok := c.relative(r.detail["FileName"])
	if !ok {
		return errors.New("it renames a file out of the captured folder")
	}
	replace := r.detail["ReplaceIfExists"] == "True" || strings.Contains(r.detail["Flags"], "REPLACE_IF_EXISTS")
	h := c.handle(r, key, Delete)
	if h == nil {
		return nil
	}
	tkey := strings.ToLower(target)
	c.see(target, tkey, false, c.file(h.rel).dir)
	c.emit("rename %s %s %s %s", h.name, c.tmpl(target), map[bool]string{true: "replace", false: "keep"}[replace], st)
	if st != OK {
		return nil
	}
	from := h.rel
	for _, o := range c.handles {
		// Every Handle on the file follows it.
		if o.rel == from {
			o.rel = tkey
		}
	}
	dst := c.file(tkey)
	dst.written, dst.dir = true, c.file(from).dir
	return nil
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// handle finds the Handle a row on key used: the latest opened, or if
// that lacks the access the row needs, the latest with it, which it notes
// as a guess. It notes a row it can't place.
func (c *converter) handle(r pmRow, key string, need Bits) *convHandle {
	var on []*convHandle
	for _, h := range c.handles {
		if h.rel == key && !h.internal {
			on = append(on, h)
		}
	}
	if len(on) == 0 {
		for _, h := range c.handles {
			if h.opened == key && !h.internal {
				on = append(on, h)
			}
		}
	}
	if len(on) == 0 {
		rel, _ := c.relative(r.path)
		c.comment("left out capture line %d: %s with no Handle open on %s in the capture", r.line, r.op, c.tmpl(rel))
		c.dropped[r.op+", no Handle"]++
		return nil
	}
	pick := on[len(on)-1]
	for i := len(on) - 1; i >= 0; i-- {
		if on[i].access&need == need {
			pick = on[i]
			break
		}
	}
	if pick != on[len(on)-1] {
		names := make([]string, len(on))
		for i, h := range on {
			names[i] = h.name
		}
		c.comment("guessed: %s are open on %s, so capture line %d's %s goes to %s, the latest opened with the access it needs", strings.Join(names, " and "), c.tmpl(pick.rel), r.line, r.op, pick.name)
		c.guesses++
	}
	return pick
}

// latest returns the Handle opened last on key, or nil.
func (c *converter) latest(key string) *convHandle {
	for i := len(c.handles) - 1; i >= 0; i-- {
		if h := c.handles[i]; h.rel == key || h.opened == key {
			return h
		}
	}
	return nil
}

func (c *converter) forget(h *convHandle) {
	c.handles = slices.DeleteFunc(c.handles, func(o *convHandle) bool { return o == h })
}

// fillSized writes the content of a file h set the size of without
// writing to, in the line held for it.
func (c *converter) fillSized(h *convHandle) {
	z := h.sized
	if z == nil {
		return
	}
	h.sized = nil
	z.action.lines[z.index] = fmt.Sprintf("# guessed: capture line %d set the size of %s, and nothing wrote to it before it closed, so Office wrote it through a mapped view, which Process Monitor shows only as the System process's paging writes\n", z.line, c.tmpl(h.rel)) +
		fmt.Sprintf("write %s 0 %d ok", h.name, z.size)
	c.ops++
	c.guesses++
}

func (c *converter) hasHandle(key string) bool {
	return slices.ContainsFunc(c.handles, func(h *convHandle) bool { return h.rel == key || h.opened == key })
}

// free returns the lowest Handle name not in use.
func (c *converter) free() string {
	for i := 1; ; i++ {
		name := fmt.Sprintf("h%d", i)
		if !slices.ContainsFunc(c.handles, func(h *convHandle) bool { return h.name == name }) {
			return name
		}
	}
}

// file returns what's known of key, starting it if it's new.
func (c *converter) file(key string) *convFile {
	f := c.files[key]
	if f == nil {
		f = &convFile{tmpl: c.tmpl(key)}
		c.files[key] = f
		c.order = append(c.order, key)
	}
	return f
}

// see records the first sight of rel: whether it existed before the
// capture, as a folder if dir. The folders above it existed too.
func (c *converter) see(rel, key string, existed, dir bool) {
	// Name the path from its own case, before file names it from key.
	c.tmpl(rel)
	parts := strings.Split(rel, `\`)
	for i := 1; i < len(parts); i++ {
		pkey := strings.ToLower(strings.Join(parts[:i], `\`))
		if _, seen := c.files[pkey]; !seen {
			f := c.file(pkey)
			f.existed, f.dir = true, true
		}
	}
	if _, seen := c.files[key]; seen || key == "" {
		return
	}
	f := c.file(key)
	f.existed, f.dir = existed, dir
}

// keptNames are names Office makes up, which say nothing about the
// documents: its temporary files.
var keptNames = regexp.MustCompile(`(?i)^(~w[a-z]{2}\d{4}\.tmp|[0-9a-f]{8}\.tmp)$`)

var safeExt = regexp.MustCompile(`^\.[A-Za-z0-9]{1,5}$`)

// tmpl returns rel's neutral path, with / between names.
func (c *converter) tmpl(rel string) string {
	if rel == "" {
		return "."
	}
	docExt := strings.ToLower(path.Ext(c.opt.Document))
	parts := strings.Split(rel, `\`)
	for i, p := range parts {
		k := strings.ToLower(p)
		v, ok := c.names[k]
		if !ok {
			switch {
			case k == c.doc:
				v = "doc" + docExt
			case strings.HasPrefix(k, "~$") && strings.ToLower(path.Ext(k)) == docExt:
				// The owner file, which records who has the document open.
				v = "~$doc" + docExt
			case keptNames.MatchString(p):
				v = p
			default:
				c.counter++
				ext := strings.ToLower(path.Ext(p))
				if !safeExt.MatchString(ext) {
					ext = ""
				}
				v = fmt.Sprintf("file%d%s", c.counter, ext)
			}
			c.names[k] = v
		}
		parts[i] = v
	}
	return strings.Join(parts, "/")
}

func (c *converter) write(w io.Writer) error {
	var b strings.Builder
	b.WriteString("# Converted from a Process Monitor capture by flarefs-bench convert. Review\n")
	b.WriteString("# it before committing: check each guess, and run the scenario against a\n")
	b.WriteString("# plain folder on Windows and Linux (scenarios/README.md).\n")
	if len(c.dropped) > 0 {
		var left []string
		for _, k := range slices.Sorted(maps.Keys(c.dropped)) {
			left = append(left, fmt.Sprintf("%s %d", k, c.dropped[k]))
		}
		b.WriteString("# Rows left out: " + strings.Join(left, ", ") + "\n")
	}
	fmt.Fprintf(&b, "scenario %s\n", c.opt.Name)
	if c.opt.Office != "" {
		fmt.Fprintf(&b, "office %s\n", c.opt.Office)
	}
	if c.windowsOnly {
		b.WriteString("platforms windows\n")
	}
	if c.opt.Repeat > 0 {
		fmt.Fprintf(&b, "repeat %d\n", c.opt.Repeat)
	}
	if c.opt.Warmup > 0 {
		fmt.Fprintf(&b, "warmup %d\n", c.opt.Warmup)
	}
	b.WriteString("setup\n")
	// Folders first, outermost first, then files in the order seen.
	keys := slices.Clone(c.order)
	slices.SortStableFunc(keys, func(x, y string) int {
		fx, fy := c.files[x], c.files[y]
		if fx.dir != fy.dir {
			if fx.dir {
				return -1
			}
			return 1
		}
		if fx.dir {
			return strings.Count(x, `\`) - strings.Count(y, `\`)
		}
		return 0
	})
	for _, k := range keys {
		f := c.files[k]
		switch {
		case !f.existed:
		case f.dir:
			fmt.Fprintf(&b, "mkdir %s ok\n", f.tmpl)
		default:
			size := f.size
			if size == 0 {
				size = 4096
				b.WriteString("# The capture didn't show this file's size, so 4096 is assumed.\n")
			}
			if size > largestSeed {
				b.WriteString("# Over 64 KiB, so this file's upload count can vary from run to run.\n")
			}
			fmt.Fprintf(&b, "seed %s %d ok\n", f.tmpl, size)
		}
	}
	for _, a := range c.actions {
		fmt.Fprintf(&b, "action %s\n", a.name)
		for _, l := range a.lines {
			if l != "" {
				b.WriteString(l + "\n")
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

var detailKey = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9/ ]*): (.*)$`)

// parseDetail splits a row's Detail, such as "Desired Access: Generic
// Read, Delete, Disposition: Open", into its fields. Values hold commas
// too, so a new field starts only at a name followed by ": ".
func parseDetail(s string) map[string]string {
	out := map[string]string{}
	key := ""
	for _, tok := range strings.Split(s, ", ") {
		if m := detailKey.FindStringSubmatch(tok); m != nil {
			key = m[1]
			out[key] = m[2]
			continue
		}
		if key != "" {
			out[key] += ", " + tok
		}
	}
	return out
}

func items(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ", ")
}

// number reads a count Process Monitor wrote with thousands separators.
func number(s string) (int64, error) {
	clean := strings.Map(func(r rune) rune {
		if strings.ContainsRune(",. '\u00a0", r) {
			return -1
		}
		return r
	}, s)
	n, err := strconv.ParseInt(clean, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%q isn't a count", s)
	}
	return n, nil
}

// The access rights an open can ask for, as Process Monitor names them,
// and what each becomes. Rights every open has, or a scenario doesn't
// model, become nothing.
var accessNames = map[string]Bits{
	"Generic Read": Read, "Generic Write": Write, "Generic Read/Write": Read | Write,
	"Generic All": Read | Write | Delete | WriteAttrs, "All Access": Read | Write | Delete | WriteAttrs,
	"Read Data/List Directory": Read, "Write Data/Add File": Write,
	"Append Data/Add Subdirectory/Create Pipe Instance": Write,
	"Delete": Delete, "Write Attributes": WriteAttrs,
	"Read Attributes": 0, "Read EA": 0, "Write EA": 0, "Read Control": 0, "Write DAC": 0,
	"Write Owner": 0, "Synchronize": 0, "Execute/Traverse": 0, "Delete Child": 0,
	"Generic Execute": 0, "Maximum Allowed": 0, "Access System Security": 0,
}

func parseAccess(s string) (Bits, error) {
	var b Bits
	for _, it := range items(s) {
		v, ok := accessNames[it]
		if !ok {
			return 0, fmt.Errorf("the access %q isn't one the converter knows", it)
		}
		b |= v
	}
	return b, nil
}

func parseShare(s string) (Bits, error) {
	var b Bits
	for _, it := range items(s) {
		switch it {
		case "None":
		case "Read":
			b |= Read
		case "Write":
			b |= Write
		case "Delete":
			b |= Delete
		default:
			return 0, fmt.Errorf("the Share mode %q isn't read, write or delete", it)
		}
	}
	return b, nil
}
