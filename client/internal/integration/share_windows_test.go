//go:build integration && windows

package integration

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The share checks compare two mounts of the Volume (two Sessions) with a
// local NTFS folder. On NTFS both opens of a case are made in this process;
// on the Volume the first is made through one mount and the rest through
// the other, so the server is what checks them. They run against the
// server directly, without the proxy's latency, as there are thousands.

// Access and Share mode bits, as indexes: read 1, write 2, delete 4. Share
// mode indexes are FILE_SHARE_* values already.
const (
	bitRead   = 1
	bitWrite  = 2
	bitDelete = 4
	shareAll  = bitRead | bitWrite | bitDelete
)

// open is one open of a case: an access and Share mode, as bits, and an
// NtCreateFile disposition.
type open struct {
	access, share uint32
	disposition   uint32
}

func (o open) String() string {
	d := map[uint32]string{windows.FILE_OPEN: "open", windows.FILE_OVERWRITE: "overwrite", windows.FILE_SUPERSEDE: "supersede"}[o.disposition]
	return fmt.Sprintf("%s/share %s/%s", bitsString(o.access), bitsString(o.share), d)
}

func bitsString(b uint32) string {
	s := []byte("---")
	for i, c := range "RWD" {
		if b&(1<<i) != 0 {
			s[i] = byte(c)
		}
	}
	return string(s)
}

// accessMask is the access an open asks for. Every open reads attributes
// and can wait, as Windows' own opens do.
func (o open) accessMask() uint32 {
	mask := uint32(windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE)
	if o.access&bitRead != 0 {
		mask |= windows.FILE_READ_DATA
	}
	if o.access&bitWrite != 0 {
		mask |= windows.FILE_WRITE_DATA
	}
	if o.access&bitDelete != 0 {
		mask |= windows.DELETE
	}
	return mask
}

// writes reports whether the open writes the file: it asks for write
// access, or overwrites or supersedes it.
func (o open) writes() bool {
	return o.access&bitWrite != 0 || o.disposition != windows.FILE_OPEN
}

// onlyReads reports whether the open asks to read an existing file and
// nothing more, as readsAlone does in the client, which checks such opens
// against its Session's own (ADR 0006).
func (o open) onlyReads() bool {
	return o.access == bitRead && o.disposition == windows.FILE_OPEN
}

// skipsServer reports whether the client answers the open without
// registering a Handle (ADR 0006): it opens, and has no data access or
// only reads and shares everything.
func (o open) skipsServer() bool {
	return o.disposition == windows.FILE_OPEN && o.access&(bitWrite|bitDelete) == 0 &&
		(o.access&bitRead == 0 || o.share == shareAll)
}

// firstOpens is every access × Share mode, opening: the first open of each
// case.
func firstOpens() []open {
	var opens []open
	for a := range uint32(8) {
		for s := range uint32(8) {
			opens = append(opens, open{access: a, share: s, disposition: windows.FILE_OPEN})
		}
	}
	return opens
}

// status names an NTSTATUS for the results.
func status(s uint32) string {
	names := map[windows.NTStatus]string{
		windows.STATUS_SUCCESS:                "ok",
		windows.STATUS_SHARING_VIOLATION:      "SHARING_VIOLATION",
		windows.STATUS_ACCESS_DENIED:          "ACCESS_DENIED",
		windows.STATUS_DELETE_PENDING:         "DELETE_PENDING",
		windows.STATUS_OBJECT_NAME_NOT_FOUND:  "NAME_NOT_FOUND",
		windows.STATUS_OBJECT_NAME_COLLISION:  "NAME_COLLISION",
		windows.STATUS_OBJECT_PATH_NOT_FOUND:  "PATH_NOT_FOUND",
		windows.STATUS_CANNOT_DELETE:          "CANNOT_DELETE",
		windows.STATUS_FILE_IS_A_DIRECTORY:    "FILE_IS_A_DIRECTORY",
		windows.STATUS_NOT_A_DIRECTORY:        "NOT_A_DIRECTORY",
		windows.STATUS_INVALID_PARAMETER:      "INVALID_PARAMETER",
		windows.STATUS_DIRECTORY_NOT_EMPTY:    "DIRECTORY_NOT_EMPTY",
		windows.STATUS_FILE_DELETED:           "FILE_DELETED",
		windows.STATUS_INVALID_DEVICE_REQUEST: "INVALID_DEVICE_REQUEST",
	}
	if n, ok := names[windows.NTStatus(s)]; ok {
		return n
	}
	return fmt.Sprintf("%#x", s)
}

// statusOf returns the NTSTATUS an NT call returned.
func statusOf(err error) uint32 {
	if err == nil {
		return 0
	}
	var st windows.NTStatus
	if errors.As(err, &st) {
		return uint32(st)
	}
	return 0xFFFFFFFF
}

