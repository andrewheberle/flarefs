package scenario

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	const text = `# A comment
scenario saved
office 16.0 # a trailing comment
platforms windows
sessions 2
cache cold
content fixed
repeat 5
warmup 1

setup
seed doc.docx 20480 ok
seeds many 10 512 ok

action save
open h doc.docx overwriteif rwa rd file ok
write h 0 4096 ok
setbasic h ok
rename h dir/new.docx replace ok
delete h on ok
close h ok
@b open d . open - rwd dir ok
@b close d ok

action probe
@b stat gone.txt notfound
open h2 x open wd - deleteonclose sharing
`
	sc, err := Parse(strings.NewReader(text), "file")
	if err != nil {
		t.Fatal(err)
	}
	if sc.Name != "saved" || sc.Office != "16.0" || sc.Cache != Cold || !sc.FixedContent || sc.Repeat != 5 || sc.Warmup != 1 {
		t.Errorf("header = %+v", sc)
	}
	if !reflect.DeepEqual(sc.Platforms, []string{"windows"}) || !reflect.DeepEqual(sc.Sessions, []string{"a", "b"}) {
		t.Errorf("platforms %v, sessions %v", sc.Platforms, sc.Sessions)
	}
	if len(sc.Setup) != 2 || sc.Setup[1].Offset != 10 || sc.Setup[1].Length != 512 {
		t.Errorf("setup = %+v", sc.Setup)
	}
	if got := sc.ActionNames(); !reflect.DeepEqual(got, []string{"save", "probe"}) {
		t.Fatalf("actions = %v", got)
	}
	save := sc.Actions[0].Ops
	want := Op{Line: 16, Session: "a", Kind: OpOpen, Handle: "h", Path: "doc.docx", Disposition: OverwriteIf,
		Access: Read | Write | WriteAttrs, Share: Read | Delete, File: true, Want: OK}
	if save[0] != want {
		t.Errorf("open = %+v\nwant %+v", save[0], want)
	}
	if r := save[3]; r.Path != "dir/new.docx" || !r.Replace {
		t.Errorf("rename = %+v", r)
	}
	if d := save[4]; !d.Delete {
		t.Errorf("delete = %+v", d)
	}
	if d := save[6]; d.Session != "b" || !d.Dir || d.Access != 0 || d.Path != "." {
		t.Errorf("@b open = %+v", d)
	}
	probe := sc.Actions[1].Ops
	if probe[0].Want != NotFound || probe[1].Want != Sharing || !probe[1].DeleteOnClose {
		t.Errorf("probe = %+v", probe)
	}
}

func TestParseBackground(t *testing.T) {
	sc, err := Parse(strings.NewReader(`sessions 2
action first
open h x openif rw - ok
& @b stat x notfound
& wait 5 ok
wait 100 ok
stat x ok
action second
& write h 0 4 ok
stat x ok
`), "f")
	if err != nil {
		t.Fatal(err)
	}
	first := sc.Actions[0].Ops
	want := []Op{
		{Line: 4, Session: "b", Background: true, Kind: OpStat, Path: "x", Want: NotFound},
		{Line: 5, Session: "a", Background: true, Kind: OpWait, Length: 5, Want: OK},
		{Line: 6, Session: "a", Kind: OpWait, Length: 100, Want: OK},
		{Line: 7, Session: "a", Kind: OpStat, Path: "x", Want: OK},
	}
	if !reflect.DeepEqual(first[1:], want) {
		t.Errorf("first = %+v\nwant %+v", first[1:], want)
	}
	// Another action may use the same Handle on the other side.
	if op := sc.Actions[1].Ops[0]; !op.Background || op.Handle != "h" {
		t.Errorf("second's write = %+v, want h in the background", op)
	}
}

func TestParseDefaults(t *testing.T) {
	sc, err := Parse(strings.NewReader("action a\nstat x notfound\n"), "named")
	if err != nil {
		t.Fatal(err)
	}
	if sc.Name != "named" || sc.Cache != Warm || sc.FixedContent || sc.Repeat != 1 || !sc.RunsOn("linux") || !sc.RunsOn("windows") ||
		!reflect.DeepEqual(sc.Sessions, []string{"a"}) {
		t.Errorf("defaults = %+v", sc)
	}
}

