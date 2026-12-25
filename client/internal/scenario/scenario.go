package scenario

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Scenario is a parsed scenario file.
type Scenario struct {
	Name string
	// Office notes the Office version a captured scenario came from.
	Office string
	// Platforms are the GOOS values the scenario runs on.
	Platforms []string
	Cache     Cache
	// FixedContent has seed and seeds write the same content in every run
	// and every invocation, so chunk boundaries, and so chunk counts, don't
	// change between runs. Otherwise each run's content is new.
	FixedContent bool
	// Repeat is how many times the scenario runs, and Warmup how many of
	// the first runs aren't measured.
	Repeat, Warmup int
	// Sessions are the Sessions the scenario's operations go through:
	// "a", or "a" and "b".
	Sessions []string
	// Setup makes the scenario's starting files, unmeasured.
	Setup   []Op
	Actions []Action
}

// Cache is the state of the mount's caches when a run's actions start.
type Cache int

const (
	// Warm leaves the caches as the setup left them: the Session that
	// wrote the starting files has them cached.
	Warm Cache = iota
	// Cold starts each run's actions with every mount restarted with an
	// empty cache.
	Cold
	// Kept starts each run's actions with every mount restarted with the
	// cache the setup left, so no Handle or Working copy outlives the
	// setup, but the chunks the setup uploaded are still cached.
	Kept
)

func (c Cache) String() string {
	switch c {
	case Cold:
		return "cold"
	case Kept:
		return "kept"
	}
	return "warm"
}

// Action is a named list of operations, measured together.
type Action struct {
	Name string
	Ops  []Op
}

// background reports whether any of the action's operations run in the
// background.
func (a Action) background() bool {
	return slices.ContainsFunc(a.Ops, func(op Op) bool { return op.Background })
}

// Kind is what an operation does.
type Kind string

// The operations.
const (
	OpOpen     Kind = "open"
	OpClose    Kind = "close"
	OpRead     Kind = "read"
	OpWrite    Kind = "write"
	OpTruncate Kind = "truncate"
	OpSetBasic Kind = "setbasic"
	OpQuery    Kind = "query"
	OpFlush    Kind = "flush"
	OpRename   Kind = "rename"
	OpDelete   Kind = "delete"
	OpStat     Kind = "stat"
	OpList     Kind = "list"
	OpFind     Kind = "find"
	OpMkdir    Kind = "mkdir"
	OpSeed     Kind = "seed"
	OpSeeds    Kind = "seeds"
	// OpWait only waits. An action's time leaves it out.
	OpWait Kind = "wait"
)

// Disposition says what an open does when the file exists or doesn't, as
// NtCreateFile's dispositions do.
type Disposition string

// The dispositions.
const (
	Open        Disposition = "open"
	Create      Disposition = "create"
	OpenIf      Disposition = "openif"
	Overwrite   Disposition = "overwrite"
	OverwriteIf Disposition = "overwriteif"
	Supersede   Disposition = "supersede"
)

var dispositions = []Disposition{Open, Create, OpenIf, Overwrite, OverwriteIf, Supersede}

// Bits are an open's access or Share mode.
type Bits uint8

// The access and Share mode bits. WriteAttrs is access only.
const (
	Read Bits = 1 << iota
	Write
	Delete
	WriteAttrs
)

func (b Bits) String() string {
	var s strings.Builder
	for i, c := range "rwda" {
		if b&(1<<i) != 0 {
			s.WriteRune(c)
		}
	}
	if s.Len() == 0 {
		return "-"
	}
	return s.String()
}

// Status is what an operation returned, as one of a fixed set of names.
type Status string

// The statuses an operation can be expected to give. A platform maps its
// own errors onto them; an error it can't map becomes a status outside
// this set, which never matches.
const (
	OK            Status = "ok"
	NotFound      Status = "notfound"
	Exists        Status = "exists"
	Sharing       Status = "sharing"
	DeletePending Status = "deletepending"
	Denied        Status = "denied"
	NotEmpty      Status = "notempty"
	IsDir         Status = "isdir"
	NotDir        Status = "notdir"
)

var statuses = []Status{OK, NotFound, Exists, Sharing, DeletePending, Denied, NotEmpty, IsDir, NotDir}

