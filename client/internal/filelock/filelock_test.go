package filelock

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// holdEnv names the file TestMain locks and holds, in the process
// TestTryLockReleasedByKill kills.
const holdEnv = "FLAREFS_TEST_HOLD_LOCK"

func TestMain(m *testing.M) {
	if path := os.Getenv(holdEnv); path != "" {
		hold(path)
	}
	os.Exit(m.Run())
}

// hold locks the file at path, says so, and waits to be killed, or for its
// standard input to close if the test ends first.
func hold(path string) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err == nil {
		err = TryLock(f)
	}
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Println("locked")
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = f.Close()
	os.Exit(0)
}

func open(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestTryLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	first, second := open(t, path), open(t, path)
	if err := TryLock(first); err != nil {
		t.Fatalf("the first lock: %v", err)
	}
	if err := TryLock(second); !errors.Is(err, ErrLocked) {
		t.Fatalf("a second lock = %v, want ErrLocked", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := TryLock(second); err != nil {
		t.Errorf("a lock once the first is closed: %v", err)
	}
}

// TestTryLockReleasedByKill checks that a process that's killed leaves no
// lock behind.
func TestTryLockReleasedByKill(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	cmd := exec.Command(os.Args[0]) //nolint:gosec // the test's own binary.
	cmd.Env = append(os.Environ(), holdEnv+"="+path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close() }()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	said, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || said != "locked\n" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("the other process said %q, %v; want it to hold the lock", said, err)
	}

	f := open(t, path)
	if err := TryLock(f); !errors.Is(err, ErrLocked) {
		t.Errorf("a lock while the other process holds it = %v, want ErrLocked", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	// Windows can take a moment to release a killed process's locks.
	deadline := time.Now().Add(10 * time.Second)
	for err = TryLock(f); errors.Is(err, ErrLocked) && time.Now().Before(deadline); err = TryLock(f) {
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Errorf("a lock once the other process was killed: %v", err)
	}
}

// TestTryLockFails checks that a lock that can't be tried isn't reported as
// one another process holds.
func TestTryLockFails(t *testing.T) {
	f := open(t, filepath.Join(t.TempDir(), "lock"))
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := TryLock(f); err == nil || errors.Is(err, ErrLocked) {
		t.Errorf("locking a closed file = %v, want an error other than ErrLocked", err)
	}
}
