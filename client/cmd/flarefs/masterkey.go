package main

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/andrewheberle/flarefs/client/internal/backup"
)

// masterKeyEnv names the environment variable that holds a master key (ADR
// 0023), for the commands that read a Backup. The key is never a flag's
// value, which would show in the process list.
const masterKeyEnv = "FLAREFS_MASTER_KEY"

// readMasterKey reads a master key from file if it's given, and otherwise
// from the environment. Its errors never quote the key. It warns of a file
// that everyone can read.
func readMasterKey(file string, env environment) (backup.MasterKey, error) {
	text, where := env.getenv(masterKeyEnv), masterKeyEnv
	if file != "" {
		b, err := env.readFile(file)
		if err != nil {
			return backup.MasterKey{}, fmt.Errorf("reading the master key file: %w", err)
		}
		// A byte order mark, as Windows Notepad may write, isn't part of it.
		text, where = strings.TrimPrefix(string(b), "\xEF\xBB\xBF"), "the master key file "+file
	}
	text = strings.TrimSpace(text)
	if text == "" && file == "" {
		return backup.MasterKey{}, fmt.Errorf("the names in a Backup are encrypted, so this needs the master key: give it in %s or a file named by --master-key-file", masterKeyEnv)
	}
	key, err := backup.ParseMasterKey(text)
	if err != nil {
		return backup.MasterKey{}, fmt.Errorf("%s doesn't hold a master key: %w", where, err)
	}
	warnOpenKeyFile(slog.New(slog.NewTextHandler(env.stderr, nil)), "master key", file)
	return key, nil
}
