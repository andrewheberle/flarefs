package main

import (
	"bytes"
	"fmt"
	"maps"
	"strings"
	"testing"
)

// Credentials that no service would take.
const (
	fakeAccessKeyID  = "FAKE-ACCESS-KEY-ID"
	fakeSecretKey    = "fake-secret-access-key"
	fakeSessionToken = "fake-session-token"
)

func bucketEnv(change map[string]string) map[string]string {
	vars := map[string]string{
		s3EndpointEnv: "https://s3.example.com", s3RegionEnv: "auto",
		s3AccessKeyIDEnv: fakeAccessKeyID, s3SecretKeyEnv: fakeSecretKey,
	}
	maps.Copy(vars, change)
	return vars
}

func TestBackupPlace(t *testing.T) {
	tests := []struct {
		name   string
		folder string
		vars   map[string]string
		flags  bucketFlags
		// want is the bucket, its endpoint and its region, or the folder.
		want    string
		wantErr string
	}{
		{name: "a folder", folder: "/backups/dev", want: "/backups/dev"},
		{name: "a folder with a bucket's flags", folder: "/backups/dev", flags: bucketFlags{region: "auto"}, wantErr: "only for a Backup in a bucket"},
		{name: "no folder", wantErr: "the folder is empty"},
		{name: "a bucket", folder: "s3://backups/flarefs/dev", vars: bucketEnv(nil), want: "s3://backups/flarefs/dev https://s3.example.com auto"},
		{name: "a whole bucket", folder: "S3://backups/", vars: bucketEnv(nil), want: "s3://backups https://s3.example.com auto"},
		{name: "flags before the environment", folder: "s3://backups/dev", vars: bucketEnv(nil), flags: bucketFlags{endpoint: "https://other.example.com/", region: "eu-1"}, want: "s3://backups/dev https://other.example.com eu-1"},
		{name: "AWS S3", folder: "s3://backups/dev", vars: bucketEnv(map[string]string{s3EndpointEnv: "", s3RegionEnv: "eu-west-1"}), want: "s3://backups/dev https://s3.eu-west-1.amazonaws.com eu-west-1"},
		{name: "no region", folder: "s3://backups/dev", vars: bucketEnv(map[string]string{s3RegionEnv: ""}), want: "s3://backups/dev https://s3.example.com us-east-1"},
		{name: "a service on this machine", folder: "s3://backups/dev", vars: bucketEnv(map[string]string{s3EndpointEnv: "http://127.0.0.1:7070"}), want: "s3://backups/dev http://127.0.0.1:7070 auto"},
		{name: "a service elsewhere without HTTPS", folder: "s3://backups/dev", vars: bucketEnv(map[string]string{s3EndpointEnv: "http://s3.example.com"}), wantErr: "must start with https://"},
		{name: "an endpoint with a path", folder: "s3://backups/dev", vars: bucketEnv(map[string]string{s3EndpointEnv: "https://s3.example.com/backups"}), wantErr: "only https:// and a host"},
		{name: "neither endpoint nor region", folder: "s3://backups/dev", vars: bucketEnv(map[string]string{s3EndpointEnv: "", s3RegionEnv: ""}), wantErr: "say where the bucket is"},
		{name: "a region that would be another host", folder: "s3://backups/dev", vars: bucketEnv(map[string]string{s3EndpointEnv: "", s3RegionEnv: "x.example.com/"}), wantErr: "region must be"},
		{name: "no bucket", folder: "s3:///dev", vars: bucketEnv(nil), wantErr: "bucket's name"},
		{name: "a prefix that goes up", folder: "s3://backups/../dev", vars: bucketEnv(nil), wantErr: "prefix"},
		{name: "an empty name in the prefix", folder: "s3://backups/a//dev", vars: bucketEnv(nil), wantErr: "prefix"},
		{name: "no access key ID", folder: "s3://backups/dev", vars: bucketEnv(map[string]string{s3AccessKeyIDEnv: ""}), wantErr: s3AccessKeyIDEnv + " isn't set"},
		{name: "no secret", folder: "s3://backups/dev", vars: bucketEnv(map[string]string{s3SecretKeyEnv: " "}), wantErr: s3SecretKeyEnv + " isn't set"},
		{name: "a secret that isn't one", folder: "s3://backups/dev", vars: bucketEnv(map[string]string{s3SecretKeyEnv: fakeSecretKey + "\nx"}), wantErr: "doesn't hold a credential"},
		{name: "credentials in the bucket's address", folder: "s3://" + fakeAccessKeyID + ":" + fakeSecretKey + "@backups/dev", vars: bucketEnv(nil), wantErr: "bucket's name"},
		{name: "credentials in the endpoint", folder: "s3://backups/dev", vars: bucketEnv(map[string]string{s3EndpointEnv: "https://" + fakeAccessKeyID + ":" + fakeSecretKey + "@s3.example.com"}), wantErr: "only https:// and a host"},
		{name: "credentials in an endpoint that can't be parsed", folder: "s3://backups/dev", vars: bucketEnv(map[string]string{s3EndpointEnv: "https://" + fakeSecretKey + "@s3.example.com:port"}), wantErr: "only https:// and a host"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			place, err := tt.flags.place(tt.folder, keyEnv(tt.vars, nil, &bytes.Buffer{}))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				wantNoCredentials(t, err.Error())
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := place.folder
			if b := place.bucket; b != nil {
				got = fmt.Sprintf("%v %v %s", b, b.Endpoint, b.Region)
				if b.AccessKeyID != fakeAccessKeyID || b.SecretAccessKey != fakeSecretKey {
					t.Error("it has other credentials than the environment")
				}
				wantNoCredentials(t, fmt.Sprintf("%v %+v %#v %v", b, *b, *b, struct{ B any }{*b}))
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func wantNoCredentials(t *testing.T, text string) {
	t.Helper()
	for _, secret := range []string{fakeAccessKeyID, fakeSecretKey, fakeSessionToken} {
		if strings.Contains(text, secret) {
			t.Errorf("it shows a credential: %s", text)
		}
	}
}

// TestCommandsTakeABucket checks that each command that takes a Backup's
// folder reads a bucket's settings, and that a prune refuses one.
func TestCommandsTakeABucket(t *testing.T) {
	const place = "s3://backups/dev"
	env := keyEnv(bucketEnv(map[string]string{serviceKeyEnv: testKey, s3SessionTokenEnv: fakeSessionToken}), nil, &bytes.Buffer{})
	run, err := newBackupConfig([]string{"https://flarefs.example.com", "dev", place}, backupFlags{concurrency: 8, bucketFlags: bucketFlags{tempDir: "/scratch"}}, env)
	if err != nil || run.Bucket == nil || run.Bucket.String() != place || run.Bucket.SessionToken != fakeSessionToken || run.Bucket.TempDir != "/scratch" {
		t.Errorf("run: %v, %v", run.Bucket, err)
	}
	list, err := newBackupListConfig([]string{place}, backupListFlags{}, env)
	if err != nil || list.place.bucket == nil {
		t.Errorf("list: %v, %v", list.place, err)
	}
	verify, err := newBackupVerifyConfig([]string{place}, backupVerifyFlags{}, env)
	if err != nil || verify.place.bucket == nil {
		t.Errorf("verify: %v, %v", verify.place, err)
	}
	repair, err := newRepairConfig([]string{place}, repairFlags{}, env)
	if err != nil || repair.place.bucket == nil {
		t.Errorf("repair: %v, %v", repair.place, err)
	}
	if _, err := newPruneConfig([]string{place}, backupPruneFlags{daily: 1}, env); err == nil || !strings.Contains(err.Error(), "can't be pruned yet") {
		t.Errorf("prune: %v, want it refused", err)
	}
}
