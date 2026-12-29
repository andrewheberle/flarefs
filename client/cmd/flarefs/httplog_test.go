package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// commandEnv has TestCommandsShortenStrayAnswers run the command it holds, one
// argument to a line, in a process of its own.
const commandEnv = "FLAREFS_TEST_COMMAND"

// TestCommandsShortenStrayAnswers runs each command that opens a Backup in a
// bucket, with a service that sends more than its answers, and checks that the
// line net/http logs of it leaves out what arrived.
func TestCommandsShortenStrayAnswers(t *testing.T) {
	if command := os.Getenv(commandEnv); command != "" {
		os.Args = append([]string{"flarefs"}, strings.Split(command, "\n")...)
		main()
		return
	}
	const stray = "what-arrived-after-the-answer"
	addr := strayServer(t, stray)
	const place = "s3://backups/dev"
	for name, args := range map[string][]string{
		"backup run":    {"backup", "run", "http://127.0.0.1:1", "dev", place},
		"backup list":   {"backup", "list", place},
		"backup verify": {"backup", "verify", place},
		"restore":       {"restore", place, "/", "--to-folder", t.TempDir()},
		"repair":        {"repair", place, "--server", "http://127.0.0.1:1"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCommandsShortenStrayAnswers$") //nolint:gosec // it's this test.
			cmd.Env = append(os.Environ(),
				commandEnv+"="+strings.Join(args, "\n"),
				s3EndpointEnv+"=http://"+addr, s3RegionEnv+"=auto", s3AccessKeyIDEnv+"="+fakeAccessKeyID, s3SecretKeyEnv+"="+fakeSecretKey,
				serviceKeyEnv+"="+testKey, adminTokenEnv+"=made-up-admin-token",
				masterKeyEnv+"="+base64.StdEncoding.EncodeToString(make([]byte, 32)))
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || !bytes.Contains(out, []byte("403 Forbidden")) {
				t.Fatalf("%v, want it to end with the bucket's refusal:\n%s", err, out)
			}
			if !bytes.Contains(out, []byte(strayAnswer+"\n")) || bytes.Contains(out, []byte(stray)) {
				t.Errorf("it printed\n%s", out)
			}
		})
	}
}

// strayServer returns the address of a server whose answers have stray after
// their end. On each connection it says to try again, and once a few have been
// made, it refuses.
func strayServer(t *testing.T, stray string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for n := 0; ; n++ {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			// Each connection takes one request, as what's stray ends it. The
			// commands run one at a time, and make 4 each.
			status := "503 Service Unavailable"
			if n%4 == 3 {
				status = "403 Forbidden"
			}
			go func() {
				defer func() { _ = conn.Close() }()
				requests := bufio.NewReader(conn)
				if _, err := http.ReadRequest(requests); err != nil {
					return
				}
				_, _ = io.WriteString(conn, "HTTP/1.1 "+status+"\r\nContent-Length: 2\r\n\r\nno"+stray)
				_, _ = io.Copy(io.Discard, requests) // Until the client closes it.
			}()
		}
	}()
	return listener.Addr().String()
}

// TestHTTPLogKeepsOtherLines checks that what else the standard logger is given
// is passed on.
func TestHTTPLogKeepsOtherLines(t *testing.T) {
	var out bytes.Buffer
	logger := log.New(httpLog{&out}, "flarefs: ", 0)
	logger.Print("one\ntwo")
	logger.Print(strayAnswer + ` starting with "three"; err=<nil>`)
	logger.Print("four")
	if want := "flarefs: one\ntwo\nflarefs: " + strayAnswer + "\nflarefs: four\n"; out.String() != want {
		t.Errorf("it wrote %q, want %q", out.String(), want)
	}
}
