## flarefs

Mounts a FlareFS Volume

```
flarefs [command] [flags]
```

### Options

```
  -h, --help[=true|false]   help for flarefs
```

### SEE ALSO

* [flarefs backup](flarefs_backup.md)	 - Takes Backups of a Volume, lists what they hold, checks them and prunes them
* [flarefs history](flarefs_history.md)	 - Lists and restores a file's earlier Generations
* [flarefs holders](flarefs_holders.md)	 - Lists who has a file open
* [flarefs login](flarefs_login.md)	 - Signs in to a server
* [flarefs logout](flarefs_logout.md)	 - Signs out of a server
* [flarefs mount](flarefs_mount.md)	 - Mounts a Volume
* [flarefs repair](flarefs_repair.md)	 - Puts a Volume's lost chunks back from a Backup
* [flarefs restore](flarefs_restore.md)	 - Restores files from a Backup
* [flarefs version](flarefs_version.md)	 - Prints the version

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
