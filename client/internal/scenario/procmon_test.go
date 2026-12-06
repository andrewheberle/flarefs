package scenario

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// wordOptions convert testdata/procmon-word.csv, a hand-written capture of
// Word opening, saving and closing a document, with made-up names.
var wordOptions = ConvertOptions{
	Name: "word", Office: "Microsoft 365", Root: `\\flarefs\board\Board Papers`,
	Document: "Quarterly Report.docx", Process: "WINWORD.EXE", Repeat: 10, Warmup: 1,
}

const wordScenario = `# Converted from a Process Monitor capture by flarefs-bench convert. Review
# it before committing: check each guess, and run the scenario against a
# plain folder on Windows and Linux (scenarios/README.md).
# Rows left out: LockFile 1, QueryBasicInformationFile, repeated 1, QueryDirectory no more files 1, QueryOpen fast io disallowed 1, QuerySecurityFile 1, ReadFile, paging 1
scenario word
office Microsoft 365
repeat 10
warmup 1
setup
seed doc.docx 24576 ok
action open
stat doc.docx ok
open h1 doc.docx open r rwd file ok
query h1 ok
read h1 0 24576 ok
close h1 ok
open h1 doc.docx open r rd file ok
open h2 ~$doc.docx create rwd r file ok
write h2 0 162 ok
open h3 . open r rwd dir ok
list . ok
close h3 ok
action save
open h3 ~WRD0000.tmp create rwd - file ok
write h3 0 25000 ok
truncate h3 25000 ok
flush h3 ok
setbasic h3 ok
close h3 ok
open h3 doc.docx open d rwd ok
rename h3 ~WRL0001.tmp keep ok
close h3 ok
open h3 ~WRD0000.tmp open d rwd ok
rename h3 doc.docx keep ok
close h3 ok
open h3 ~WRL0001.tmp open d rwd file ok
delete h3 on ok
close h3 ok
close h1 ok
open h1 doc.docx open r rd file ok
action close
close h1 ok
delete h2 on ok
close h2 ok
`

