package main

import (
	"log/slog"

	"github.com/andrewheberle/flarefs/client/internal/logattr"
)

// warnOpenKeyFile warns log if every account on the machine can read file,
// which holds what, such as "service key", and says how to fix it. It never
// refuses the file, as some setups can't change who can read it, such as a
// container's secrets. With file "", as when the key came from the
// environment, it does nothing.
func warnOpenKeyFile(log *slog.Logger, what, file string) {
	if file == "" {
		return
	}
	open, err := everyoneCanRead(file)
	if err != nil {
		log.Debug("can't tell who can read the file that holds the "+what, logattr.Local("file", file), logattr.Local("err", err))
		return
	}
	if open {
		log.Warn("every account on this machine can read the file that holds the "+what+": take that access away, and make sure the account that uses the file keeps its own",
			logattr.Local("file", file), slog.String("fix", keyFileFix))
	}
}

// warnOpenFile is warnOpenKeyFile for the file a service key was read from,
// if one was.
func (c credentials) warnOpenFile(log *slog.Logger) {
	if c.service != nil {
		warnOpenKeyFile(log, "service key", c.service.file)
	}
}
