## flarefs backup

Takes Backups of a Volume, lists what they hold, checks them and prunes them

### Synopsis

Takes Backups of a Volume, which are encrypted copies kept outside Cloudflare, lists what they hold, checks that they're whole, and deletes old ones. To restore from one, see flarefs restore.

```
flarefs backup [command] [flags]
```

### Options

```
  -h, --help[=true|false]   help for backup
```

### SEE ALSO

* [flarefs](flarefs.md)	 - Mounts a FlareFS Volume
* [flarefs backup list](flarefs_backup_list.md)	 - Lists a Backup's snapshots, or the files in one
* [flarefs backup prune](flarefs_backup_prune.md)	 - Deletes a Backup's old snapshots, and the chunks only they needed
* [flarefs backup run](flarefs_backup_run.md)	 - Takes a Backup into a folder or a bucket
* [flarefs backup verify](flarefs_backup_verify.md)	 - Checks that a Backup is whole and can be opened

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