func TestConvertWordCapture(t *testing.T) {
	f, err := os.Open("testdata/procmon-word.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out strings.Builder
	rep, err := Convert(f, &out, wordOptions)
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != wordScenario {
		t.Errorf("converted:\n%s\nwant:\n%s", out.String(), wordScenario)
	}
	if rep.Ops != 31 || rep.Guesses != 0 || len(rep.Dropped) != 6 {
		t.Errorf("report = %+v, want 31 operations, no guesses and 6 kinds of row left out", rep)
	}
	// Nothing of the real names survives: the folder, the document, the
	// owner file made from its name, or anything outside the folder.
	for _, real := range []string{"Board", "Papers", "Quarterly", "arterly", "Report", "board", `\`, "someone", "Normal", "WINWORD", "powershell", "Explorer"} {
		if strings.Contains(out.String(), real) {
			t.Errorf("the scenario still holds %q", real)
		}
	}

	sc, err := Parse(strings.NewReader(out.String()), "word")
	if err != nil {
		t.Fatalf("the converted scenario doesn't parse: %v", err)
	}
	// Replayed against a plain folder, every operation gives the status
	// the capture recorded, on NTFS and ext4.
	if _, err := Run(context.Background(), sc, Folder(t.TempDir()), Options{Repeat: 1}); err != nil {
		t.Errorf("replaying the converted scenario on %s: %v", runtime.GOOS, err)
	}
}

// capture is a minimal Process Monitor export with the given rows after a
// mark for the action act.
func capture(rows ...string) string {
	return "\ufeff\"Time of Day\",\"Process Name\",\"PID\",\"Operation\",\"Path\",\"Result\",\"Detail\"\r\n" +
		`"1","w.exe","1","QueryOpen","X:\D\.mark-act","NAME NOT FOUND",""` + "\r\n" +
		strings.Join(rows, "\r\n") + "\r\n"
}

func TestConvertRefuses(t *testing.T) {
	opt := ConvertOptions{Name: "x", Root: `X:\D`, Document: "a.docx"}
	open := func(detail string) string {
		return `"2","w.exe","1","CreateFile","X:\D\a.docx","SUCCESS","` + detail + `"`
	}
	tests := []struct {
		name  string
		opt   ConvertOptions
		input string
		want  string
	}{
		{"no name", ConvertOptions{Root: `X:\D`, Document: "a.docx"}, capture(), "needs a name"},
		{"no root", ConvertOptions{Name: "x", Document: "a.docx"}, capture(), "root"},
		{"a document in a folder", ConvertOptions{Name: "x", Root: `X:\D`, Document: `sub\a.docx`}, capture(), "without a folder"},
		{"no Detail column", opt, "\"Operation\",\"Path\",\"Result\"\r\n", `no "Detail" column`},
		{"no Process Name column for a process filter", ConvertOptions{Name: "x", Root: `X:\D`, Document: "a.docx", Process: "w.exe"}, "\"Operation\",\"Path\",\"Result\",\"Detail\"\r\n", `no "Process Name" column`},
		{"no marks", opt, "\"Process Name\",\"Operation\",\"Path\",\"Result\",\"Detail\"\r\n\"w.exe\",\"CloseFile\",\"X:\\D\\a.docx\",\"SUCCESS\",\"\"\r\n", "no marks"},
		{"an unknown result", opt, capture(`"2","w.exe","1","CloseFile","X:\D\a.docx","STRANGE RESULT",""`), `the result "STRANGE RESULT" has no status`},
		{"an unknown access", opt, capture(open("Desired Access: Read Mind, Disposition: Open, Options: , ShareMode: Read, OpenResult: Opened")), `the access "Read Mind"`},
		{"an unknown disposition", opt, capture(open("Desired Access: Generic Read, Disposition: Sometimes, Options: , ShareMode: Read, OpenResult: Opened")), `the disposition "Sometimes"`},
		{"an unknown Share mode", opt, capture(open("Desired Access: Generic Read, Disposition: Open, Options: , ShareMode: Everything, OpenResult: Opened")), `the Share mode "Everything"`},
		{"a rename out of the folder", opt, capture(
			open("Desired Access: Delete, Disposition: Open, Options: , ShareMode: Read, OpenResult: Opened"),
			`"3","w.exe","1","SetRenameInformationFile","X:\D\a.docx","SUCCESS","ReplaceIfExists: False, FileName: X:\Elsewhere\a.docx"`), "out of the captured folder"},
		{"a second mark for an action", opt, capture(
			`"2","w.exe","1","QueryOpen","X:\D\.mark-other","NAME NOT FOUND",""`,
			`"3","w.exe","1","QueryOpen","X:\D\.mark-act","NAME NOT FOUND",""`), "a second mark for the action act"},
		{"a mark without a name", opt, capture(`"2","w.exe","1","QueryOpen","X:\D\.mark-","NAME NOT FOUND",""`), "needs an action name"},
		{"a count that isn't one", opt, capture(
			open("Desired Access: Generic Read/Write, Disposition: Open, Options: , ShareMode: Read, OpenResult: Opened"),
			`"3","w.exe","1","WriteFile","X:\D\a.docx","SUCCESS","Offset: zero, Length: 1"`), `"zero" isn't a count`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			_, err := Convert(strings.NewReader(tt.input), &out, tt.opt)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Convert = %v, want an error containing %q", err, tt.want)
			}
		})
	}
}

