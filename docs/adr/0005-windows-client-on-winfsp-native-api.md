# The Windows client uses WinFsp's native API through go-winfsp

Office shows "locked for editing" only when the filesystem sees each open's **Share mode** and returns exactly `STATUS_SHARING_VIOLATION`. So the Windows client is written in Go on WinFsp's native API, through `github.com/winfsp/go-winfsp` without cgo, and reads the **Share mode** from the raw create request, because it isn't among the callback's arguments. Spike S3 showed this works with Word, Excel and PowerPoint across machines.

## Considered Options

- **`cgofuse`** (WinFsp's FUSE layer, and the original code's choice): it can't return `STATUS_SHARING_VIOLATION`, and only reports a closed handle at Close, not at Cleanup.
- **A C#/.NET client on WinFsp's .NET binding:** the fallback if the Go binding failed. It still has to read the raw request, and adds a second language and codebase.
- **Rust** (the `winfsp` crates): good bindings, but only worth it to learn Rust.
- **Dokany:** no advantage; older versions didn't pass share flags to the filesystem, and its only Go binding is archived.
- **A local SMB server over loopback:** Office would speak SMB natively, but a non-standard port needs Windows 11 24H2, SMB signing is required, and there's no mature Go SMB server.
- **ProjFS or the Cloud Files API:** Share modes would only be enforced on the local machine.

## Consequences

- The client reads the request through WinFsp's exported `FspFileSystemGetOperationContext`, at fixed offsets on x64 (`DesiredAccess` at byte 48, `ShareAccess` at 56). That's WinFsp's internal layout, so a WinFsp upgrade must be checked against it, until an upstream `go-winfsp` helper for the request context replaces it.
- Linux gets its own adapter (`go-fuse`); there's no shared FUSE layer.
