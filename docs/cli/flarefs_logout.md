## flarefs logout

Signs out of a server

### Synopsis

Revokes the sign-in "flarefs login" stored for the server at \<server-url\>, which signs out every mount of this Device that uses it, and removes it. Those mounts stay up, refusing every call, until "flarefs login" signs in again. One stored for an http:// server on another machine, which FlareFS no longer uses, is only removed. A shared token an earlier version stored with --token is only removed.

```
flarefs logout <server-url> [flags]
```

### Options

```
  -h, --help[=true|false]   help for logout
```

### SEE ALSO

* [flarefs](flarefs.md)	 - Mounts a FlareFS Volume

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
