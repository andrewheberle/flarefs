package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"regexp"
	"strings"

	"github.com/andrewheberle/flarefs/client/internal/backup"
	"github.com/spf13/pflag"
)

// The environment variables that say how to reach a Backup's bucket, which
// other S3 tools read too. The credentials have no flags, which would show in
// the process list.
const (
	s3EndpointEnv     = "AWS_ENDPOINT_URL_S3"
	s3RegionEnv       = "AWS_REGION"
	s3AccessKeyIDEnv  = "AWS_ACCESS_KEY_ID"
	s3SecretKeyEnv    = "AWS_SECRET_ACCESS_KEY" //nolint:gosec // a variable's name, not a key.
	s3SessionTokenEnv = "AWS_SESSION_TOKEN"     //nolint:gosec // a variable's name, not a token.
)

// bucketScheme starts a Backup's folder that's in a bucket.
const bucketScheme = "s3://"

// bucketHelp ends the help of each command that takes a Backup's folder.
const bucketHelp = "\n\n<folder> can also be s3://<bucket>/<prefix>, in an S3-compatible bucket. " +
	"Its credentials come from " + s3AccessKeyIDEnv + ", " + s3SecretKeyEnv + " and, for temporary ones, " + s3SessionTokenEnv + ". " +
	"Its endpoint and region come from --s3-endpoint and --s3-region, or else " + s3EndpointEnv + " and " + s3RegionEnv + "."

var (
	bucketName   = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	bucketRegion = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
)

// backupPlace is where a Backup is kept: a folder on this machine, or a
// bucket if that isn't nil.
type backupPlace struct {
	folder string
	bucket *backup.Bucket
}

// open opens the Backup for reading.
func (p backupPlace) open(ctx context.Context, log *slog.Logger) (*backup.Reader, error) {
	var r *backup.Reader
	var err error
	if p.bucket != nil {
		r, err = backup.OpenBucket(ctx, *p.bucket, log)
	} else {
		r, err = backup.Open(ctx, p.folder, log)
	}
	if err != nil {
		return nil, fmt.Errorf("opening the Backup: %w", err)
	}
	return r, nil
}

// isBucket reports whether a command's <folder> is in a bucket.
func isBucket(folder string) bool {
	return len(folder) >= len(bucketScheme) && strings.EqualFold(folder[:len(bucketScheme)], bucketScheme)
}

// bucketFlags holds the flags for a Backup in a bucket, as given.
type bucketFlags struct {
	endpoint, region, tempDir string
}

func (f *bucketFlags) addPlace(flags *pflag.FlagSet) {
	flags.StringVar(&f.endpoint, "s3-endpoint", "", "for a Backup in a bucket, the service's https:// address, instead of "+s3EndpointEnv+" (default: AWS S3 in the region)")
	flags.StringVar(&f.region, "s3-region", "", "for a Backup in a bucket, its region, instead of "+s3RegionEnv+" (default: us-east-1 if there's an endpoint)")
	flags.StringVar(&f.tempDir, "temp-dir", "", "for a Backup in a bucket, the folder for temporary copies of a snapshot's records, which are encrypted (default: the system's temporary folder)")
}

// place parses a command's <folder>, and for a bucket, reads how to reach it
// from the flags and the environment. No error quotes a credential, also not
// one that was put in an address.
func (f bucketFlags) place(folder string, env environment) (backupPlace, error) {
	if folder == "" {
		return backupPlace{}, errors.New("the folder is empty")
	}
	if !isBucket(folder) {
		if f != (bucketFlags{}) {
			return backupPlace{}, errors.New("--s3-endpoint, --s3-region and --temp-dir are only for a Backup in a bucket, as s3://<bucket>/<prefix>")
		}
		return backupPlace{folder: folder}, nil
	}
	b := &backup.Bucket{TempDir: f.tempDir}
	name, prefix, _ := strings.Cut(folder[len(bucketScheme):], "/")
	if !bucketName.MatchString(name) {
		return backupPlace{}, errors.New("the bucket's name isn't one a bucket can have: want s3://<bucket>/<prefix>, with nothing else in it")
	}
	b.Name, b.Prefix = name, strings.TrimSuffix(prefix, "/")
	if b.Prefix != "" && (!fs.ValidPath(b.Prefix) || b.Prefix == ".") {
		return backupPlace{}, errors.New("the prefix in s3://<bucket>/<prefix> must be names with one / between them, without . or .. among them")
	}

	region, endpoint := f.region, f.endpoint
	if region == "" {
		region = strings.TrimSpace(env.getenv(s3RegionEnv))
	}
	if endpoint == "" {
		endpoint = strings.TrimSpace(env.getenv(s3EndpointEnv))
	}
	switch {
	case region == "" && endpoint == "":
		return backupPlace{}, fmt.Errorf("say where the bucket is: give its region in --s3-region or %s, and its endpoint in --s3-endpoint or %s unless it's in AWS S3", s3RegionEnv, s3EndpointEnv)
	case region == "":
		region = "us-east-1" // What services without regions take.
	case !bucketRegion.MatchString(region):
		return backupPlace{}, errors.New("the bucket's region must be letters, digits and dashes")
	}
	b.Region = region
	if endpoint == "" {
		endpoint = "https://s3." + region + ".amazonaws.com"
	}
	var err error
	if b.Endpoint, err = parseBucketEndpoint(endpoint); err != nil {
		return backupPlace{}, err
	}

	for _, c := range []struct {
		to       *string
		name     string
		optional bool
	}{{&b.AccessKeyID, s3AccessKeyIDEnv, false}, {&b.SecretAccessKey, s3SecretKeyEnv, false}, {&b.SessionToken, s3SessionTokenEnv, true}} {
		*c.to = strings.TrimSpace(env.getenv(c.name))
		if *c.to == "" && !c.optional {
			return backupPlace{}, fmt.Errorf("a Backup in a bucket needs its credentials in %s and %s: %s isn't set", s3AccessKeyIDEnv, s3SecretKeyEnv, c.name)
		}
		if strings.ContainsFunc(*c.to, func(r rune) bool { return r <= ' ' || r > '~' }) {
			return backupPlace{}, fmt.Errorf("%s doesn't hold a credential", c.name)
		}
	}
	return backupPlace{bucket: b}, nil
}

// parseBucketEndpoint parses an S3-compatible service's address. Its errors
// don't quote it, as it could have a credential in it.
func parseBucketEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("the bucket's endpoint must be only https:// and a host, such as https://s3.example.com")
	}
	if !encryptedOrLocal(u) {
		return nil, errors.New("the bucket's endpoint must start with https://, as http:// would send the Backup unencrypted: only a service on this machine can use it")
	}
	u.Path = ""
	return u, nil
}
