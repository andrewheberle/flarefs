//go:build integration && linux

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// The credentials of the test's own versitygw. Nothing else takes them.
const (
	bucketKeyID  = "FAKEKEYID0000000TEST"
	bucketSecret = "fake-secret-for-the-local-versitygw"
	bucketName   = "flarefs-backups"
)

// TestBackupToBucket backs a Volume up to a bucket of versitygw, an
// S3-compatible server that runs on this machine, changes the Volume and backs
// it up again, and lists, verifies, restores and repairs from it. Then it does
// so with a folder's Backup that was copied there. It runs the versitygw that
// FLAREFS_VERSITYGW names.
func TestBackupToBucket(t *testing.T) {
	versitygw := os.Getenv("FLAREFS_VERSITYGW")
	if versitygw == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("FLAREFS_VERSITYGW is unset")
		}
		t.Skip("FLAREFS_VERSITYGW doesn't name a versitygw")
	}
	key := issueKey(t, backupAccount, "backup")
	m := startMountOf(t, bucketVolume, "")
	files, seen := map[string][]byte{}, map[string]bool{}
	for _, kind := range []struct {
		name string
		// locked is whether each object is locked for a day, and versions
		// whether the bucket keeps what's replaced or deleted.
		locked, versions bool
	}{
		{name: "plain"},
		{name: "locked", locked: true}, // As R2, which refuses.
		{name: "locked-versions", locked: true, versions: true}, // As S3 and B2, which hide.
	} {
		t.Run(kind.name, func(t *testing.T) {
			objects, client := startBucket(t, versitygw, kind.locked, kind.versions)
			b := &bucketBackup{t: t, m: m, key: key, dir: "s3://" + bucketName + "/office/dev", temp: t.TempDir(), files: files, seen: seen}
			b.eachCommand(kind.name, filepath.Join(objects, "office", "dev"))

			// A Backup of a folder, copied by another tool, whose wrapped key was
			// damaged before that.
			folder := t.TempDir()
			b.flarefs(0, "backup", "run", "http://"+env.proxy.addr(), bucketVolume, folder)
			damageKey(t, folder)
			copyToBucket(t, client, folder, "copied")
			copied := newestSnapshot(t, folder)
			b.dir = "s3://" + bucketName + "/copied"
			b.write(kind.name+"-after-the-copy.bin", randomBytes(1<<20))
			b.run()
			if got := newestSnapshot(t, filepath.Join(objects, "copied")); got.Full || !got.Complete || got.ID == copied.ID || got.Chunks.Added != got.Chunks.Count-copied.Chunks.Count {
				t.Errorf("the snapshot after the copy's %+v is %+v, want only the new chunks added", copied, got)
			}
			b.see(backedUpChunks(t, filepath.Join(objects, "copied")))
			b.run()
			keys, err := filepath.Glob(filepath.Join(objects, "copied", "keys", "*"))
			want := 1
			if kind.locked && !kind.versions {
				want = 2 // The damaged one, and the server's.
			}
			if err != nil || len(keys) != want {
				t.Errorf("after two runs the wrapped keys are %q, %v, want %d", keys, err, want)
			}
			b.verify(3)
			b.restore()

			if left, err := os.ReadDir(b.temp); err != nil || len(left) != 0 {
				t.Errorf("the temporary folder has %v, %v", left, err)
			}
		})
	}
}

// bucketBackup runs flarefs with the Backup at dir, in a bucket.
type bucketBackup struct {
	t         *testing.T
	m         *mount
	key       string
	dir, temp string
	// files is what the Volume holds, and seen the chunks of the Backups in
	// the test's buckets so far.
	files map[string][]byte
	seen  map[string]bool
}

// eachCommand backs the Volume up twice to a bucket that has nothing yet, and
// has each command read the Backup, whose objects are in the folder stored.
func (b *bucketBackup) eachCommand(name, stored string) {
	b.t.Helper()
	first, second := name+"-first-secret-name.bin", name+"-second.bin"
	b.write(first, randomBytes(3<<20))
	b.run()
	one, before := newestSnapshot(b.t, stored), backedUpChunks(b.t, stored)
	if !one.Full || !one.Complete || one.Chunks.Added != len(before) || one.Chunks.Count != len(before) {
		b.t.Errorf("the first snapshot is %+v, with %d chunks in the bucket", one, len(before))
	}

	b.write(second, randomBytes(2<<20))
	b.run()
	two, after := newestSnapshot(b.t, stored), backedUpChunks(b.t, stored)
	if two.ID == one.ID || two.Full || !two.Complete || two.Chunks.Added == 0 || two.Chunks.Added != len(after)-len(before) {
		b.t.Errorf("the second snapshot is %+v, with %d chunks in the bucket and %d before", two, len(after), len(before))
	}
	for chunk, at := range before {
		if !after[chunk].Equal(at) {
			b.t.Errorf("the chunk %s was written again", chunk)
		}
	}

	if out := b.flarefs(0, "backup", "list", b.dir); !strings.Contains(out, one.ID) || !strings.Contains(out, two.ID) {
		b.t.Errorf("the snapshots are\n%s", out)
	}
	list := []string{"backup", "list", b.dir, "/", "--master-key-file", masterKeyFile(env.tmp, ""), "--temp-dir", b.temp, "--snapshot", one.ID}
	if out := b.flarefs(0, list...); !strings.Contains(out, first) || strings.Contains(out, second) {
		b.t.Errorf("the first snapshot holds\n%s", out)
	}
	b.verify(2)
	b.restore()

	// A chunk that no Backup had before the first file was written is that
	// file's.
	chunks := slices.Sorted(maps.Keys(before))
	i := slices.IndexFunc(chunks, func(chunk string) bool { return !b.seen[chunk] })
	if i < 0 {
		b.t.Fatal("the first snapshot has no new chunk")
	}
	repairFromBackup(b.t, b.m, bucketVolume, b.dir, first, b.files[first], chunks[i])
	b.see(after)
}