func TestParseRefuses(t *testing.T) {
	tests := []struct {
		name, text, want string
	}{
		{"no actions", "setup\nmkdir d ok\n", "no actions"},
		{"op before a section", "stat x ok\n", "belong in setup or an action"},
		{"header after setup", "setup\ncache cold\n", "belongs in the header"},
		{"unknown op", "action a\nfrobnicate x ok\n", `no operation "frobnicate"`},
		{"missing status", "action a\nstat x\n", "takes 1 arguments and a status"},
		{"bad status", "action a\nstat x fine\n", `"fine" isn't a status`},
		{"unopened handle", "action a\nclose h ok\n", "Handle h isn't open"},
		{"closed handle", "action a\nopen h x openif rw - ok\nclose h ok\nread h 0 1 ok\n", "Handle h isn't open"},
		{"failed open", "action a\nopen h x open r - notfound\nclose h ok\n", "Handle h isn't open"},
		{"handle open twice", "action a\nopen h x openif rw - ok\nopen h y openif rw - ok\n", "already open"},
		{"bad disposition", "action a\nopen h x maybe rw - ok\n", "isn't a disposition"},
		{"bad access", "action a\nopen h x open rx - ok\n", "access"},
		{"attributes in share", "action a\nopen h x open r a ok\n", "share"},
		{"bad flag", "action a\nopen h x open r - fast ok\n", "isn't a flag"},
		{"dir and file", "action a\nopen h x open r - dir file ok\n", "both dir and file"},
		{"deleteonclose without d", "action a\nopen h x open r - deleteonclose ok\n", "needs d"},
		{"absolute path", "action a\nstat /etc/passwd ok\n", "must be relative"},
		{"escaping path", "action a\nstat ../x ok\n", "must be relative"},
		{"backslash", "action a\nstat a\\b ok\n", "with / between names"},
		{"find without a name", "action a\nfind . ok\n", "find needs a name"},
		{"second session undeclared", "action a\n@b stat x ok\n", `no Session "b"`},
		{"bad size", "action a\nopen h x openif rw - ok\nwrite h 0 -1 ok\n", "isn't a size"},
		{"bad rename mode", "action a\nopen h x open d rwd ok\nrename h y maybe ok\n", "replace or keep"},
		{"seeds in an action", "action a\nseeds d 10 1 ok\n", "seeds belongs in setup"},
		// CI's report measures each action's noise instead (#576, #582).
		{"noisy", "action a\nnoisy\nstat x ok\n", `no operation "noisy"`},
		{"background in setup", "setup\n& mkdir d ok\naction a\nstat d ok\n", "& belongs in an action"},
		{"background with no operation", "action a\n&\nstat x ok\n", "& with no operation"},
		{"Session before background", "action a\n@a & stat x ok\nstat x ok\n", "& goes before the Session"},
		{"background only", "action a\n& stat x ok\nwait 5 ok\naction b\nstat x ok\n", "action a has nothing to time"},
		{"background only, last action", "action a\n& stat x ok\n", "action a has nothing to time"},
		{"Handle used by both sides", "setup\nopen h x openif rw - ok\naction a\n& read h 0 1 ok\nquery h ok\n", "Handle h is used in the background and the foreground"},
		{"Handle opened by the other side", "action a\nopen h x openif rw - ok\n& read h 0 1 ok\n", "Handle h is used in the background and the foreground"},
		{"Handle closed by the other side", "action a\n& open h x openif rw - ok\nclose h ok\n", "Handle h is used in the background and the foreground"},
		{"Handle's name reused by the other side", "action a\nopen h x openif rw - ok\nclose h ok\n& open h y openif rw - ok\n", "Handle h is used in the background and the foreground"},
		{"Handle's failed open on the other side", "action a\n& open h x open r - notfound\nopen h y openif rw - ok\n", "Handle h is used in the background and the foreground"},
		{"wait without a time", "action a\nwait ok\n", "takes 1 arguments and a status"},
		{"bad wait", "action a\nwait soon ok\n", "isn't a number of milliseconds"},
		{"too long a wait", "action a\nwait 9223372036854775807 ok\n", "isn't a number of milliseconds"},
		{"wait that fails", "action a\nwait 5 notfound\n", "wait is always ok"},
		{"duplicate action", "action a\nstat x ok\naction a\nstat x ok\n", "second action named a"},
		{"cold with a Handle open", "cache cold\nsetup\nopen h x openif rw - ok\naction a\nstat x ok\n", "still open after setup"},
		{"kept with a Handle open", "cache kept\nsetup\nopen h x openif rw - ok\naction a\nstat x ok\n", "kept scenario's restart"},
		{"unknown cache", "cache tepid\naction a\nstat x ok\n", "isn't warm, cold or kept"},
		{"content neither fixed nor random", "content same\naction a\nstat x ok\n", "isn't fixed or random"},
		{"warmup leaves nothing", "repeat 2\nwarmup 2\naction a\nstat x ok\n", "leaves none"},
		{"bad platform", "platforms darwin\naction a\nstat x ok\n", "isn't linux or windows"},
		{"three sessions", "sessions 3\naction a\nstat x ok\n", "1 or 2"},
		{"zero repeat", "repeat 0\naction a\nstat x ok\n", "at least 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tt.text), "f")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Parse = %v, want an error containing %q", err, tt.want)
			}
		})
	}
}

func TestEmbeddedScenariosParse(t *testing.T) {
	all, err := All()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 {
		t.Fatal("no scenarios")
	}
	for _, sc := range all {
		if _, err := LoadBudget(sc.Name); err != nil {
			t.Errorf("%s's budget: %v", sc.Name, err)
		}
	}
}
