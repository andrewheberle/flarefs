// Package config reads and writes a user's config file, config.json in the
// client's config folder (ADR 0031). It holds the default server, which
// `flarefs login` records, and an optional section for each **Volume** with
// its server and the flags `flarefs mount` takes:
//
//	{
//	  "server": "https://flarefs.example.com",
//	  "volumes": {
//	    "home": {"cache-size": "20Gi", "metrics-addr": "127.0.0.1:9464"}
//	  }
//	}
//
// A key it doesn't know is an error. This package checks the file's shape;
// what the values mean, and which flags a section may set, is for its caller
// to check.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

// File is the config file's content.
type File struct {
	// Server is the default server's URL; "" for none.
	Server string
	// Volumes holds each **Volume**'s section, by its ID.
	Volumes map[string]Volume
}

// Volume is one **Volume**'s section.
type Volume struct {
	// Server is the **Volume**'s server's URL; "" for the default.
	Server string
	// Flags holds the mount flags the section sets, by flag name, each as it
	// would be written on the command line.
	Flags map[string]string
}

// Load reads the config file at path. A missing file is an empty one.
func Load(path string) (File, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return File{}, nil
	}
	if err != nil {
		return File{}, fmt.Errorf("reading the config file: %w", err)
	}
	f, err := parse(b)
	if err != nil {
		return File{}, fmt.Errorf("the config file %s: %w", path, err)
	}
	return f, nil
}

// SetServer makes server the default in the config file at path, leaving
// the rest as it was. It refuses to rewrite a file [Load] refuses.
func SetServer(path, server string) error {
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("reading the config file: %w", err)
	}
	raw := map[string]json.RawMessage{}
	if len(b) > 0 {
		if _, err := parse(b); err != nil {
			return fmt.Errorf("the config file %s: %w", path, err)
		}
		if err := json.Unmarshal(b, &raw); err != nil {
			return fmt.Errorf("the config file %s: %w", path, err)
		}
	}
	s, err := json.Marshal(server)
	if err != nil {
		return fmt.Errorf("encoding the server: %w", err)
	}
	raw["server"] = s
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the config file: %w", err)
	}
	return writeFile(path, append(out, '\n'))
}

// parse decodes and checks a config file's content.
func parse(b []byte) (File, error) {
	var top map[string]json.RawMessage
	if err := decodeOne(b, &top); err != nil {
		return File{}, fmt.Errorf("isn't a JSON object: %w", err)
	}
	var f File
	for key, value := range top {
		switch key {
		case "server":
			if err := decodeOne(value, &f.Server); err != nil {
				return File{}, errors.New(`"server" must be a string`)
			}
		case "volumes":
			var volumes map[string]json.RawMessage
			if err := decodeOne(value, &volumes); err != nil {
				return File{}, errors.New(`"volumes" must be an object`)
			}
			f.Volumes = make(map[string]Volume, len(volumes))
			for id, section := range volumes {
				v, err := parseVolume(section)
				if err != nil {
					return File{}, fmt.Errorf("the Volume %q: %w", id, err)
				}
				f.Volumes[id] = v
			}
		default:
			return File{}, fmt.Errorf(`unknown key %q: want "server" or "volumes"`, key)
		}
	}
	return f, nil
}

// parseVolume decodes one **Volume**'s section.
func parseVolume(b []byte) (Volume, error) {
	var section map[string]json.RawMessage
	if err := decodeOne(b, &section); err != nil {
		return Volume{}, errors.New("must be an object")
	}
	v := Volume{Flags: map[string]string{}}
	for key, value := range section {
		if key == "server" {
			if err := decodeOne(value, &v.Server); err != nil {
				return Volume{}, errors.New(`"server" must be a string`)
			}
			continue
		}
		text, err := flagText(value)
		if err != nil {
			return Volume{}, fmt.Errorf("%q %w", key, err)
		}
		v.Flags[key] = text
	}
	return v, nil
}

// flagText returns a flag's value as the command line would give it: a
// string as it is, and a boolean or number as its JSON text.
func flagText(b []byte) (string, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return "", fmt.Errorf("isn't valid JSON: %w", err)
	}
	switch v := v.(type) {
	case string:
		return v, nil
	case bool:
		return strconv.FormatBool(v), nil
	case json.Number:
		return v.String(), nil
	default:
		return "", errors.New("must be a string, a number or true or false")
	}
}

// decodeOne decodes b, which must hold a single JSON value and not null,
// into v.
func decodeOne(b []byte, v any) error {
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return errors.New("is null")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if err := d.Decode(v); err != nil {
		return err
	}
	// More would miss a stray closing bracket after the value.
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errors.New("has more after its JSON value")
	}
	return nil
}

// writeFile replaces the file at path with b, through a temporary file
// renamed over it, making its folder if needed.
func writeFile(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("making the config folder: %w", err)
	}
	f, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return fmt.Errorf("writing the config file: %w", err)
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return fmt.Errorf("writing the config file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("writing the config file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("writing the config file: %w", err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("replacing the config file: %w", err)
	}
	return nil
}