func (b *bucketBackup) see(chunks map[string]time.Time) {
	for chunk := range chunks {
		b.seen[chunk] = true
	}
}

func (b *bucketBackup) write(name string, content []byte) {
	b.t.Helper()
	if err := writeFile(b.m.path(name), content); err != nil {
		b.t.Fatal(err)
	}
	b.files[name] = content
}

// run takes a Backup.
func (b *bucketBackup) run() {
	b.t.Helper()
	b.flarefs(0, "backup", "run", "http://"+env.proxy.addr(), bucketVolume, b.dir, "--temp-dir", b.temp)
}

func (b *bucketBackup) verify(snapshots int) {
	b.t.Helper()
	whole := []string{"--read", "--master-key-file", masterKeyFile(env.tmp, ""), "--temp-dir", b.temp}
	for _, args := range [][]string{nil, whole} {
		out := b.flarefs(0, append([]string{"backup", "verify", b.dir}, args...)...)
		if !strings.Contains(out, "snapshots "+strconv.Itoa(snapshots)+",") || !strings.Contains(out, "problems 0;") {
			b.t.Errorf("flarefs backup verify %q printed\n%s", args, out)
		}
	}
}

// restore restores everything in the newest snapshot, which has all the
// Volume's files.
func (b *bucketBackup) restore() {
	b.t.Helper()
	to := b.t.TempDir()
	b.flarefs(0, "restore", b.dir, "/", "--to-folder", to, "--master-key-file", masterKeyFile(env.tmp, ""), "--temp-dir", b.temp)
	for name, content := range b.files {
		if !contentIs(filepath.Join(to, name), content) {
			b.t.Errorf("the restored %s doesn't have its content", name)
		}
	}
}

// flarefs runs a command, and returns what it printed, which must have none
// of the credentials.
func (b *bucketBackup) flarefs(want int, args ...string) string {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(b.t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, env.bin, args...)
	cmd.Env = append(os.Environ(), "FLAREFS_SERVICE_KEY="+b.key)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
		b.t.Fatalf("flarefs %q: %v, want status %d:\n%s", args, err, want, out)
	}
	for _, secret := range []string{b.key, bucketKeyID, bucketSecret} {
		if bytes.Contains(out, []byte(secret)) {
			b.t.Errorf("flarefs %s printed a credential", args[0])
		}
	}
	return string(out)
}

// startBucket starts a versitygw with an empty bucket, and has flarefs use it.
// It returns the folder that has the bucket's objects as files, and a client.
func startBucket(t *testing.T, versitygw string, locked, versions bool) (string, *minio.Client) {
	t.Helper()
	port, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	root, addr := t.TempDir(), "127.0.0.1:"+strconv.Itoa(port)
	args := []string{"--port", addr, "--quiet", "posix"}
	if versions {
		args = append(args, "--versioning-dir", t.TempDir())
	}
	var log bytes.Buffer
	cmd := exec.Command(versitygw, append(args, root)...)
	cmd.Env = append(os.Environ(), "ROOT_ACCESS_KEY="+bucketKeyID, "ROOT_SECRET_KEY="+bucketSecret)
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("versitygw's log:\n%s", log.String())
		}
	})
	client, err := minio.New(addr, &minio.Options{Creds: credentials.NewStaticV4(bucketKeyID, bucketSecret, ""), Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "versitygw answers", func() bool {
		resp, err := http.Get("http://" + addr)
		if err != nil {
			return false
		}
		return resp.Body.Close() == nil
	})
	if err := client.MakeBucket(t.Context(), bucketName, minio.MakeBucketOptions{ObjectLocking: locked}); err != nil {
		t.Fatal(err)
	}
	if locked {
		mode, days, unit := minio.Compliance, uint(1), minio.Days
		if err := client.SetObjectLockConfig(t.Context(), bucketName, &mode, &days, &unit); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("AWS_ENDPOINT_URL_S3", "http://"+addr)
	t.Setenv("AWS_REGION", "us-east-1")
	t.Setenv("AWS_ACCESS_KEY_ID", bucketKeyID)
	t.Setenv("AWS_SECRET_ACCESS_KEY", bucketSecret)
	t.Setenv("AWS_SESSION_TOKEN", "")
	return filepath.Join(root, bucketName), client
}

// damageKey changes the wrapped key in a Backup's folder, but not its length.
func damageKey(t *testing.T, folder string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(folder, "keys", "*"))
	if err != nil || len(files) != 1 {
		t.Fatalf("the wrapped keys are %q, %v", files, err)
	}
	var key map[string]any
	b, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &key); err != nil {
		t.Fatal(err)
	}
	wrapped, _ := key["wrapped"].(string)
	first := "A"
	if strings.HasPrefix(wrapped, first) {
		first = "B"
	}
	key["wrapped"] = first + wrapped[1:]
	if b, err = json.Marshal(key); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files[0], b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// copyToBucket copies the files in folder to the bucket, under prefix.
func copyToBucket(t *testing.T, client *minio.Client, folder, prefix string) {
	t.Helper()
	if err := filepath.WalkDir(folder, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(folder, file)
		if err != nil {
			return err
		}
		_, err = client.FPutObject(t.Context(), bucketName, path.Join(prefix, name), file, minio.PutObjectOptions{SendContentMd5: true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
