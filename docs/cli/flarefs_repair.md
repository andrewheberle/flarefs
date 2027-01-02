## flarefs repair

Puts a Volume's lost chunks back from a Backup

### Synopsis

Puts back the chunks that the Volume has lost, from the Backup of it in \<folder\>. A chunk is lost when its object in R2 is missing or damaged, and every file that uses it can't be read until it's back. The server logs when it finds one.

The Volume is always the one the Backup was taken from, and the command says which before it starts. No other can be repaired from it, as each Volume's chunks are encrypted with a key of its own: to put files into another Volume, see flarefs restore.

It changes only lost chunks: no file, name or history changes, and no healthy chunk is written over. Each chunk is checked against the Backup's checksum before it's sent, and by the server before it's stored.

Needs the server's admin token, from --admin-token-file or else the FLAREFS_ADMIN_TOKEN environment variable. --server has to say where to send it, as the address in the Backup's folder could have been changed. It needs no master key.

It writes nothing to the folder, and can run during a Backup. If it's interrupted, run it again.

It prints how many chunks were lost, and how many it repaired. Of the rest, some may be no longer lost, such as those a client that had them healed meanwhile. Some the Backup may lack, or have only damaged. And the bucket lock keeps a damaged object for 7 days after it was written, so one it still keeps can be repaired by a later run.

Exits with 0 if no chunk it found is still lost, 65 if some are, 77 if the server refused the admin token, 78 if the server URL isn't one it can use, and 1 for anything else. A dry run repairs nothing: its status is 0 if every chunk it found looks repairable, and 65 if the Backup can't repair some. It can't tell which chunks the bucket lock keeps, or the server would refuse.

\<folder\> can also be s3://\<bucket\>/\<prefix\>, in an S3-compatible bucket. Its credentials come from AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY and, for temporary ones, AWS_SESSION_TOKEN. Its endpoint and region come from --s3-endpoint and --s3-region, or else AWS_ENDPOINT_URL_S3 and AWS_REGION.

```
flarefs repair <folder> --server <server-url> [flags]
```

### Options

```
      --admin-token-file string   read the admin token from this file instead of FLAREFS_ADMIN_TOKEN
      --dry-run[=true|false]      check which lost chunks the Backup can repair, and send nothing
  -h, --help[=true|false]         help for repair
      --s3-endpoint string        for a Backup in a bucket, the service's https:// address, instead of AWS_ENDPOINT_URL_S3 (default: AWS S3 in the region)
      --s3-region string          for a Backup in a bucket, its region, instead of AWS_REGION (default: us-east-1 if there's an endpoint)
      --server string             the server's URL, which the admin token is sent to (required)
      --temp-dir string           for a Backup in a bucket, the folder for temporary copies of a snapshot's records, which are encrypted (default: the system's temporary folder)
```

### SEE ALSO

* [flarefs](flarefs.md)	 - Mounts a FlareFS Volume

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
