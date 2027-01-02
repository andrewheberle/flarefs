## flarefs backup verify

Checks that a Backup is whole and can be opened

### Synopsis

Checks every finished snapshot in the Backup in \<folder\>, or the one --snapshot names. It checks that their manifests and records can be read and agree, that each has every record it needs, that every chunk they need is there and has a checksum, and that the Volume's wrapped key is there. That needs no key, and doesn't read the chunks, so it doesn't notice a damaged one.

With --read, it also reads every chunk they need, once each, and checks it against its checksum. That takes as long as reading the whole Backup.

With the master key, from --master-key-file or else the FLAREFS_MASTER_KEY environment variable, it also unwraps the Volume's key, opens every record, checks each chunk's size, and opens a sample of 100 chunks and checks their content. It has to be the newest master key, which opens every snapshot. Use it where you work as the operator, and never on the machine that takes the daily Backup.

It prints every problem on a line of its own, after the ID of the snapshot it's in. A chunk that was missing when a snapshot was taken counts, as that snapshot can't be restored whole.

It needs no server, changes nothing in the folder, and can run during a Backup.

Exits with 0 if it finds no problems, 65 if it finds any, and 1 if it can't check, such as with the wrong master key.

\<folder\> can also be s3://\<bucket\>/\<prefix\>, in an S3-compatible bucket. Its credentials come from AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY and, for temporary ones, AWS_SESSION_TOKEN. Its endpoint and region come from --s3-endpoint and --s3-region, or else AWS_ENDPOINT_URL_S3 and AWS_REGION.

```
flarefs backup verify <folder> [flags]
```

### Options

```
  -h, --help[=true|false]        help for verify
      --master-key-file string   read the master key from this file instead of FLAREFS_MASTER_KEY
      --read[=true|false]        read every chunk too, and check it against its checksum
      --s3-endpoint string       for a Backup in a bucket, the service's https:// address, instead of AWS_ENDPOINT_URL_S3 (default: AWS S3 in the region)
      --s3-region string         for a Backup in a bucket, its region, instead of AWS_REGION (default: us-east-1 if there's an endpoint)
      --snapshot string          check only the finished snapshot with this ID (default: all of them)
      --temp-dir string          for a Backup in a bucket, the folder for temporary copies of a snapshot's records, which are encrypted (default: the system's temporary folder)
```

### SEE ALSO

* [flarefs backup](flarefs_backup.md)	 - Takes Backups of a Volume, lists what they hold, checks them and prunes them

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
