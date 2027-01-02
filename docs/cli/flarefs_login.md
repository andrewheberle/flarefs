## flarefs login

Signs in to a server

### Synopsis

Signs in to the server at \<server-url\> in a browser, through the identity provider it names, and stores the sign-in for this user, for every mount of a Volume there to use and renew: in Credential Manager on Windows, and in a file of mode 600 in the config folder elsewhere. It replaces anything stored for that server. The sign-in is for this user on this machine, and every mount uses it, whatever its cache folder.

With no browser, or with --no-browser, it prints the address to open in a browser elsewhere, and reads back the address the browser ends on.

The server becomes the default for mounts that name none, unless --no-default is given.

```
flarefs login <server-url> [flags]
```

### Options

```
  -h, --help[=true|false]         help for login
      --no-browser[=true|false]   print the address to sign in at, rather than open a browser, and read back the address the browser ends on
      --no-default[=true|false]   don't make this server the default for mounts that name none
```

### SEE ALSO

* [flarefs](flarefs.md)	 - Mounts a FlareFS Volume

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
