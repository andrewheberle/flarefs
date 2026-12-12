package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		content string // "" for no file
		want    File
		wantErr string
	}{
		{name: "no file", want: File{}},
		{name: "empty object", content: "{}", want: File{}},
		{
			name:    "a default server",
			content: `{"server": "https://flarefs.example.com"}`,
			want:    File{Server: "https://flarefs.example.com"},
		},
		{
			name: "a Volume's section",
			content: `{"volumes": {"home": {
				"server": "https://other.example.com",
				"cache-size": "20Gi",
				"trace": true,
				"reconnect-timeout": "1m",
				"log-level": "debug",
				"metrics-path": "/m",
				"trace-names": false,
				"cache-dir": "/c",
				"retries": 3
			}}}`,
			want: File{Volumes: map[string]Volume{"home": {
				Server: "https://other.example.com",
				Flags: map[string]string{
					"cache-size": "20Gi", "trace": "true", "reconnect-timeout": "1m", "log-level": "debug",
					"metrics-path": "/m", "trace-names": "false", "cache-dir": "/c", "retries": "3",
				},
			}}},
		},
		{name: "not JSON", content: "server = x", wantErr: "isn't a JSON object"},
		{name: "an array", content: "[]", wantErr: "isn't a JSON object"},
		{name: "null", content: "null", wantErr: "isn't a JSON object"},
		{name: "two values", content: "{} {}", wantErr: "more after its JSON value"},
		{name: "a stray bracket after the value", content: "{}]", wantErr: "more after its JSON value"},
		{name: "whitespace after the value", content: "{}\n\n", want: File{}},
		{name: "an unknown key", content: `{"servers": "x"}`, wantErr: `unknown key "servers"`},
		{name: "a server that isn't a string", content: `{"server": 1}`, wantErr: `"server" must be a string`},
		{name: "volumes that aren't an object", content: `{"volumes": []}`, wantErr: `"volumes" must be an object`},
		{name: "a section that isn't an object", content: `{"volumes": {"home": "x"}}`, wantErr: `the Volume "home": must be an object`},
		{name: "a section's server that isn't a string", content: `{"volumes": {"home": {"server": true}}}`, wantErr: `"server" must be a string`},
		{name: "a flag that's an object", content: `{"volumes": {"home": {"cache-size": {}}}}`, wantErr: `"cache-size" must be a string`},
		{name: "a flag that's null", content: `{"volumes": {"home": {"cache-size": null}}}`, wantErr: `"cache-size" must be a string`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if tt.content != "" {
				if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := Load(path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load = %v, want an error containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Load = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSetServer(t *testing.T) {
	tests := []struct {
		name    string
		content string // "" for no file
		want    File
		wantErr string
	}{
		{
			name: "no file",
			want: File{Server: "https://new.example.com"},
		},
		{
			name:    "replaces the default and keeps the sections",
			content: `{"server": "https://old.example.com", "volumes": {"home": {"cache-size": "20Gi"}}}`,
			want: File{
				Server:  "https://new.example.com",
				Volumes: map[string]Volume{"home": {Flags: map[string]string{"cache-size": "20Gi"}}},
			},
		},
		{
			name:    "refuses a file Load refuses",
			content: `{"servers": "x"}`,
			wantErr: `unknown key "servers"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "flarefs", "config.json")
			if tt.content != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			err := SetServer(path, "https://new.example.com")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("SetServer = %v, want an error containing %q", err, tt.wantErr)
				}
				if b, _ := os.ReadFile(path); string(b) != tt.content {
					t.Errorf("the file changed to %s", b)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("after SetServer, Load = %+v, want %+v", got, tt.want)
			}
		})
	}
}