func TestConvertLeavesOutUnplacedRows(t *testing.T) {
	// A write on a Handle opened before the capture has nothing to go to.
	in := capture(`"2","w.exe","1","WriteFile","X:\D\a.docx","SUCCESS","Offset: 0, Length: 10, Priority: Normal"`)
	var out strings.Builder
	rep, err := Convert(strings.NewReader(in), &out, ConvertOptions{Name: "x", Root: `X:\D`, Document: "a.docx"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "# left out capture line 3: WriteFile with no Handle open on doc.docx in the capture") || rep.Dropped["WriteFile, no Handle"] != 1 || rep.Ops != 0 {
		t.Errorf("report %+v, scenario:\n%s", rep, out.String())
	}
}

func TestConvertRows(t *testing.T) {
	row := func(n int, op, path, result, detail string) string {
		return fmt.Sprintf(`"%d","w.exe","1","%s","%s","%s","%s"`, n, op, path, result, detail)
	}
	const shareAll = "ShareMode: Read, Write, Delete"
	tests := []struct {
		name    string
		rows    []string
		want    string
		dropped string
	}{
		{
			name: "an operation not modelled, whatever its result",
			rows: []string{
				row(3, "QueryRemoteProtocolInformation", `X:\D\a.docx`, "INVALID PARAMETER", ""),
				row(4, "FileSystemControl", `X:\D\a.docx`, "INVALID DEVICE REQUEST", "Control: FSCTL_GET_OBJECT_ID"),
				row(5, "NotifyChangeDirectory", `X:\D`, "", "Filter: FILE_NOTIFY_CHANGE_FILE_NAME"),
			},
			dropped: "QueryRemoteProtocolInformation",
		},
		{
			name: "a rename refused in its Ex form and made again, with the folder it renames into",
			rows: []string{
				row(3, "CreateFile", `X:\D\a.docx`, "SUCCESS", "Desired Access: Delete, Disposition: Open, Options: , "+shareAll+", OpenResult: Opened"),
				row(4, "CreateFile", `X:\D`, "SUCCESS", "Desired Access: Write Data/Add File, Synchronize, Disposition: Open, Options: , "+shareAll+", OpenResult: DoesNotExist"),
				row(5, "SetRenameInformationEx", `X:\D\a.docx`, "INVALID PARAMETER", `Flags: FILE_RENAME_REPLACE_IF_EXISTS, FileName: X:\D\b.tmp`),
				row(6, "SetRenameInformationFile", `X:\D\a.docx`, "SUCCESS", `ReplaceIfExists: True, FileName: X:\D\b.tmp`),
				row(7, "CloseFile", `X:\D`, "SUCCESS", ""),
				row(8, "CloseFile", `X:\D\b.tmp`, "SUCCESS", ""),
			},
			want:    "open h1 doc.docx open d rwd ok\nrename h1 file1.tmp replace ok\nclose h1 ok\n",
			dropped: "CreateFile, a rename's folder",
		},
		{
			name: "searches for one name",
			rows: []string{
				// A search of the folder above, for the captured folder's name.
				row(3, "QueryDirectory", `X:\D`, "SUCCESS", "FileInformationClass: FileIdBothDirectoryInformation, Filter: D, 2: D"),
				row(4, "CreateFile", `X:\D`, "SUCCESS", "Desired Access: Read Data/List Directory, Synchronize, Disposition: Open, Options: Directory, "+shareAll+", OpenResult: Opened"),
				row(5, "QueryDirectory", `X:\D\a.docx`, "SUCCESS", "FileInformationClass: FileIdBothDirectoryInformation, Filter: a.docx, 2: a.docx"),
				row(6, "QueryDirectory", `X:\D\gone.docx`, "NO SUCH FILE", "FileInformationClass: FileIdBothDirectoryInformation, Filter: gone.docx"),
				row(7, "CloseFile", `X:\D`, "SUCCESS", ""),
			},
			want: "open h1 . open r rwd dir ok\nfind doc.docx ok\nfind file1.docx notfound\nclose h1 ok\n",
		},
		{
			name:    "an open of a stream",
			rows:    []string{row(3, "CreateFile", `X:\D\a.docx:Zone.Identifier`, "NAME INVALID", "Desired Access: Read Attributes, Disposition: Open, Options: , "+shareAll)},
			dropped: "CreateFile, a stream",
		},
		{
			name:    "a name the file system refused",
			rows:    []string{row(3, "CreateFile", `X:\D\a.docx`, "NAME INVALID", "Desired Access: Read Attributes, Disposition: Open, Options: , "+shareAll)},
			dropped: "CreateFile name invalid",
		},
		{
			name:    "an open refused for asking for the audit settings",
			rows:    []string{row(3, "CreateFile", `X:\D\a.docx`, "ACCESS DENIED", "Desired Access: Write Data/Add File, Delete, Access System Security, Disposition: Open, Options: Non-Directory File, "+shareAll)},
			dropped: "CreateFile denied Access System Security",
		},
		{
			name: "a size shown as a date",
			rows: []string{
				row(3, "CreateFile", `X:\D\a.docx`, "SUCCESS", "Desired Access: Read Attributes, Disposition: Open, Options: , "+shareAll+", OpenResult: Opened"),
				row(4, "QueryNetworkOpenInformationFile", `X:\D\a.docx`, "SUCCESS", "CreationTime: 1/1/1601 8:00:00 AM, AllocationSize: 1/1/1601 8:00:00 AM, EndOfFile: 1/1/1601 8:00:00 AM, FileAttributes: A"),
				row(5, "CloseFile", `X:\D\a.docx`, "SUCCESS", ""),
			},
			want: "open h1 doc.docx open - rwd ok\nquery h1 ok\nclose h1 ok\n",
		},
		{
			name: "content written through a mapped view",
			rows: []string{
				row(3, "CreateFile", `X:\D\1A2B3C4D.tmp`, "SUCCESS", "Desired Access: Generic Read/Write, Delete, Disposition: OverwriteIf, Options: Non-Directory File, ShareMode: None, OpenResult: Created"),
				row(4, "SetEndOfFileInformationFile", `X:\D\1A2B3C4D.tmp`, "SUCCESS", "EndOfFile: 1,000"),
				row(5, "SetBasicInformationFile", `X:\D\1A2B3C4D.tmp`, "SUCCESS", "LastWriteTime: 12/6/2026 12:23:55 PM"),
				row(6, "CloseFile", `X:\D\1A2B3C4D.tmp`, "SUCCESS", ""),
			},
			want: "open h1 1A2B3C4D.tmp overwriteif rwd - file ok\ntruncate h1 1000 ok\n" +
				"# capture line 4 set the size of 1A2B3C4D.tmp, and the application didn't write to it before closing it: Office writes it through a mapped view, as the System process, which Process Monitor's default filters hide\n" +
				"write h1 0 1000 ok\nsetbasic h1 ok\nclose h1 ok\n",
		},
		{
			name: "a size set after writing",
			rows: []string{
				row(3, "CreateFile", `X:\D\1A2B3C4D.tmp`, "SUCCESS", "Desired Access: Generic Read/Write, Disposition: Create, Options: Non-Directory File, ShareMode: None, OpenResult: Created"),
				row(4, "WriteFile", `X:\D\1A2B3C4D.tmp`, "SUCCESS", "Offset: 0, Length: 10, Priority: Normal"),
				row(5, "SetEndOfFileInformationFile", `X:\D\1A2B3C4D.tmp`, "SUCCESS", "EndOfFile: 10"),
				row(6, "CloseFile", `X:\D\1A2B3C4D.tmp`, "SUCCESS", ""),
			},
			want: "open h1 1A2B3C4D.tmp create rw - file ok\nwrite h1 0 10 ok\ntruncate h1 10 ok\nclose h1 ok\n",
		},
		{
			name: "a row the latest Handle lacks the access for",
			rows: []string{
				row(3, "CreateFile", `X:\D\a.docx`, "SUCCESS", "Desired Access: Generic Read/Write, Disposition: Open, Options: , "+shareAll+", OpenResult: Opened"),
				row(4, "CreateFile", `X:\D\a.docx`, "SUCCESS", "Desired Access: Read Attributes, Disposition: Open, Options: , "+shareAll+", OpenResult: Opened"),
				row(5, "WriteFile", `X:\D\a.docx`, "SUCCESS", "Offset: 0, Length: 10, Priority: Normal"),
			},
			want: "open h1 doc.docx open rw rwd ok\nopen h2 doc.docx open - rwd ok\n" +
				"# guessed: h1 and h2 are open on doc.docx, so capture line 5's WriteFile goes to h1, the latest opened with the access it needs\n" +
				"write h1 0 10 ok\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			rep, err := Convert(strings.NewReader(capture(tt.rows...)), &out, ConvertOptions{Name: "x", Root: `X:\D`, Document: "a.docx"})
			if err != nil {
				t.Fatal(err)
			}
			_, body, _ := strings.Cut(out.String(), "action act\n")
			if body != tt.want {
				t.Errorf("the action is:\n%s\nwant:\n%s", body, tt.want)
			}
			if tt.dropped != "" && rep.Dropped[tt.dropped] == 0 {
				t.Errorf("rows left out: %v, want some for %q", rep.Dropped, tt.dropped)
			}
			if _, err := Parse(strings.NewReader(out.String()), "x"); err != nil {
				t.Errorf("the scenario doesn't parse: %v", err)
			}
		})
	}
}

