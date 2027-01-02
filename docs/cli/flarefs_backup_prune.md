## flarefs backup prune

Deletes a Backup's old snapshots, and the chunks only they needed

### Synopsis

Deletes old snapshots from the Backup in \<folder\>, and then every chunk that none of the others needs. It keeps one snapshot for each of the last --keep-daily days, and one for each of the last --keep-monthly months, counting today and this month. Days and months are in UTC. For each, that's the newest complete one, or the newest incomplete one if none is complete.

It always keeps the newest complete snapshot, whatever its age, and one that isn't finished. If a manifest, or the records of a snapshot it keeps, can't be read, it deletes nothing.

It prints what it does with each snapshot before it deletes anything. --dry-run prints that and how much it would free, and deletes nothing.

A file that can't be deleted, such as one that's locked, is left, and so are the chunks of a snapshot that can't be. The next prune tries again.

It needs no key and no server. It can't run during a Backup, as both use the folder's lock, but a dry run can.

Exits with 0 if it deleted all it meant to, 65 if some files couldn't be deleted, and 1 for anything else.

```
flarefs backup prune <folder> [flags]
```

### Options

```
      --dry-run[=true|false]   print what would be deleted, and delete nothing
  -h, --help[=true|false]      help for prune
      --keep-daily int         for how many days to keep one snapshot a day (default 30)
      --keep-monthly int       for how many months to keep one snapshot a month (default 12)
```

### SEE ALSO

* [flarefs backup](flarefs_backup.md)	 - Takes Backups of a Volume, lists what they hold, checks them and prunes them

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
