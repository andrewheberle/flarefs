package scenario

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseMetrics(t *testing.T) {
	const text = `# HELP flarefs_server_call_duration_seconds How long calls took.
# TYPE flarefs_server_call_duration_seconds histogram
flarefs_server_call_duration_seconds_bucket{call="open",outcome="ok",le="0.1"} 2
flarefs_server_call_duration_seconds_sum{call="open",outcome="ok"} 0.12
flarefs_server_call_duration_seconds_count{call="open",outcome="ok"} 2
flarefs_server_call_duration_seconds_count{call="open",outcome="refused"} 1
flarefs_server_call_duration_seconds_count{call="commit",outcome="ok"} 1
flarefs_chunk_transfer_duration_seconds_count{direction="upload"} 3
flarefs_chunk_transfer_duration_seconds_count{direction="download"} 0
flarefs_chunk_transfer_bytes_total{direction="upload"} 1.048576e+06
flarefs_session_changes_applied_total 4
flarefs_fs_operation_duration_seconds_count{op="Write",outcome="ok"} 7
flarefs_server_calls_in_flight 2
flarefs_chunk_transfers_in_flight{direction="upload"} 5
flarefs_chunk_transfers_in_flight{direction="download"} 0
go_goroutines 12
`
	got, inFlight, err := ParseMetrics(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	want := Counts{"open": 3, "commit": 1, "upload": 3, "download": 0, "upload_bytes": 1048576, "changes": 4, "fs/Write": 7}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseMetrics = %v\nwant %v", got, want)
	}
	if want := (InFlight{Calls: 2, Uploads: 5}); inFlight == nil || *inFlight != want {
		t.Errorf("in progress: %v, want %v", inFlight, want)
	}
}

func TestParseMetricsWithoutInFlight(t *testing.T) {
	const calls, up, down = "flarefs_server_calls_in_flight 0\n",
		"flarefs_chunk_transfers_in_flight{direction=\"upload\"} 0\n",
		"flarefs_chunk_transfers_in_flight{direction=\"download\"} 0\n"
	tests := []struct {
		name, text string
		known      bool
	}{
		{"none", "flarefs_session_changes_applied_total 4\n", false},
		{"all", calls + up + down, true},
		{"no calls", up + down, false},
		{"no uploads", calls + down, false},
		{"no downloads", calls + up, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, inFlight, err := ParseMetrics(strings.NewReader(tt.text))
			if err != nil {
				t.Fatal(err)
			}
			if (inFlight != nil) != tt.known {
				t.Errorf("in progress: %v, want known %v", inFlight, tt.known)
			}
		})
	}
}

func TestParseMetricsRefuses(t *testing.T) {
	for _, text := range []string{
		"flarefs_session_changes_applied_total\n",
		"flarefs_session_changes_applied_total many\n",
		"flarefs_server_call_duration_seconds_count}call=\"open\"{ 1\n",
	} {
		if _, _, err := ParseMetrics(strings.NewReader(text)); err == nil {
			t.Errorf("ParseMetrics(%q) succeeded", text)
		}
	}
}

func TestCountsSub(t *testing.T) {
	after := Counts{"open": 3, "commit": 1, "fs/Write": 2}
	before := Counts{"open": 1, "commit": 1}
	if got, want := after.Sub(before), (Counts{"open": 2, "fs/Write": 2}); !reflect.DeepEqual(got, want) {
		t.Errorf("Sub = %v, want %v", got, want)
	}
	if got, want := after.Budgeted(), (Counts{"open": 3, "commit": 1}); !reflect.DeepEqual(got, want) {
		t.Errorf("Budgeted = %v, want %v", got, want)
	}
}
