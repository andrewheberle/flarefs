## flarefs history

Lists and restores a file's earlier Generations

### Synopsis

Lists the earlier Generations the Volume \<volume-id\> served at \<server-url\> keeps of the file at \<path\>, newest first, each as \<id\>:\<generation\>. History follows the file's name, so it can hold Generations of files that had the name before, such as those an Office save replaced.

With --restore, makes that Generation the file's next one, so the content it replaces joins the history and the restore can be undone. With --beside as well, restores it into a new file beside the file instead, named "\<name\> (restored \<id\>-\<generation\>)\<extension\>". Either way, the file takes the Generation's created and written times, and a new file its read-only, hidden and system attributes too.

With --deleted \<path-prefix\> in place of \<path\>, lists the deleted files at or under that folder whose history is still kept, and the deleted folders, for 30 days after the delete, newest first, each by its last ID, empty files included; / lists the whole Volume. With --restore \<id\> as well, restores that deleted file's newest kept Generation to the path it had, recreating its folders, and refuses if the name is taken. The restored file gets the deleted file's history back, so its earlier Generations can then be listed and restored as above. With --beside as well, restores it into a new file beside that path instead, leaving the history with the deleted file. A deleted folder's \<id\> makes that folder again at its path, with its attributes and times, and none of what was in it: restore its files by their own IDs. Folders made again on the way to a restored file or folder get theirs back too.

With --json, prints each Generation, deleted file or folder, or restore as one JSON object a line, with times in UTC. docs/using.md lists the fields.

\<path\> and \<path-prefix\> are from the Volume's root, with / or \\ between names. A service account's key, from --service-key-file or else the FLAREFS_SERVICE_KEY environment variable, comes first, and names the Device the command uses. Without one, the command uses the sign-in "flarefs login" stored for the server, which is renewed as it expires.

```
flarefs history <server-url> <volume-id> (<path> | --deleted <path-prefix>) [flags]
```

### Options

```
      --beside[=true|false]       with --restore, restore into a new file beside the file, leaving it as it is
      --deleted string            list the deleted files and folders at or under this folder, or / for the whole Volume, instead of a file's Generations
  -h, --help[=true|false]         help for history
      --json[=true|false]         print one JSON object a line, for scripts, instead of a table or a message
      --restore string            restore this Generation, as <id>:<generation> from the listing, or <generation> for one of the file's own; with --deleted, the deleted file or folder with this <id>
      --service-key-file string   read a service account's key from this file instead of FLAREFS_SERVICE_KEY
```

### SEE ALSO

* [flarefs](flarefs.md)	 - Mounts a FlareFS Volume

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
