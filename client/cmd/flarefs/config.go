package main

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/andrewheberle/flarefs/client/internal/config"
	"github.com/spf13/pflag"
)

// configFileName is the config file's name in the config folder.
const configFileName = "config.json"

// configFlags are the mount flags a Volume's section in the config file may
// set. The token never goes in it, and nor do flags for tests.
var configFlags = []string{
	"cache-dir", "cache-size", "log-level", "log-file", "reconnect-timeout", "unc-name",
	"trace", "trace-file", "trace-names", "trace-min-duration", "ignore-device-settings",
	"logs", "metrics", "metrics-addr", "metrics-path", "metrics-exemplar-label",
}

// configFolder returns the client's config folder: flarefs in the user's
// config folder, %AppData% on Windows and ~/.config on Linux.
func configFolder(env environment) (string, error) {
	base, err := env.userConfigDir()
	if err != nil {
		return "", fmt.Errorf("finding the user config folder: %w", err)
	}
	return filepath.Join(base, "flarefs"), nil
}

// loadConfig reads the config file in the config folder dir, and checks what
// its values mean, as a trust boundary.
func loadConfig(dir string) (config.File, error) {
	path := filepath.Join(dir, configFileName)
	file, err := config.Load(path)
	if err != nil {
		return config.File{}, err
	}
	if file.Server != "" {
		if _, err := parseServerURL(file.Server); err != nil {
			return config.File{}, fmt.Errorf("the config file %s: the default server: %w", path, err)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(file.Volumes)) {
		v := file.Volumes[id]
		if !volumeID.MatchString(id) {
			return config.File{}, fmt.Errorf("the config file %s: volume ID %q must be 1-63 lower-case letters, digits or dashes, starting with a letter or digit", path, id)
		}
		if v.Server != "" {
			if _, err := parseServerURL(v.Server); err != nil {
				return config.File{}, fmt.Errorf("the config file %s: the Volume %q: %w", path, id, err)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(v.Flags)) {
			if !slices.Contains(configFlags, name) {
				return config.File{}, fmt.Errorf("the config file %s: the Volume %q: unknown key %q: want server or one of %s", path, id, name, strings.Join(configFlags, ", "))
			}
		}
	}
	return file, nil
}

// applyConfig reads the config file, and sets each flag the mounted
// Volume's section names that the command line didn't. It returns the mount
// command's arguments with the server first: with only <volume-id>
// <mountpoint>, the server comes from the Volume's section, or else is the
// default.
func applyConfig(args []string, flags *pflag.FlagSet, env environment) ([]string, error) {
	dir, err := configFolder(env)
	if err != nil {
		if len(args) == 3 {
			// Named in full, it needs no config file, as before there was
			// one.
			return args, nil
		}
		return nil, err
	}
	file, err := loadConfig(dir)
	if err != nil {
		return nil, err
	}
	volume := args[len(args)-2]
	section := file.Volumes[volume]
	// Every flag is set before anything is refused, so a mount that fails
	// here still logs where its section's log-file and cache-dir say.
	var flagErr error
	for _, name := range slices.Sorted(maps.Keys(section.Flags)) {
		if flags.Changed(name) {
			continue
		}
		if err := flags.Set(name, section.Flags[name]); err != nil && flagErr == nil {
			flagErr = fmt.Errorf("the config file %s: the Volume %q: %s: %w", filepath.Join(dir, configFileName), volume, name, err)
		}
	}
	if flagErr != nil {
		return nil, flagErr
	}
	if len(args) == 2 {
		server := cmp.Or(section.Server, file.Server)
		if server == "" {
			return nil, fmt.Errorf("no server for the Volume %q: give <server-url> before it, or run \"flarefs login <server-url>\" to make one the default", volume)
		}
		args = append([]string{server}, args...)
	}
	return args, nil
}
