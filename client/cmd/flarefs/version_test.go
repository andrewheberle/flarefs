package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/buildinfo"
)

func TestRunVersion(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    string
		wantErr string
	}{
		{name: "prints the build", args: []string{"version"}, want: buildinfo.Get().String() + "\n"},
		{name: "takes no arguments", args: []string{"version", "extra"}, wantErr: "unknown command"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			env := fakeEnv("", "", &stderr)
			env.stdout = &stdout
			err := run(t.Context(), tt.args, env)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if got := stdout.String(); got != tt.want {
				t.Errorf("printed %q, want %q", got, tt.want)
			}
		})
	}
}