// Op is one operation.
type Op struct {
	// Line is the operation's line in the scenario file.
	Line int
	// Session is the Session the operation goes through.
	Session string
	// Background is whether the operation runs alongside the action's
	// other ones, after the action's background operations before it.
	Background bool
	Kind       Kind
	// Handle names the open Handle the operation uses or, for open, the
	// one it opens.
	Handle string
	// Path is relative to the run's working folder, with / between names.
	// For rename, it's the new name.
	Path string
	// For open.
	Disposition   Disposition
	Access, Share Bits
	// Dir and File ask for a folder or a file only; DeleteOnClose deletes
	// the file when the Handle closes.
	Dir, File, DeleteOnClose bool
	// For read and write, the offset and length; for truncate, seed and
	// seeds, the size. For seeds, Offset is the number of files. For wait,
	// Length is the time in milliseconds.
	Offset, Length int64
	// For rename: replace an existing file. For delete: mark the file
	// delete pending, or clear it.
	Replace, Delete bool
	Want            Status
}

func (o Op) String() string {
	return fmt.Sprintf("line %d (%s)", o.Line, o.Kind)
}

// Parse reads a scenario. name is used when the file has no scenario line.
func Parse(r io.Reader, name string) (*Scenario, error) {
	p := parser{sc: &Scenario{Name: name, Repeat: 1, Sessions: []string{"a"}, Platforms: []string{"linux", "windows"}}, open: map[string]bool{}}
	s := bufio.NewScanner(r)
	for s.Scan() {
		p.line++
		text, _, _ := strings.Cut(s.Text(), "#")
		fields := strings.Fields(text)
		if len(fields) == 0 {
			continue
		}
		if err := p.parseLine(fields); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", name, p.line, err)
		}
	}
	if err := s.Err(); err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	if err := p.endAction(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(p.sc.Actions) == 0 {
		return nil, fmt.Errorf("%s: no actions", name)
	}
	if p.sc.Warmup >= p.sc.Repeat {
		return nil, fmt.Errorf("%s: warmup %d leaves none of %d runs measured", name, p.sc.Warmup, p.sc.Repeat)
	}
	return p.sc, nil
}

// parser holds a Parse's state: which section it's in, and which Handles
// are open at this point in the file.
type parser struct {
	sc      *Scenario
	line    int
	section string // "", "setup" or "action"
	open    map[string]bool
	// sides holds, for each Handle the current action uses, whether it
	// uses it in the background.
	sides map[string]bool
}

func (p *parser) parseLine(f []string) error {
	switch f[0] {
	case "scenario", "office", "platforms", "cache", "content", "repeat", "warmup", "sessions":
		if p.section != "" {
			return fmt.Errorf("%s belongs in the header, before setup and the actions", f[0])
		}
		return p.header(f)
	case "setup":
		if p.section != "" || len(f) != 1 {
			return errors.New("setup must be a line of its own, once, before the actions")
		}
		p.section = "setup"
		return nil
	case "action":
		if len(f) != 2 {
			return errors.New("action needs a name")
		}
		for _, a := range p.sc.Actions {
			if a.Name == f[1] {
				return fmt.Errorf("a second action named %s", f[1])
			}
		}
		if p.section != "action" && p.sc.Cache != Warm {
			// The restart before the actions would close them.
			for h, open := range p.open {
				if open {
					return fmt.Errorf("the Handle %s is still open after setup, which a %s scenario's restart would close", h, p.sc.Cache)
				}
			}
		}
		if err := p.endAction(); err != nil {
			return err
		}
		p.section, p.sides = "action", map[string]bool{}
		p.sc.Actions = append(p.sc.Actions, Action{Name: f[1]})
		return nil
	}
	if p.section == "" {
		return fmt.Errorf("%s: operations belong in setup or an action", f[0])
	}
	op, err := p.op(f)
	if err != nil {
		return err
	}
	if p.section == "setup" {
		p.sc.Setup = append(p.sc.Setup, op)
	} else {
		a := &p.sc.Actions[len(p.sc.Actions)-1]
		a.Ops = append(a.Ops, op)
	}
	return nil
}

// endAction checks the action that the next action line, or the end of the
// file, ends. One with a background is timed by its other operations, so
// it needs one.
func (p *parser) endAction() error {
	if len(p.sc.Actions) == 0 {
		return nil
	}
	a := p.sc.Actions[len(p.sc.Actions)-1]
	if a.background() && !slices.ContainsFunc(a.Ops, func(op Op) bool { return !op.Background && op.Kind != OpWait }) {
		return fmt.Errorf("action %s has nothing to time: every operation is in the background or a wait", a.Name)
	}
	return nil
}

