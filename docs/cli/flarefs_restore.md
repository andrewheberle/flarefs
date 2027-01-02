## flarefs restore

Restores files from a Backup

### Synopsis

Restores the file or folder at \<path\> from the Backup in \<folder\>, with everything under it, into a local folder with --to-folder, or into a Volume with --to-volume. \<path\> is from the Volume's root, with / or \\ between names, and / is the whole Volume. It's as it was in the newest complete snapshot unless --snapshot names another, and the command says which it used.

Each file is checked as it's restored. One that can't be restored, such as one whose chunk is missing or damaged, is skipped and named, and the rest are restored.

With --to-folder, it needs no server. The folder must exist, and nothing in it is overwritten: if anything it would write there is there already, it writes nothing.

With --to-volume, it saves the files to the Volume the Backup is of, as a mount would, uploading only the chunks the Volume lacks. --server and --volume name another Volume to restore to instead, which must exist already. It says which Volume it's restoring to before it starts. A file that's there gets the restored content as its next Generation, so flarefs history can undo it, and one with the same content is left alone. A file that's gone comes back at its path. Files the snapshot hasn't got are left alone. A file that's open elsewhere in a way that conflicts, or is read-only, is skipped. With --beside as well, it restores to a new file or folder beside the old one instead, named "\<name\> (restored \<snapshot ID\>)\<extension\>". Restoring / needs an empty Volume, or --into-existing. It restores several files at once, as many as --concurrency says. The server is the one the Backup was first taken from, unless --server gives another. A service account's key, from --service-key-file or else the FLAREFS_SERVICE_KEY environment variable, comes first, and names the Device the command uses. Without one, the command uses the sign-in "flarefs login" stored for the server, which is renewed as it expires. A service key needs --server and --volume as well, as it would otherwise be used with whichever ones the Backup's folder names.

This needs the master key, from --master-key-file or else the FLAREFS_MASTER_KEY environment variable. Use it where you work as the operator, and never on the machine that takes the daily Backup.

It changes nothing in the Backup, and can run during one. flarefs backup list shows which snapshots and files there are to restore. To get back an earlier Generation of a file from the Volume itself, see flarefs history.

Exits with 0 once everything is restored, 65 if some files were skipped, 77 if the server refused the service key, 78 if the server URL isn't one it can use, and 1 for anything else. A dry run exits as the restore would, as far as it can tell.

\<folder\> can also be s3://\<bucket\>/\<prefix\>, in an S3-compatible bucket. Its credentials come from AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY and, for temporary ones, AWS_SESSION_TOKEN. Its endpoint and region come from --s3-endpoint and --s3-region, or else AWS_ENDPOINT_URL_S3 and AWS_REGION.

```
flarefs restore <folder> <path> (--to-folder <dir> | --to-volume) [flags]
```

### Options

```
      --beside[=true|false]          with --to-volume, restore to a new file or folder beside the old one, leaving it as it is
      --concurrency int              with --to-volume, how many files to restore at once, and how many chunks to upload at once for all of them (default 8)
      --dry-run[=true|false]         list what would be restored, and the files that lack chunks, and write nothing; it doesn't read the chunks, so it can't find every damaged one
  -h, --help[=true|false]            help for restore
      --into-existing[=true|false]   with --to-volume, let / be restored into a Volume that has files in it already, such as after a restore that was interrupted
      --master-key-file string       read the master key from this file instead of FLAREFS_MASTER_KEY
      --s3-endpoint string           for a Backup in a bucket, the service's https:// address, instead of AWS_ENDPOINT_URL_S3 (default: AWS S3 in the region)
      --s3-region string             for a Backup in a bucket, its region, instead of AWS_REGION (default: us-east-1 if there's an endpoint)
      --server string                with --to-volume, the server's URL (default: the one the Backup was first taken from); needed with a service key
      --service-key-file string      with --to-volume, read a service account's key from this file instead of FLAREFS_SERVICE_KEY
      --snapshot string              restore from the snapshot with this ID (default: the newest complete one)
      --temp-dir string              for a Backup in a bucket, the folder for temporary copies of a snapshot's records, which are encrypted (default: the system's temporary folder)
      --to-folder string             restore into this folder, which must exist
      --to-volume[=true|false]       restore into a Volume: the one that was backed up, unless --server or --volume names another
      --volume string                with --to-volume, the ID of the Volume to restore to (default: the one the Backup is of); needed with a service key
```

### SEE ALSO

* [flarefs](flarefs.md)	 - Mounts a FlareFS Volume

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
