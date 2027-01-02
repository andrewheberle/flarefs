## flarefs holders

Lists who has a file open

### Synopsis

Lists who has the file at \<path\> open on the Volume \<volume-id\> served at \<server-url\>, to find who to ask when a program says the file is in use. Each line is one open of the file: who has it open, on which machine, and whether for reading, writing or deleting. One open for reading and writing shows as writing.

An open that only reads the file, and lets others read, write and delete it, isn't listed: it can't stop anyone else using the file. A machine that lost its connection is listed until the server gives up its open files, 90 seconds later.

\<path\> is from the Volume's root, with / or \\ between names. A service account's key, from --service-key-file or else the FLAREFS_SERVICE_KEY environment variable, comes first, and names the Device the command uses. Without one, the command uses the sign-in "flarefs login" stored for the server, which is renewed as it expires.

```
flarefs holders <server-url> <volume-id> <path> [flags]
```

### Options

```
  -h, --help[=true|false]         help for holders
      --service-key-file string   read a service account's key from this file instead of FLAREFS_SERVICE_KEY
```

### SEE ALSO

* [flarefs](flarefs.md)	 - Mounts a FlareFS Volume

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