func (p *parser) header(f []string) error {
	arg := func() (string, error) {
		if len(f) != 2 {
			return "", fmt.Errorf("%s takes one value", f[0])
		}
		return f[1], nil
	}
	count := func() (int, error) {
		v, err := arg()
		if err != nil {
			return 0, err
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("%s: %q isn't a count", f[0], v)
		}
		return n, nil
	}
	var err error
	switch f[0] {
	case "scenario":
		p.sc.Name, err = arg()
	case "office":
		p.sc.Office = strings.Join(f[1:], " ")
	case "platforms":
		if len(f) < 2 {
			return errors.New("platforms needs linux, windows or both")
		}
		for _, v := range f[1:] {
			if v != "linux" && v != "windows" {
				return fmt.Errorf("platforms: %q isn't linux or windows", v)
			}
		}
		p.sc.Platforms = f[1:]
	case "cache":
		var v string
		if v, err = arg(); err == nil {
			switch v {
			case "warm":
				p.sc.Cache = Warm
			case "cold":
				p.sc.Cache = Cold
			case "kept":
				p.sc.Cache = Kept
			default:
				err = fmt.Errorf("cache: %q isn't warm, cold or kept", v)
			}
		}
	case "content":
		var v string
		if v, err = arg(); err == nil {
			switch v {
			case "fixed":
				p.sc.FixedContent = true
			case "random":
				p.sc.FixedContent = false
			default:
				err = fmt.Errorf("content: %q isn't fixed or random", v)
			}
		}
	case "repeat":
		if p.sc.Repeat, err = count(); err == nil && p.sc.Repeat == 0 {
			err = errors.New("repeat must be at least 1")
		}
	case "warmup":
		p.sc.Warmup, err = count()
	case "sessions":
		var n int
		if n, err = count(); err == nil {
			switch n {
			case 1:
				p.sc.Sessions = []string{"a"}
			case 2:
				p.sc.Sessions = []string{"a", "b"}
			default:
				err = errors.New("sessions must be 1 or 2")
			}
		}
	}
	return err
}

// arity is how many arguments each operation takes, between its name and
// its result, not counting open's flags.
var arity = map[Kind]int{
	OpOpen: 5, OpClose: 1, OpRead: 3, OpWrite: 3, OpTruncate: 2, OpSetBasic: 1, OpQuery: 1,
	OpFlush: 1, OpRename: 3, OpDelete: 2, OpStat: 1, OpList: 1, OpFind: 1, OpMkdir: 1, OpSeed: 2, OpSeeds: 3, OpWait: 1,
}

func (p *parser) op(f []string) (Op, error) {
	op := Op{Line: p.line, Session: "a"}
	if f[0] == "&" {
		if p.section != "action" {
			return op, errors.New("& belongs in an action: setup runs its operations one at a time")
		}
		op.Background = true
		f = f[1:]
		if len(f) == 0 {
			return op, errors.New("& with no operation")
		}
	}
	if strings.HasPrefix(f[0], "@") {
		op.Session = f[0][1:]
		if !slices.Contains(p.sc.Sessions, op.Session) {
			return op, fmt.Errorf("no Session %q: the header says sessions %d", op.Session, len(p.sc.Sessions))
		}
		f = f[1:]
		if len(f) == 0 {
			return op, errors.New("a Session with no operation")
		}
		if f[0] == "&" {
			return op, errors.New("& goes before the Session")
		}
	}
	op.Kind = Kind(f[0])
	n, ok := arity[op.Kind]
	if !ok {
		return op, fmt.Errorf("no operation %q", f[0])
	}
	if len(f) < n+2 || (op.Kind != OpOpen && len(f) != n+2) {
		return op, fmt.Errorf("%s takes %d arguments and a status", op.Kind, n)
	}
	args, want := f[1:len(f)-1], f[len(f)-1]
	op.Want = Status(want)
	if !slices.Contains(statuses, op.Want) {
		return op, fmt.Errorf("%q isn't a status: want one of %v", want, statuses)
	}
	var err error
	switch op.Kind {
	case OpOpen:
		err = p.parseOpen(&op, args)
	case OpClose, OpSetBasic, OpQuery, OpFlush:
		err = p.useHandle(&op, args[0])
		if err == nil && op.Kind == OpClose {
			p.open[args[0]] = false
		}
	case OpRead, OpWrite:
		if err = p.useHandle(&op, args[0]); err == nil {
			if op.Offset, err = size(args[1]); err == nil {
				op.Length, err = size(args[2])
			}
		}
	case OpTruncate:
		if err = p.useHandle(&op, args[0]); err == nil {
			op.Length, err = size(args[1])
		}
	case OpRename:
		if err = p.useHandle(&op, args[0]); err == nil {
			if op.Path, err = cleanPath(args[1]); err == nil {
				op.Replace, err = choice(args[2], "replace", "keep")
			}
		}
	case OpDelete:
		if err = p.useHandle(&op, args[0]); err == nil {
			op.Delete, err = choice(args[1], "on", "off")
		}
	case OpStat, OpList, OpMkdir:
		op.Path, err = cleanPath(args[0])
	case OpFind:
		if op.Path, err = cleanPath(args[0]); err == nil && op.Path == "." {
			err = errors.New("find needs a name to search the folder for")
		}
	case OpSeed:
		if op.Path, err = cleanPath(args[0]); err == nil {
			op.Length, err = size(args[1])
		}
	case OpSeeds:
		if p.section != "setup" {
			return op, errors.New("seeds belongs in setup: it writes its files in parallel, which no action does")
		}
		if op.Path, err = cleanPath(args[0]); err == nil {
			if op.Offset, err = size(args[1]); err == nil {
				op.Length, err = size(args[2])
			}
		}
	case OpWait:
		if op.Length, err = millis(args[0]); err == nil && op.Want != OK {
			err = errors.New("wait is always ok")
		}
	}
	if err == nil && op.Handle != "" {
		err = p.keepSide(op)
	}
	return op, err
}

