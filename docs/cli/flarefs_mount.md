## flarefs mount

Mounts a Volume

### Synopsis

Mounts the Volume \<volume-id\> served at \<server-url\> on \<mountpoint\>. Without \<server-url\>, the server is the one the Volume's section in the config file names, or else the default "flarefs login" recorded.

Started by the WinFsp Launcher, \<volume-id\> is the remote name \\flarefs\\\<volume-id\> and \<mountpoint\> the drive letter, and the log goes to logs\\\<volume-id\>.log under the cache folder unless --log-file is given.

Flags the command line doesn't give come from the Volume's section in the config file, if it sets them.

A service account's key, from --service-key-file or else the FLAREFS_SERVICE_KEY environment variable, comes first, and names the Device the command uses. Without one, the command uses the sign-in "flarefs login" stored for the server, which is renewed as it expires.

```
flarefs mount [<server-url>] <volume-id> <mountpoint> [flags]
```

### Options

```
      --cache-dir string                      where to keep cached chunks and Working copies; two mounts of a Volume can't share one (default: the user cache directory, or a folder in it for a service key's Device)
      --cache-size bytes (IEC)                the most cached file content to keep on disk for each Volume, in bytes or with a Ki, Mi, Gi or Ti suffix (default 10Gi)
  -h, --help[=true|false]                     help for mount
      --ignore-device-settings[=true|false]   apply none of the telemetry settings the Volume gives this Device
      --log-file string                       append the log to this file instead of standard error, moving it to <file>.1 at 10Mi
      --log-level string                      debug, info, warn or error (default "info")
      --logs[=true|false]                     push the log over OTLP/HTTP as well, configured by the standard OTEL_EXPORTER_OTLP_* environment variables
      --metrics[=true|false]                  push metrics over OTLP/HTTP, configured by the standard OTEL_EXPORTER_OTLP_* and OTEL_METRIC_EXPORT_INTERVAL environment variables
      --metrics-addr string                   serve Prometheus metrics at this host:port, such as 127.0.0.1:9464, without authentication; a bare :port listens on every interface
      --metrics-exemplar-label string         the label exemplars carry their trace ID in, such as traceID for Grafana Cloud's Prometheus data source (default "trace_id")
      --metrics-path string                   the path --metrics-addr serves metrics at (default "/metrics")
      --reconnect-timeout duration            how long calls wait for a dropped connection to come back before failing (default 30s)
      --service-key-file string               read a service account's key from this file instead of FLAREFS_SERVICE_KEY
      --trace[=true|false]                    export traces over OTLP/HTTP, configured by the standard OTEL_EXPORTER_OTLP_* environment variables
      --trace-file string                     write traces to this file as JSON instead, or to standard output if "-"; implies --trace
      --trace-min-duration duration           drop traces of file system calls that took less than this and made no server call or transfer; 0 keeps them all (default 5ms)
      --trace-names[=true|false]              put file names in traces, logs and error messages, not only their extensions
      --unc-name string                       on Windows, serve the Volume as \\flarefs\<name> (default: the volume ID); a second mount of a Volume on one machine needs its own, and its own --cache-dir
```

### SEE ALSO

* [flarefs](flarefs.md)	 - Mounts a FlareFS Volume

This page is generated from the command's help, so don't edit it. To regenerate it, run `go test ./cmd/flarefs -run TestCommandPages -update` in `client/`.
