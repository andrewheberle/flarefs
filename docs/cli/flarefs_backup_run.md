## flarefs backup run

Takes a Backup into a folder or a bucket

### Synopsis

Takes a Backup of the Volume \<volume-id\> served at \<server-url\> into \<folder\>, which must exist, and holds the Backups of one Volume. Each run adds a snapshot, and copies only the chunks the folder lacks. A run that was interrupted is finished by the next.

Everything is copied as Cloudflare stores it, encrypted: restoring it needs the master key, which this command never sees.

Needs a service account's key with the backup scope, from --service-key-file or else the FLAREFS_SERVICE_KEY environment variable.

Exits with 0 once the snapshot is complete, 65 if some of its chunks couldn't be had, which the next run tries again, 77 if the server refused the key, 78 if the server URL isn't one it can use, and 1 for anything else.

\<folder\> can also be s3://\<bucket\>/\<prefix\>, in an S3-compatible bucket. Its credentials come from AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY and, for temporary ones, AWS_SESSION_TOKEN. Its endpoint and region come from --s3-endpoint and --s3-region, or else AWS_ENDPOINT_URL_S3 and AWS_REGION.

A bucket has no lock that goes when a run dies, so after one was killed, the next can start 30 minutes later. A run into a bucket keeps temporary copies of a snapshot's records in --temp-dir, about 2 GB for 1 TiB of files.

```
flarefs backup run <server-url> <volume-id> <folder> [flags]
```

### Options

```
      --concurrency int           how many chunks to download at once (default 8)
      --full[=true|false]         read all of the Volume's metadata again, rather than what changed since the last snapshot; chunks the folder has aren't downloaded again
  -h, --help[=true|false]         help for run
      --limit-rate bytes (IEC)    the most to download a second, such as 5Mi (default: no limit)
      --s3-endpoint string        for a Backup in a bucket, the service's https:// address, instead of AWS_ENDPOINT_URL_S3 (default: AWS S3 in the region)
      --s3-region string          for a Backup in a bucket, its region, instead of AWS_REGION (default: us-east-1 if there's an endpoint)
      --service-key-file string   read the service account's key from this file instead of FLAREFS_SERVICE_KEY
      --temp-dir string           for a Backup in a bucket, the folder for temporary copies of a snapshot's records, which are encrypted (default: the system's temporary folder)
```

### SEE ALSO

* [flarefs backup](flarefs_backup.md)	 - Takes Backups of a Volume, lists what they hold, checks them and prunes them

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