// keepSide refuses a Handle that the action uses both in the background
// and in the foreground: Windows runs one Handle's operations one at a
// time, so they wouldn't overlap.
func (p *parser) keepSide(op Op) error {
	if p.section != "action" {
		return nil
	}
	if side, used := p.sides[op.Handle]; used && side != op.Background {
		return fmt.Errorf("the Handle %s is used in the background and the foreground of one action", op.Handle)
	}
	p.sides[op.Handle] = op.Background
	return nil
}

func (p *parser) parseOpen(op *Op, args []string) error {
	op.Handle = args[0]
	if p.open[op.Handle] {
		return fmt.Errorf("the Handle %s is already open", op.Handle)
	}
	var err error
	if op.Path, err = cleanPath(args[1]); err != nil {
		return err
	}
	op.Disposition = Disposition(args[2])
	if !slices.Contains(dispositions, op.Disposition) {
		return fmt.Errorf("%q isn't a disposition: want one of %v", args[2], dispositions)
	}
	if op.Access, err = bits(args[3], "rwda"); err != nil {
		return fmt.Errorf("access: %w", err)
	}
	if op.Share, err = bits(args[4], "rwd"); err != nil {
		return fmt.Errorf("share: %w", err)
	}
	for _, flag := range args[5:] {
		switch flag {
		case "dir":
			op.Dir = true
		case "file":
			op.File = true
		case "deleteonclose":
			op.DeleteOnClose = true
		default:
			return fmt.Errorf("%q isn't a flag: want dir, file or deleteonclose", flag)
		}
	}
	if op.Dir && op.File {
		return errors.New("an open can't be both dir and file")
	}
	if op.DeleteOnClose && op.Access&Delete == 0 {
		return errors.New("deleteonclose needs d in the access")
	}
	// A Handle whose open is expected to fail is never open.
	p.open[op.Handle] = op.Want == OK
	return nil
}

func (p *parser) useHandle(op *Op, h string) error {
	if !p.open[h] {
		return fmt.Errorf("the Handle %s isn't open here", h)
	}
	op.Handle = h
	return nil
}

func cleanPath(s string) (string, error) {
	c := path.Clean(s)
	if path.IsAbs(c) || c == ".." || strings.HasPrefix(c, "../") || strings.Contains(s, `\`) {
		return "", fmt.Errorf("path %q must be relative, inside the working folder, with / between names", s)
	}
	return c, nil
}

func size(s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%q isn't a size in bytes", s)
	}
	return n, nil
}

// millis reads a wait's time, of an hour at most.
func millis(s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > time.Hour.Milliseconds() {
		return 0, fmt.Errorf("%q isn't a number of milliseconds, up to an hour", s)
	}
	return n, nil
}

func choice(s, yes, no string) (bool, error) {
	switch s {
	case yes:
		return true, nil
	case no:
		return false, nil
	}
	return false, fmt.Errorf("%q isn't %s or %s", s, yes, no)
}

func bits(s, letters string) (Bits, error) {
	if s == "-" {
		return 0, nil
	}
	var b Bits
	for _, c := range s {
		i := strings.IndexRune(letters, c)
		if i < 0 {
			return 0, fmt.Errorf("%q: want letters from %q, or -", s, letters)
		}
		b |= 1 << i
	}
	return b, nil
}

// RunsOn reports whether the scenario runs on goos.
func (sc *Scenario) RunsOn(goos string) bool {
	return slices.Contains(sc.Platforms, goos)
}
