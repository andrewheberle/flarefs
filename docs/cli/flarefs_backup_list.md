## flarefs backup list

Lists a Backup's snapshots, or the files in one

### Synopsis

Lists the snapshots in the Backup in \<folder\>, newest first. That needs no key.

With \<path\>, lists the file or folder there in one snapshot, and everything under it, with sizes in bytes and the times written. \<path\> is from the Volume's root, with / or \\ between names, and / is the whole Volume. It's the newest complete snapshot unless --snapshot names another, and the command says which it used.

The names are encrypted, so \<path\> needs the master key, from --master-key-file or else the FLAREFS_MASTER_KEY environment variable. Use it where you work as the operator, and never on the machine that takes the daily Backup.

It needs no server, changes nothing in the folder, and can run during a Backup.

\<folder\> can also be s3://\<bucket\>/\<prefix\>, in an S3-compatible bucket. Its credentials come from AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY and, for temporary ones, AWS_SESSION_TOKEN. Its endpoint and region come from --s3-endpoint and --s3-region, or else AWS_ENDPOINT_URL_S3 and AWS_REGION.

```
flarefs backup list <folder> [<path>] [flags]
```

### Options

```
  -h, --help[=true|false]        help for list
      --master-key-file string   read the master key from this file instead of FLAREFS_MASTER_KEY
      --s3-endpoint string       for a Backup in a bucket, the service's https:// address, instead of AWS_ENDPOINT_URL_S3 (default: AWS S3 in the region)
      --s3-region string         for a Backup in a bucket, its region, instead of AWS_REGION (default: us-east-1 if there's an endpoint)
      --snapshot string          list the files of the snapshot with this ID (default: the newest complete one)
      --temp-dir string          for a Backup in a bucket, the folder for temporary copies of a snapshot's records, which are encrypted (default: the system's temporary folder)
```

### SEE ALSO

* [flarefs backup](flarefs_backup.md)	 - Takes Backups of a Volume, lists what they hold, checks them and prunes them

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