// ntCreate calls NtCreateFile on path, a Win32 path.
func ntCreate(path string, access, share, disposition, options uint32) (windows.Handle, uint32) {
	name, err := windows.NewNTUnicodeString(`\??\` + path)
	if err != nil {
		return 0, uint32(windows.STATUS_INVALID_PARAMETER)
	}
	oa := windows.OBJECT_ATTRIBUTES{ObjectName: name, Attributes: windows.OBJ_CASE_INSENSITIVE}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, access, &oa, &iosb, nil, windows.FILE_ATTRIBUTE_NORMAL, share, disposition,
		options|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	return h, statusOf(err)
}

// openFile makes o on the file at path.
func openFile(path string, o open) (windows.Handle, uint32) {
	return ntCreate(path, o.accessMask(), o.share, o.disposition, windows.FILE_NON_DIRECTORY_FILE)
}

// probe opens path for its attributes only, sharing everything, and
// closes it: the open Explorer makes.
func probe(path string) string {
	h, s := ntCreate(path, windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, shareAll, windows.FILE_OPEN, 0)
	if s == 0 {
		_ = windows.CloseHandle(h)
	}
	return status(s)
}

// syncFile is the file catchUp opens. A test that calls catchUp creates
// it through makeFiles.
const syncFile = `sync\file`

// catchUp makes a round trip to the server through the mount at dir, so
// that the steps after it compare the state both Sessions have, not how
// quickly messages arrive (ADR 0006). It's for two cases:
//
//   - After a change through the other side, so that a probe through dir
//     sees it. An open that skips the server is answered from the
//     Session's cache, which learns of other Sessions' changes only from
//     pushes, and the server replies to a call before pushing its changes
//     to the other Sessions.
//   - After a close through dir, so that the other side's next step
//     reaches the server after the close's Release, which Cleanup sends
//     without waiting for the reply.
//
// It opens syncFile through dir for writing, which the client can't answer
// from its cache, and closes it. It shares everything, so parallel callers
// in one Session don't block each other. Another Session's can still be
// refused, as only one Session at a time can write a file (ADR 0043), so a
// test that catches up through both sides uses requireCaughtUp.
//
// That's exact, with no polling. The server handles each Session's
// messages in order, so the open is answered after everything sent through
// dir before it. It pushes another Session's change in the same handler
// that replies to that Session, so the open is answered after the push, on
// the same connection. And the client applies each push before it reads
// the next message. If the server ever queued pushes or replies instead,
// the steps after catchUp would fail rather than flake. On NTFS it's an
// ordinary open.
func catchUp(dir string) string {
	h, st := openFile(filepath.Join(dir, syncFile), open{access: bitWrite, share: shareAll, disposition: windows.FILE_OPEN})
	if st == 0 {
		_ = windows.CloseHandle(h)
	}
	return status(st)
}

// renameTo does a classic rename (FileRenameInformation, not the POSIX
// FileRenameInformationEx) of the file or folder open as h.
func renameTo(h windows.Handle, target string, replace bool) uint32 {
	name, err := windows.UTF16FromString(`\??\` + target)
	if err != nil {
		return uint32(windows.STATUS_INVALID_PARAMETER)
	}
	name = name[:len(name)-1]
	// FILE_RENAME_INFORMATION: ReplaceIfExists, padded to the handle's
	// alignment, RootDirectory, FileNameLength, then the name.
	type header struct {
		ReplaceIfExists uint32
		RootDirectory   windows.Handle
		FileNameLength  uint32
	}
	nameOffset := unsafe.Offsetof(header{}.FileNameLength) + 4
	buf := make([]uint64, (int(nameOffset)+len(name)*2+7)/8)
	hdr := (*header)(unsafe.Pointer(&buf[0]))
	if replace {
		hdr.ReplaceIfExists = 1
	}
	hdr.FileNameLength = uint32(len(name) * 2)
	copy(unsafe.Slice((*uint16)(unsafe.Add(unsafe.Pointer(&buf[0]), nameOffset)), len(name)), name)
	var iosb windows.IO_STATUS_BLOCK
	return statusOf(windows.NtSetInformationFile(h, &iosb, (*byte)(unsafe.Pointer(&buf[0])),
		uint32(int(nameOffset)+len(name)*2), windows.FileRenameInformation))
}

// markDelete sets the file or folder open as h delete pending.
func markDelete(h windows.Handle) uint32 {
	deleteFile := byte(1)
	var iosb windows.IO_STATUS_BLOCK
	return statusOf(windows.NtSetInformationFile(h, &iosb, &deleteFile, 1, windows.FileDispositionInformation))
}

// sides is where a case's opens go: the first through a, the rest through
// b. On NTFS both name the same folder, and there are no mounts.
type sides struct {
	a, b   string
	mounts []*mount
}

// requireConnected fails the test if a mount of s lost its connection to
// the server during it. A reconnect changes which Handles the server
// knows of, and can leave a file's Handle unregistered, so the comparison
// with NTFS no longer means anything; failing says so plainly, rather than
// with misleading mismatches.
func requireConnected(t *testing.T, s sides) {
	t.Helper()
	if lost := lostConnection(s.mounts...); lost != "" {
		t.Fatalf("%s during the test, so its comparison with NTFS is void; rerun it (the mount logs follow)", lost)
	}
}

func (s sides) paths(name string) (string, string) {
	return filepath.Join(s.a, name), filepath.Join(s.b, name)
}

// shareSetUp mounts the Volume twice, and makes an NTFS folder.
func shareSetUp(t *testing.T) (ntfs, volume sides) {
	t.Helper()
	a := startMountAt(t, env.server, "")
	b := startMountAt(t, env.server, "")
	dir := t.TempDir()
	return sides{a: dir, b: dir}, sides{a: a.dir, b: b.dir, mounts: []*mount{a, b}}
}

// makeFiles creates names, with folders as needed, through the first side,
// and waits for the second side to see them all.
func makeFiles(t *testing.T, s sides, names []string) {
	t.Helper()
	for _, name := range names {
		pa, _ := s.paths(name)
		if err := os.MkdirAll(filepath.Dir(pa), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pa, []byte("content of "+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, 30*time.Second, "the other mount sees the files", func() bool {
		for _, name := range names {
			if _, pb := s.paths(name); probe(pb) != "ok" {
				return false
			}
		}
		return true
	})
}

// compare checks each case's NTFS result against the Volume's. A
// difference is allowed only where deviation says so; it's logged.
func compare(t *testing.T, cases []string, ntfs, vol []string, deviation func(i int) bool) {
	t.Helper()
	var deviations, mismatches int
	for i, name := range cases {
		if ntfs[i] == vol[i] {
			continue
		}
		if deviation(i) {
			deviations++
			t.Logf("expected deviation: %s: NTFS %s, Volume %s", name, ntfs[i], vol[i])
			continue
		}
		mismatches++
		if mismatches <= 50 {
			t.Errorf("%s: NTFS %s, Volume %s", name, ntfs[i], vol[i])
		}
	}
	t.Logf("%d cases: %d match NTFS, %d expected deviations, %d mismatches",
		len(cases), len(cases)-deviations-mismatches, deviations, mismatches)
}

// TestShareModesMatchNTFS opens a file twice, the second open from the
// other Session, for every access × Share mode of the first and every
// access × Share mode × open, overwrite or supersede of the second: 12,288
// pairs. The allowed differences are ADR 0006's, that an open that skips
// the server neither refuses nor is refused by another Session's open, and
// ADR 0043's, that a second Session can't write a file the first has open
// for writing, whatever the Share modes allow.
func TestShareModesMatchNTFS(t *testing.T) {
	ntfs, vol := shareSetUp(t)
	pairs := sharePairs()
	ntfsResults, volResults := runPairs(t, ntfs, vol, pairs)
	sharing := "second " + status(uint32(windows.STATUS_SHARING_VIOLATION))
	compare(t, pairNames(pairs), ntfsResults, volResults, func(i int) bool {
		first, second := pairs[i][0], pairs[i][1]
		skipped := ntfsResults[i] == sharing && volResults[i] == "second ok" &&
			(first.skipsServer() || second.skipsServer())
		oneWriter := ntfsResults[i] == "second ok" && volResults[i] == sharing &&
			first.access&bitWrite != 0 && second.writes()
		return skipped || oneWriter
	})
	noConflictedCopies(t, vol, "open")
}

// TestShareModesOfOneSessionMatchNTFS makes TestShareModesMatchNTFS's
// pairs with both opens through one mount, so one Session. The client
// refuses an open that only reads and clashes with its own opens itself,
// before asking the server (#515), and WinFsp's kernel refuses the rest
// once the server has answered, so every pair must match NTFS. An open the
// kernel has just refused still counts in the client until its Close
// arrives, which ADR 0006 accepts, so openPair tries a first open again
// where that can be why it's refused (#694).
func TestShareModesOfOneSessionMatchNTFS(t *testing.T) {
	m := startMountAt(t, env.server, "")
	ntfs, vol := sides{a: t.TempDir()}, sides{a: m.dir, b: m.dir, mounts: []*mount{m}}
	ntfs.b = ntfs.a
	pairs := sharePairs()
	ntfsResults, volResults := runPairs(t, ntfs, vol, pairs)
	compare(t, pairNames(pairs), ntfsResults, volResults, func(int) bool { return false })
	noConflictedCopies(t, vol, "open")
}

// sharePairs is every access × Share mode of a first open against every
// access × Share mode × open, overwrite or supersede of a second: 12,288
// pairs.
func sharePairs() [][2]open {
	var pairs [][2]open
	for _, first := range firstOpens() {
		for _, d := range []uint32{windows.FILE_OPEN, windows.FILE_OVERWRITE, windows.FILE_SUPERSEDE} {
			for _, second := range firstOpens() {
				second.disposition = d
				pairs = append(pairs, [2]open{first, second})
			}
		}
	}
	return pairs
}

// pairNames names each pair, for the results.
func pairNames(pairs [][2]open) []string {
	names := make([]string, len(pairs))
	for i, p := range pairs {
		names[i] = fmt.Sprintf("first %s, second %s", p[0], p[1])
	}
	return names
}

// runPairs makes each pair on NTFS and then on the Volume, with openPair,
// and returns how they went on each. With one mount it logs how many first
// opens were tried again, as a rise in that count can be a fault that the
// retry hides.
func runPairs(t *testing.T, ntfs, vol sides, pairs [][2]open) (ntfsResults, volResults []string) {
	t.Helper()
	// Workers each have a file of their own, as Share modes are per file.
	const workers = 8
	var files []string
	for w := range workers {
		files = append(files, fmt.Sprintf(`open\file-%d.bin`, w))
	}
	files = append(files, syncFile)
	makeFiles(t, ntfs, files)
	makeFiles(t, vol, files)

	run := func(s sides) []string {
		results := make([]string, len(pairs))
		var retries atomic.Int64
		var wg sync.WaitGroup
		for w := range workers {
			wg.Go(func() {
				afterRefusal := false
				for i := w; i < len(pairs); i += workers {
					var retried bool
					results[i], retried = openPair(s, files[w], pairs[i][0], pairs[i][1], afterRefusal)
					if retried {
						retries.Add(1)
					}
					afterRefusal = results[i] == "second "+status(uint32(windows.STATUS_SHARING_VIOLATION))
				}
			})
		}
		wg.Wait()
		if len(s.mounts) == 1 {
			t.Logf("Volume: %d first opens tried again, after a refused second open", retries.Load())
		}
		return results
	}
	start := time.Now()
	ntfsResults = run(ntfs)
	t.Logf("NTFS: %d pairs in %s", len(pairs), time.Since(start).Round(time.Millisecond))
	start = time.Now()
	volResults = run(vol)
	t.Logf("Volume: %d pairs in %s", len(pairs), time.Since(start).Round(time.Millisecond))
	requireConnected(t, vol)
	return ntfsResults, volResults
}

// openPair makes first on name through side a and then second through
// side b, closes both, and returns how they went. Side b catches up after
// its close, so the next pair's first open reaches the server after the
// Release.
//
// afterRefusal says that the pair before on name ended with its second open
// refused with a Sharing violation. With one mount, WinFsp's kernel can be
// what refused it, after the client let it through. The kernel posts that
// open's Close without waiting for it, and until the client handles it, the
// client counts the open, and can refuse one that only reads for clashing
// with it. ADR 0006 accepts that gap, so such a first open is tried again
// for up to a second, and retried reports that it was. One refused for
// longer fails the pair. Catching up wouldn't do, as a round trip to the
// server doesn't wait for the Close. Two mounts can't meet the gap: WinFsp
// checks each mount's opens apart, so the server refuses the second open,
// and nothing is left to count.
func openPair(s sides, name string, first, second open, afterRefusal bool) (result string, retried bool) {
	pa, pb := s.paths(name)
	h1, s1 := openFile(pa, first)
	if len(s.mounts) == 1 && afterRefusal && first.onlyReads() {
		for start := time.Now(); s1 == uint32(windows.STATUS_SHARING_VIOLATION) && time.Since(start) < time.Second; {
			retried = true
			time.Sleep(time.Millisecond)
			h1, s1 = openFile(pa, first)
		}
	}
	if s1 != 0 {
		return "first " + status(s1), retried
	}
	defer func() { _ = windows.CloseHandle(h1) }()
	h2, s2 := openFile(pb, second)
	result = "second " + status(s2)
	if s2 == 0 {
		_ = windows.CloseHandle(h2)
		if c := catchUp(s.b); c != "ok" {
			result += ", catch up " + c
		}
	}
	return result, retried
}

// noConflictedCopies checks that the folder holds no conflicted or
// recovered copies: the checks write, so a lost generation would show as
// one.
func noConflictedCopies(t *testing.T, s sides, dir string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(s.a, dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "conflicted copy") || strings.Contains(e.Name(), "unsaved changes") {
			t.Errorf("%s holds %s", dir, e.Name())
		}
	}
}

// TestRenameAndDeleteMatchNTFS holds a file open through the first
// Session, with every access × Share mode, and then from the other renames
// a file onto it, renames its folder, or marks it delete pending (ADR
// 0007's classic rules). It also holds a folder itself open, and renames
// it, or the folder above it, from the other. The allowed differences are
// ADR 0006's, that an open that skips the server blocks nothing in another
// Session, a folder's included unless it asks for delete access, and ADR
// 0043's, that a file open for writing can't be marked from another.
func TestRenameAndDeleteMatchNTFS(t *testing.T) {
	ntfs, vol := shareSetUp(t)
	firsts := firstOpens()
	var files []string
	for i := range firsts {
		files = append(files,
			fmt.Sprintf(`over\target-%d`, i), fmt.Sprintf(`over\source-%d`, i),
			fmt.Sprintf(`folder\dir-%d\inner`, i),
			fmt.Sprintf(`delete\file-%d`, i),
			fmt.Sprintf(`held\dir-%d\inner`, i),
			fmt.Sprintf(`above\dir-%d\sub\inner`, i))
	}
	files = append(files, syncFile)
	makeFiles(t, ntfs, files)
	makeFiles(t, vol, files)

	kinds := []struct {
		name string
		run  func(t *testing.T, s sides, i int, first open) string
		// refused is, where the first open is of a folder, NTFS's result
		// when the rename is refused.
		refused string
	}{
		{"rename onto an open file", renameOver, ""},
		{"rename the folder of an open file", renameFolder, ""},
		{"mark an open file delete pending", deletePending, ""},
		{"rename an open folder", renameHeldFolder, "open folder " + status(uint32(windows.STATUS_SHARING_VIOLATION))},
		{"rename the folder above an open folder", renameAboveHeldFolder, "rename " + status(uint32(windows.STATUS_ACCESS_DENIED))},
	}
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			ntfsResults := make([]string, len(firsts))
			volResults := make([]string, len(firsts))
			names := make([]string, len(firsts))
			for i, first := range firsts {
				names[i] = "first " + first.String()
				ntfsResults[i] = k.run(t, ntfs, i, first)
				volResults[i] = k.run(t, vol, i, first)
			}
			requireConnected(t, vol)
			compare(t, names, ntfsResults, volResults, func(i int) bool {
				// Refused, the mark leaves the file as it was: every probe
				// finds it.
				oneWriter := k.name == "mark an open file delete pending" && firsts[i].access&bitWrite != 0 &&
					strings.HasPrefix(ntfsResults[i], "mark ok") &&
					volResults[i] == "mark "+status(uint32(windows.STATUS_SHARING_VIOLATION))+
						", probe a ok, probe b ok, after the mark closes: probe a ok, at the end: probe a ok"
				if k.refused != "" {
					// A folder's open registers no Handle unless it asks
					// for delete access (#510), so a rename NTFS refuses,
					// for the open's Share mode or for the open inside,
					// goes through. Nothing else may differ.
					return firsts[i].access&bitDelete == 0 && ntfsResults[i] == k.refused && volResults[i] == "rename ok"
				}
				return firsts[i].skipsServer() || oneWriter
			})
		})
	}
}

// renameOver holds target-i open with first, and renames source-i onto it
// from the other side.
func renameOver(_ *testing.T, s sides, i int, first open) string {
	ta, tb := s.paths(fmt.Sprintf(`over\target-%d`, i))
	_, sb := s.paths(fmt.Sprintf(`over\source-%d`, i))
	h1, s1 := openFile(ta, first)
	if s1 != 0 {
		return "first " + status(s1)
	}
	defer func() { _ = windows.CloseHandle(h1) }()
	h, so := ntCreate(sb, windows.DELETE|windows.SYNCHRONIZE, shareAll, windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE)
	if so != 0 {
		return "open source " + status(so)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	return "rename " + status(renameTo(h, tb, true))
}

// renameFolder holds dir-i\inner open with first, and renames dir-i from
// the other side.
func renameFolder(_ *testing.T, s sides, i int, first open) string {
	ia, _ := s.paths(fmt.Sprintf(`folder\dir-%d\inner`, i))
	_, db := s.paths(fmt.Sprintf(`folder\dir-%d`, i))
	h1, s1 := openFile(ia, first)
	if s1 != 0 {
		return "first " + status(s1)
	}
	defer func() { _ = windows.CloseHandle(h1) }()
	h, so := ntCreate(db, windows.DELETE|windows.SYNCHRONIZE, shareAll, windows.FILE_OPEN, windows.FILE_DIRECTORY_FILE)
	if so != 0 {
		return "open folder " + status(so)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	return "rename " + status(renameTo(h, db+"-moved", false))
}

// renameHeldFolder holds dir-i open with first, as a folder, and renames
// it from the other side.
func renameHeldFolder(_ *testing.T, s sides, i int, first open) string {
	dir := fmt.Sprintf(`held\dir-%d`, i)
	return holdAndRenameFolder(s, dir, dir, first)
}

// renameAboveHeldFolder holds dir-i\sub open with first, as a folder, and
// renames dir-i from the other side.
func renameAboveHeldFolder(_ *testing.T, s sides, i int, first open) string {
	dir := fmt.Sprintf(`above\dir-%d`, i)
	return holdAndRenameFolder(s, dir+`\sub`, dir, first)
}

// holdAndRenameFolder holds the folder held open with first through the
// first side, and renames the folder renamed from the other.
func holdAndRenameFolder(s sides, held, renamed string, first open) string {
	ha, _ := s.paths(held)
	_, rb := s.paths(renamed)
	h1, s1 := ntCreate(ha, first.accessMask(), first.share, first.disposition, windows.FILE_DIRECTORY_FILE)
	if s1 != 0 {
		return "first " + status(s1)
	}
	defer func() { _ = windows.CloseHandle(h1) }()
	h, so := ntCreate(rb, windows.DELETE|windows.SYNCHRONIZE, shareAll, windows.FILE_OPEN, windows.FILE_DIRECTORY_FILE)
	if so != 0 {
		return "open folder " + status(so)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	return "rename " + status(renameTo(h, rb+"-moved", false))
}

// deletePending holds file-i open with first, marks it delete pending from
// the other side, and probes it from both sides while it's marked, after
// the marking handle closes, and once the first closes too. The first side
// catches up with the mark before its probes, and the other side catches
// up after the marking handle closes.
func deletePending(t *testing.T, s sides, i int, first open) string {
	t.Helper()
	pa, pb := s.paths(fmt.Sprintf(`delete\file-%d`, i))
	h1, s1 := openFile(pa, first)
	if s1 != 0 {
		return "first " + status(s1)
	}
	firstOpen := true
	defer func() {
		if firstOpen {
			_ = windows.CloseHandle(h1)
		}
	}()
	h, so := ntCreate(pb, windows.DELETE|windows.SYNCHRONIZE, shareAll, windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE)
	if so != 0 {
		return "open to delete " + status(so)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "mark %s", status(markDelete(h)))
	requireCaughtUp(t, s.a)
	fmt.Fprintf(&b, ", probe a %s, probe b %s", probe(pa), probe(pb))
	_ = windows.CloseHandle(h)
	// The first side's close is the last release only once the server has
	// had the mark's.
	requireCaughtUp(t, s.b)
	fmt.Fprintf(&b, ", after the mark closes: probe a %s", probe(pa))
	_ = windows.CloseHandle(h1)
	firstOpen = false
	fmt.Fprintf(&b, ", at the end: probe a %s", probe(pa))
	return b.String()
}

// TestPlainDeleteIsDeletePending deletes a file with DeleteFileW while the
// other Session has it open for reading, sharing delete, which registers a
// Handle (an open that skips the server wouldn't stop the delete, ADR
// 0006, and one for writing refuses it, ADR 0043). Windows tries
// a POSIX delete first: NTFS
// removes the name at once, while the Volume takes the classic delete and
// leaves the file delete pending until the last Handle closes (ADR 0007).
func TestPlainDeleteIsDeletePending(t *testing.T) {
	ntfs, vol := shareSetUp(t)
	const name = `plain\file`
	makeFiles(t, ntfs, []string{name, syncFile})
	makeFiles(t, vol, []string{name, syncFile})
	run := func(t *testing.T, s sides) string {
		t.Helper()
		pa, pb := s.paths(name)
		h1, s1 := openFile(pa, open{access: bitRead, share: bitRead | bitDelete, disposition: windows.FILE_OPEN})
		if s1 != 0 {
			return "first " + status(s1)
		}
		result := "delete ok"
		if err := windows.DeleteFile(windows.StringToUTF16Ptr(pb)); err != nil {
			result = "delete " + err.Error()
		}
		// The first side's close is the last release only once the server
		// has had the delete's, and it has to know the file is delete
		// pending, to forget it once its close removes it.
		requireCaughtUp(t, s.b, s.a)
		result += ", probe b " + probe(pb)
		_ = windows.CloseHandle(h1)
		return result + ", at the end: probe a " + probe(pa)
	}
	tests := []struct {
		name string
		s    sides
		want string
	}{
		{"NTFS", ntfs, "delete ok, probe b NAME_NOT_FOUND, at the end: probe a NAME_NOT_FOUND"},
		{"the Volume", vol, "delete ok, probe b DELETE_PENDING, at the end: probe a NAME_NOT_FOUND"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := run(t, tt.s)
			requireConnected(t, tt.s)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// TestPlainDeleteOfAFileOpenForWriting deletes a file with DeleteFileW
// while the other Session has it open for writing, sharing everything.
// NTFS removes it; the Volume refuses, leaving it as it was, as it would
// otherwise go when its writer closes it, with what was written (ADR 0043).
func TestPlainDeleteOfAFileOpenForWriting(t *testing.T) {
	ntfs, vol := shareSetUp(t)
	const name = `plain\writing`
	makeFiles(t, ntfs, []string{name, syncFile})
	makeFiles(t, vol, []string{name, syncFile})
	run := func(s sides) string {
		pa, pb := s.paths(name)
		h1, s1 := openFile(pa, open{access: bitRead | bitWrite, share: shareAll, disposition: windows.FILE_OPEN})
		if s1 != 0 {
			return "first " + status(s1)
		}
		result := "delete ok"
		switch err := windows.DeleteFile(windows.StringToUTF16Ptr(pb)); {
		case errors.Is(err, windows.ERROR_SHARING_VIOLATION):
			result = "delete SHARING_VIOLATION"
		case err != nil:
			result = "delete " + err.Error()
		}
		if c := catchUp(s.a); c != "ok" {
			result += ", catch up " + c
		}
		result += ", probe b " + probe(pb)
		_ = windows.CloseHandle(h1)
		return result + ", at the end: probe a " + probe(pa)
	}
	tests := []struct {
		name string
		s    sides
		want string
	}{
		{"NTFS", ntfs, "delete ok, probe b NAME_NOT_FOUND, at the end: probe a NAME_NOT_FOUND"},
		{"the Volume", vol, "delete SHARING_VIOLATION, probe b ok, at the end: probe a ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := run(tt.s)
			requireConnected(t, tt.s)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// TestPlainDeleteWhileOpenHere deletes a file through one open while the
// same Session has it open through another, and closes the deleting open
// first (#613). It's marked with a classic delete, or opened to be deleted
// on close. The file is delete pending for the other Session from then, but
// the open that remains can still read it, though it may have no Handle on
// the server (ADR 0006). It goes as that one closes, whatever its access.
// The other Session makes the file, so that nothing here has it cached.
func TestPlainDeleteWhileOpenHere(t *testing.T) {
	ntfs, vol := shareSetUp(t)
	ways := []struct {
		name    string
		options uint32
	}{{"marked", 0}, {"delete-on-close", windows.FILE_DELETE_ON_CLOSE}}
	remaining := []struct {
		name   string
		access uint32
	}{{"reads", bitRead}, {"writes", bitRead | bitWrite}, {"deletes", bitRead | bitDelete}}
	var names []string
	for _, w := range ways {
		for _, r := range remaining {
			names = append(names, fmt.Sprintf(`plain\%s-%s`, w.name, r.name))
		}
	}
	for _, s := range []sides{ntfs, vol} {
		makeFiles(t, sides{a: s.b, b: s.a, mounts: s.mounts}, append([]string{syncFile}, names...))
	}
	run := func(t *testing.T, s sides, name string, options, access uint32) string {
		t.Helper()
		here, there := s.paths(name)
		stays, st := openFile(here, open{access: access, share: shareAll, disposition: windows.FILE_OPEN})
		if st != 0 {
			return "first " + status(st)
		}
		defer func() {
			if stays != 0 {
				_ = windows.CloseHandle(stays)
			}
		}()
		h, st := ntCreate(here, windows.DELETE|windows.SYNCHRONIZE, shareAll, windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE|options)
		if st != 0 {
			return "open to delete " + status(st)
		}
		var b strings.Builder
		if options == 0 {
			fmt.Fprintf(&b, "mark %s, ", status(markDelete(h)))
		}
		_ = windows.CloseHandle(h)
		requireCaughtUp(t, s.a, s.b)
		fmt.Fprintf(&b, "closed: probe there %s, ", probe(there))
		buf := make([]byte, 100)
		var n uint32
		if err := windows.ReadFile(stays, buf, &n, nil); err != nil {
			fmt.Fprintf(&b, "read %v, ", err)
		} else if got := string(buf[:n]); got != "content of "+name {
			fmt.Fprintf(&b, "read %q, ", got)
		} else {
			b.WriteString("read ok, ")
		}
		_ = windows.CloseHandle(stays)
		stays = 0
		requireCaughtUp(t, s.a, s.b)
		fmt.Fprintf(&b, "at the end: probe here %s, probe there %s", probe(here), probe(there))
		return b.String()
	}
	const want = "closed: probe there DELETE_PENDING, read ok, at the end: probe here NAME_NOT_FOUND, probe there NAME_NOT_FOUND"
	i := 0
	for _, w := range ways {
		for _, r := range remaining {
			name := names[i]
			i++
			t.Run(w.name+", the other open "+r.name, func(t *testing.T) {
				want := want
				if w.options == 0 {
					want = "mark ok, " + want
				}
				if got := run(t, ntfs, name, w.options, r.access); got != want {
					t.Errorf("NTFS: got %q, want %q", got, want)
				}
				got := run(t, vol, name, w.options, r.access)
				requireConnected(t, vol)
				if got != want {
					t.Errorf("the Volume: got %q, want %q", got, want)
				}
			})
		}
	}
}

// The file names a replaced file's cases use, each in a folder of its own.
const (
	replacedName = "doc"     // opened, then replaced from the other side
	movedName    = "doc.old" // where the replaced file goes
	newName      = "doc.tmp" // the new file, before it's moved to replacedName
)

// heldMapping is what the first open did with a view of the file before
// the file was replaced.
type heldMapping int

const (
	neverMapped heldMapping = iota
	mappedThenUnmapped
	stillMapped
)

func (m heldMapping) String() string {
	return [...]string{"never mapped", "mapped then unmapped", "still mapped"}[m]
}

// replacedFile is a file side a holds open that side b has replaced.
type replacedFile struct {
	old          windows.Handle // side a's open of the replaced file
	closeHandle  func()         // closes old, once, but not a view of it
	closeOld     func()         // closes old and any view of it, once
	docB, movedB string         // the same two files, through side b
	doc, moved   string         // the new and the replaced file, through side a
	oldID, newID uint64
	oldSize      int
	newSize      int
	s            sides
}

// TestShareModesOfAReplacedFile holds a file open through one Session
// while the other replaces it as Word saves: it renames the file away and
// renames a new one to its name. WinFsp's kernel matches open files by
// name, so an open of the new file would join the old one's in the kernel
// (#573), and a view of it would show and change the old file (#580). So
// the client refuses the new file's opens with a Sharing violation until
// the old one is closed and unmapped. The cases compare that with NTFS,
// where they're separate files. The differences allowed are ADR 0006's,
// each with the exact result the Volume gives.
func TestShareModesOfAReplacedFile(t *testing.T) {
	ntfs, vol := shareSetUp(t)
	makeFiles(t, ntfs, []string{syncFile})
	makeFiles(t, vol, []string{syncFile})
	readAll := open{access: bitRead, share: shareAll, disposition: windows.FILE_OPEN}
	// A reader that lets the file be moved, and Word's edit open.
	reader := open{access: bitRead, share: bitRead | bitDelete, disposition: windows.FILE_OPEN}
	edit := open{access: bitRead | bitWrite, share: bitRead, disposition: windows.FILE_OPEN}
	// A read-only open that clashes with reader, which shares read.
	denyRead := open{access: bitRead, share: bitDelete, disposition: windows.FILE_OPEN}

	type replacedCase struct {
		name             string
		first            open
		mapping          heldMapping
		oldSize, newSize int
		// deviation is the Volume's result where it isn't NTFS's.
		deviation string
		run       func(t *testing.T, r replacedFile) string
	}
	sharing := status(uint32(windows.STATUS_SHARING_VIOLATION))
	cases := []replacedCase{
		{"an edit open of the new file", reader, neverMapped, 5000, 20000, sharing + ", after the old open closes ok", func(_ *testing.T, r replacedFile) string {
			result := openAndClose(r.doc, edit)
			r.closeOld()
			return result + ", after the old open closes " + openAndClose(r.doc, edit)
		}},
		{"an edit open of the old file at its new name", reader, neverMapped, 5000, 20000, "ok", func(_ *testing.T, r replacedFile) string {
			return openAndClose(r.moved, edit)
		}},
		{"a clashing read-only open of the old file at its new name", reader, neverMapped, 5000, 20000, "", func(_ *testing.T, r replacedFile) string {
			return openAndClose(r.moved, denyRead)
		}},
		{"an open of the new file for its attributes", readAll, neverMapped, 5000, 20000, sharing, func(_ *testing.T, r replacedFile) string {
			return probe(r.doc)
		}},
		{"a read of a range locked in the old file", readAll, neverMapped, 5000, 20000, sharing, func(t *testing.T, r replacedFile) string {
			if err := windows.LockFileEx(r.old, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 10, 0, new(windows.Overlapped)); err != nil {
				t.Fatalf("locking the old file: %v", err)
			}
			return withOpen(r.doc, readAll, readPlain)
		}},
		{"size and ID once the old open closes", readAll, neverMapped, 5000, 20000, "", func(_ *testing.T, r replacedFile) string {
			r.closeOld()
			return withOpenOnceFree(r.doc, readAll, r.info)
		}},
		// A view outlives the handle it was made through, and the kernel
		// keeps the old file at the name for as long.
		{"a mapped read while only a view of the old file is left", readAll, stillMapped, 5000, 20000, sharing + ", once unmapped 20000 n", func(_ *testing.T, r replacedFile) string {
			r.closeHandle()
			result := withOpen(r.doc, readAll, readMapped)
			r.closeOld()
			return result + ", once unmapped " + withOpenOnceFree(r.doc, readAll, readMapped)
		}},
	}
	for _, m := range []heldMapping{neverMapped, mappedThenUnmapped, stillMapped} {
		for _, size := range []struct {
			name     string
			old, new int
		}{{"longer", 5000, 20000}, {"shorter", 20000, 5000}} {
			for _, read := range []struct {
				name string
				read func(h windows.Handle) string
			}{{"plain", readPlain}, {"mapped", readMapped}} {
				cases = append(cases,
					replacedCase{
						fmt.Sprintf("a %s read of a %s file, the old one %s", read.name, size.name, m),
						readAll, m, size.old, size.new, sharing, func(_ *testing.T, r replacedFile) string {
							return withOpen(r.doc, readAll, read.read)
						}},
					replacedCase{
						fmt.Sprintf("a %s read of a %s file, the old one %s, then closed", read.name, size.name, m),
						readAll, m, size.old, size.new, "", func(_ *testing.T, r replacedFile) string {
							r.closeOld()
							return withOpenOnceFree(r.doc, readAll, read.read)
						}})
			}
		}
	}

	// Each write goes through the new file's open, with the old file's open
	// only reading, or writing too. Refused, it changes neither file.
	readWriteAll := open{access: bitRead | bitWrite, share: shareAll, disposition: windows.FILE_OPEN}
	for _, first := range []struct {
		name string
		open open
	}{{"open to read", readAll}, {"open to write", readWriteAll}} {
		for _, m := range []heldMapping{neverMapped, mappedThenUnmapped, stillMapped} {
			for _, size := range []struct {
				name     string
				old, new int
			}{{"longer", 5000, 20000}, {"shorter", 20000, 5000}} {
				for _, write := range []struct {
					name  string
					write func(h windows.Handle) string
				}{{"plain", writePlain}, {"mapped", writeMapped}, {"mapped but never flushed", writeUnflushed}} {
					deviation := fmt.Sprintf("write %s; new file: %d n; old file: %d o", sharing, size.new, size.old)
					cases = append(cases, replacedCase{
						fmt.Sprintf("a %s write to a %s file, the old one %s and %s", write.name, size.name, first.name, m),
						first.open, m, size.old, size.new, deviation, func(t *testing.T, r replacedFile) string {
							return r.afterWrite(t, withOpen(r.doc, readWriteAll, write.write))
						}})
				}
			}
		}
	}

	names := make([]string, len(cases))
	ntfsResults := make([]string, len(cases))
	volResults := make([]string, len(cases))
	for i, c := range cases {
		names[i] = c.name
		t.Run(c.name, func(t *testing.T) {
			dir := fmt.Sprintf("replaced-%d", i)
			held := replaceHeld(t, ntfs, dir, c.first, c.mapping, c.oldSize, c.newSize)
			ntfsResults[i] = c.run(t, held)
			held = replaceHeld(t, vol, dir, c.first, c.mapping, c.oldSize, c.newSize)
			volResults[i] = c.run(t, held)
			t.Logf("NTFS: %s", ntfsResults[i])
			t.Logf("Volume: %s", volResults[i])
		})
	}
	requireConnected(t, vol)
	compare(t, names, ntfsResults, volResults, func(i int) bool { return cases[i].deviation != "" && volResults[i] == cases[i].deviation })
}

// replaceHeld makes a file of oldSize 'o's in dir, opens it with first
// through side a, and replaces it through side b with one of newSize 'n's,
// as Word saves. It returns once side a, and on the Volume its kernel, has
// heard of the change.
func replaceHeld(t *testing.T, s sides, dir string, first open, mapping heldMapping, oldSize, newSize int) replacedFile {
	t.Helper()
	docA, docB := s.paths(filepath.Join(dir, replacedName))
	movedA, movedB := s.paths(filepath.Join(dir, movedName))
	_, newB := s.paths(filepath.Join(dir, newName))
	makeFiles(t, s, []string{filepath.Join(dir, replacedName)})
	if err := os.WriteFile(docA, bytes.Repeat([]byte("o"), oldSize), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newB, bytes.Repeat([]byte("n"), newSize), 0o644); err != nil {
		t.Fatal(err)
	}
	requireCaughtUp(t, s.a, s.b, s.a)

	r := replacedFile{doc: docA, moved: movedA, docB: docB, movedB: movedB, oldSize: oldSize, newSize: newSize, s: s}
	var st uint32
	if r.old, st = openFile(docA, first); st != 0 {
		t.Fatalf("opening the file to hold: %s", status(st))
	}
	var held *view
	r.closeHandle = sync.OnceFunc(func() { _ = windows.CloseHandle(r.old) })
	r.closeOld = sync.OnceFunc(func() {
		if held != nil {
			held.close()
		}
		r.closeHandle()
	})
	t.Cleanup(r.closeOld)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(r.old, &info); err != nil {
		t.Fatal(err)
	}
	r.oldID = fileID(info)
	if mapping != neverMapped {
		v, err := mapFile(r.old, false)
		if err != nil {
			t.Fatalf("mapping the file to hold: %v", err)
		}
		if got, want := v.runs(oldSize), fmt.Sprintf("%d o", oldSize); got != want {
			t.Fatalf("the held file's view has %s, want %s", got, want)
		}
		if mapping == stillMapped {
			held = &v
		} else {
			v.close()
		}
	}

	var w *folderWatch
	if len(s.mounts) > 0 {
		w = watchFolder(t, filepath.Dir(docA))
	}
	for _, move := range [][2]string{{docB, movedB}, {newB, docB}} {
		h, st := ntCreate(move[0], windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, shareAll, windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE)
		if st != 0 {
			t.Fatalf("opening %s to rename it: %s", move[0], status(st))
		}
		st = renameTo(h, move[1], false)
		if st == 0 && move[1] == docB {
			if err := windows.GetFileInformationByHandle(h, &info); err != nil {
				t.Error(err)
			}
			r.newID = fileID(info)
		}
		_ = windows.CloseHandle(h)
		if st != 0 {
			t.Fatalf("renaming %s: %s", move[0], status(st))
		}
	}
	requireCaughtUp(t, s.b, s.a)
	if w != nil {
		// WinFsp drops what it cached of a file before it tells watchers.
		w.wait(t, change{windows.FILE_ACTION_REMOVED, replacedName}, change{windows.FILE_ACTION_ADDED, replacedName})
	}
	return r
}

// proofRefused counts the refusals requireCaughtUp accepted. Temporary
// (#729).
var proofRefused atomic.Int64

// requireCaughtUp makes catchUp's round trip through each of dirs in turn.
// Taking turns, one Session's open can reach the server before the other's
// Release, and be refused as a second writer (ADR 0043). The server has
// answered it all the same, in order, so that's a round trip too.
func requireCaughtUp(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		c := catchUp(dir)
		if c != "ok" && c != status(uint32(windows.STATUS_SHARING_VIOLATION)) {
			t.Fatalf("catching up through %s: %s", dir, c)
		}
		if c != "ok" {
			proofRefused.Add(1)
		}
	}
}

// afterWrite closes the old file, and returns how a write to the new one
// went, with what each file then holds. It reads them through side b, which
// has neither open, so its kernel shares nothing between them.
func (r replacedFile) afterWrite(t *testing.T, wrote string) string {
	t.Helper()
	r.closeOld()
	requireCaughtUp(t, r.s.a, r.s.b)
	readAll := open{access: bitRead, share: shareAll, disposition: windows.FILE_OPEN}
	result := fmt.Sprintf("write %s; new file: %s; old file: %s", wrote,
		withOpen(r.docB, readAll, readPlain), withOpen(r.movedB, readAll, readPlain))
	entries, err := os.ReadDir(filepath.Dir(r.docB))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != replacedName && e.Name() != movedName {
			result += "; also " + e.Name()
		}
	}
	return result
}

// info says whose size and file ID the open h reports.
func (r replacedFile) info(h windows.Handle) string {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err.Error()
	}
	size, id := "neither's", "neither's"
	switch int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow) {
	case int64(r.oldSize):
		size = "the old file's"
	case int64(r.newSize):
		size = "the new file's"
	}
	switch fileID(info) {
	case r.oldID:
		id = "the old file's"
	case r.newID:
		id = "the new file's"
	}
	return "size " + size + ", ID " + id
}

func fileID(info windows.ByHandleFileInformation) uint64 {
	return uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
}

// openAndClose makes o on path, closes it, and returns how it went.
func openAndClose(path string, o open) string {
	return withOpen(path, o, func(windows.Handle) string { return "ok" })
}

// withOpen makes o on path and returns what f makes of it, or the status
// that refused it.
func withOpen(path string, o open, f func(h windows.Handle) string) string {
	h, st := openFile(path, o)
	if st != 0 {
		return status(st)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	return f(h)
}

// withOpenOnceFree is withOpen, but tries again for a while if the open is
// refused with a Sharing violation: Windows closes a file that was mapped
// some time after the last handle and view of it have gone.
func withOpenOnceFree(path string, o open, f func(h windows.Handle) string) string {
	deadline := time.Now().Add(10 * time.Second)
	for {
		h, st := openFile(path, o)
		if st == uint32(windows.STATUS_SHARING_VIOLATION) && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if st != 0 {
			return status(st)
		}
		defer func() { _ = windows.CloseHandle(h) }()
		return f(h)
	}
}

// readPlain reads the file open as h to its end with ReadFile, and
// describes its content.
func readPlain(h windows.Handle) string {
	var content []byte
	buf := make([]byte, 64<<10)
	for {
		var n uint32
		err := windows.ReadFile(h, buf, &n, nil)
		if err != nil && !errors.Is(err, windows.ERROR_HANDLE_EOF) {
			return "read: " + err.Error()
		}
		if n == 0 {
			return runs(content)
		}
		content = append(content, buf[:n]...)
	}
}

// readMapped maps the file open as h, and describes the content of the
// view, up to the size the open reports.
func readMapped(h windows.Handle) string {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return "size: " + err.Error()
	}
	v, err := mapFile(h, false)
	if err != nil {
		return "map: " + err.Error()
	}
	defer v.close()
	return v.runs(int(info.FileSizeLow))
}

// written is what the write cases write at the start of the new file.
var written = bytes.Repeat([]byte("w"), 1000)

// writePlain writes to the file open as h with WriteFile.
func writePlain(h windows.Handle) string {
	var n uint32
	if err := windows.WriteFile(h, written, &n, nil); err != nil {
		return "WriteFile: " + err.Error()
	}
	return "ok"
}

// writeMapped writes to the file open as h through a view, and flushes it.
func writeMapped(h windows.Handle) string { return writeView(h, true) }

// writeUnflushed writes to the file open as h through a view, and leaves
// Windows to write it back.
func writeUnflushed(h windows.Handle) string { return writeView(h, false) }

func writeView(h windows.Handle, flush bool) string {
	v, err := mapFile(h, true)
	if err != nil {
		return err.Error()
	}
	defer v.close()
	var n uintptr
	if err := windows.WriteProcessMemory(windows.CurrentProcess(), v.addr, &written[0], uintptr(len(written)), &n); err != nil {
		return "writing the view: " + err.Error()
	}
	if flush {
		if err := windows.FlushViewOfFile(v.addr, 0); err != nil {
			return "FlushViewOfFile: " + err.Error()
		}
	}
	return "ok"
}

// view is a view of a whole file.
type view struct {
	mapping windows.Handle
	addr    uintptr
}

// mapFile maps the whole of the file open as h, to read it, or to write it
// too.
func mapFile(h windows.Handle, write bool) (view, error) {
	protect, access := uint32(windows.PAGE_READONLY), uint32(windows.FILE_MAP_READ)
	if write {
		protect, access = windows.PAGE_READWRITE, windows.FILE_MAP_READ|windows.FILE_MAP_WRITE
	}
	m, err := windows.CreateFileMapping(h, nil, protect, 0, 0, nil)
	if err != nil {
		return view{}, fmt.Errorf("CreateFileMapping: %w", err)
	}
	addr, err := windows.MapViewOfFile(m, access, 0, 0, 0)
	if err != nil {
		_ = windows.CloseHandle(m)
		return view{}, fmt.Errorf("MapViewOfFile: %w", err)
	}
	return view{mapping: m, addr: addr}, nil
}

func (v view) close() {
	_ = windows.UnmapViewOfFile(v.addr)
	_ = windows.CloseHandle(v.mapping)
}

// runs describes the view's first size bytes. It reads them with
// ReadProcessMemory, which returns an error for a page that can't be read,
// where reading it directly would end the test.
func (v view) runs(size int) string {
	buf := make([]byte, size)
	var n uintptr
	err := windows.ReadProcessMemory(windows.CurrentProcess(), v.addr, &buf[0], uintptr(size), &n)
	if err != nil {
		return fmt.Sprintf("%s, then %v", runs(buf[:n]), err)
	}
	return runs(buf)
}
