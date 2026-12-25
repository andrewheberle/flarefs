package scenario

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCPUInfoModel(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
	}{
		{"x86", "processor\t: 0\nvendor_id\t: AuthenticAMD\nmodel name\t: AMD EPYC 7763 64-Core Processor\nflags\t\t: fpu\n\nprocessor\t: 1\nmodel name\t: AMD EPYC 7763 64-Core Processor\n", "AMD EPYC 7763 64-Core Processor"},
		{"spaces trimmed", "model name\t:   Intel(R) Xeon(R) Platinum 8370C CPU @ 2.80GHz  \n", "Intel(R) Xeon(R) Platinum 8370C CPU @ 2.80GHz"},
		{"none", "processor\t: 0\nBogoMIPS\t: 50.00\n", ""},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cpuInfoModel(strings.NewReader(tc.in)); got != tc.want {
				t.Errorf("cpuInfoModel = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResultsCPU(t *testing.T) {
	t.Run("written", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "r.json")
		if err := (&Results{Platform: "linux", CPU: "AMD EPYC 7763 64-Core Processor"}).WriteFile(path); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var r Results
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		if r.CPU != "AMD EPYC 7763 64-Core Processor" {
			t.Errorf("CPU = %q", r.CPU)
		}
	})
	t.Run("older file without it", func(t *testing.T) {
		var r Results
		if err := json.Unmarshal([]byte(`{"platform":"windows","target":"t","started":"2026-12-01T00:00:00Z","scenarios":[]}`), &r); err != nil {
			t.Fatal(err)
		}
		if r.CPU != "" || r.Platform != "windows" {
			t.Errorf("got %+v", r)
		}
	})
}

// TestCPU checks the machine's CPU is named where the platform always
// names it: Windows's registry, and /proc/cpuinfo on x86 Linux.
func TestCPU(t *testing.T) {
	cpu := CPU()
	t.Logf("CPU: %q", cpu)
	switch {
	case runtime.GOOS == "windows", runtime.GOOS == "linux" && runtime.GOARCH == "amd64":
		if cpu == "" || strings.TrimSpace(cpu) != cpu {
			t.Errorf("CPU = %q, want a name", cpu)
		}
	}
}
