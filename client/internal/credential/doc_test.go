package credential

import (
	"net/url"
	"testing"
)

func TestKey(t *testing.T) {
	tests := []struct {
		server string
		want   string
	}{
		{"https://flarefs.example.com", "https://flarefs.example.com"},
		{"https://FlareFS.Example.com", "https://flarefs.example.com"},
		{"http://127.0.0.1:8787", "http://127.0.0.1:8787"},
	}
	for _, tt := range tests {
		t.Run(tt.server, func(t *testing.T) {
			u, err := url.Parse(tt.server)
			if err != nil {
				t.Fatal(err)
			}
			if got := Key(u); got != tt.want {
				t.Errorf("Key = %q, want %q", got, tt.want)
			}
		})
	}
}