func TestParseDetail(t *testing.T) {
	tests := []struct {
		in   string
		want map[string]string
	}{
		{"", map[string]string{}},
		{
			"Desired Access: Generic Read/Write, Delete, Disposition: OpenIf, Options: Synchronous IO Non-Alert, Non-Directory File, ShareMode: Read, Write",
			map[string]string{"Desired Access": "Generic Read/Write, Delete", "Disposition": "OpenIf", "Options": "Synchronous IO Non-Alert, Non-Directory File", "ShareMode": "Read, Write"},
		},
		{
			"Offset: 958,976, Length: 13,824, I/O Flags: Non-cached, Paging I/O, Priority: Normal",
			map[string]string{"Offset": "958,976", "Length": "13,824", "I/O Flags": "Non-cached, Paging I/O", "Priority": "Normal"},
		},
		{
			"FileInformationClass: FileIdBothDirectoryInformation, Filter: a.docx, 2: a.docx",
			map[string]string{"FileInformationClass": "FileIdBothDirectoryInformation", "Filter": "a.docx", "2": "a.docx"},
		},
		{
			`ReplaceIfExists: True, FileName: X:\D\new name.docx`,
			map[string]string{"ReplaceIfExists": "True", "FileName": `X:\D\new name.docx`},
		},
	}
	for _, tt := range tests {
		if got := parseDetail(tt.in); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("parseDetail(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
