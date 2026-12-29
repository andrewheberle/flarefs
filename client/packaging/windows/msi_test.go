// Package msi holds the sources the Windows MSI is built from (ADR 0033). It
// has no Go code, only tests of those sources.
package msi

import (
	"encoding/xml"
	"os"
	"regexp"
	"strings"
	"testing"
)

// wix is the part of flarefs.wxs the tests read.
type wix struct {
	Product struct {
		Directories []directory `xml:"Directory"`
		Features    []struct {
			Components []struct {
				ID string `xml:"Id,attr"`
			} `xml:"ComponentRef"`
		} `xml:"Feature"`
	} `xml:"Product"`
}

type directory struct {
	ID          string      `xml:"Id,attr"`
	Directories []directory `xml:"Directory"`
	Components  []component `xml:"Component"`
}

type component struct {
	ID    string `xml:"Id,attr"`
	GUID  string `xml:"Guid,attr"`
	Files []struct {
		ID             string `xml:"Id,attr"`
		Name           string `xml:"Name,attr"`
		Source         string `xml:"Source,attr"`
		DefaultVersion string `xml:"DefaultVersion,attr"`
	} `xml:"File"`
	Registry []struct {
		Key   string `xml:"Key,attr"`
		Name  string `xml:"Name,attr"`
		Type  string `xml:"Type,attr"`
		Value string `xml:"Value,attr"`
	} `xml:"RegistryValue"`
}

func components(dirs []directory) []component {
	var all []component
	for _, d := range dirs {
		all = append(all, d.Components...)
		all = append(all, components(d.Directories)...)
	}
	return all
}

func parseWix(t *testing.T) ([]byte, wix) {
	t.Helper()
	data, err := os.ReadFile("flarefs.wxs")
	if err != nil {
		t.Fatalf("reading flarefs.wxs: %v", err)
	}
	var w wix
	if err := xml.Unmarshal(data, &w); err != nil {
		t.Fatalf("parsing flarefs.wxs: %v", err)
	}
	return data, w
}

func readWix(t *testing.T) ([]byte, []component) {
	t.Helper()
	data, w := parseWix(t)
	comps := components(w.Product.Directories)
	if len(comps) == 0 {
		t.Fatal("no components in flarefs.wxs")
	}
	return data, comps
}

// guidV4 matches a random (version 4, RFC 9562 variant) GUID.
var guidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// TestGUIDs checks the UpgradeCode and each component's GUID are random and
// used once. Windows Installer counts a component's installs by its GUID
// across every product on the machine, so one shared with another product's
// component stops an uninstall removing it.
func TestGUIDs(t *testing.T) {
	data, comps := readWix(t)

	upgrade := regexp.MustCompile(`<\?define UpgradeCode="([^"]+)"\?>`).FindSubmatch(data)
	if upgrade == nil {
		t.Fatal("no UpgradeCode define in flarefs.wxs")
	}
	seen := map[string]string{strings.ToLower(string(upgrade[1])): "UpgradeCode"}
	for _, c := range comps {
		guid := strings.ToLower(c.GUID)
		if other, ok := seen[guid]; ok {
			t.Errorf("component %s has the same GUID as %s: %s", c.ID, other, guid)
		}
		seen[guid] = "component " + c.ID
	}

	for guid, what := range seen {
		if !guidV4.MatchString(guid) {
			t.Errorf("%s is %q, want a random (version 4) GUID", what, guid)
		}
	}
}

// TestExecutableVersion checks each exe is given the MSI's version. wixl
// doesn't read a file's version, so without DefaultVersion the exe is
// unversioned to Windows Installer, the installed one always counts as
// newer, and an upgrade keeps it. build-msi.sh checks the exe carries the
// same version.
func TestExecutableVersion(t *testing.T) {
	_, comps := readWix(t)

	exes := 0
	for _, c := range comps {
		for _, f := range c.Files {
			if !strings.HasSuffix(strings.ToLower(f.Name), ".exe") {
				continue
			}
			exes++
			if want := "$(var.Version).0"; f.DefaultVersion != want {
				t.Errorf("file %s has DefaultVersion %q, want %q", f.ID, f.DefaultVersion, want)
			}
		}
	}
	if exes == 0 {
		t.Fatal("no exe in flarefs.wxs")
	}
}

// TestNotice checks that the MSI and the Windows zip hold NOTICE.txt, which
// has WinFsp's copyright notice. The client's tests check its text.
func TestNotice(t *testing.T) {
	_, w := parseWix(t)
	id := ""
	for _, c := range components(w.Product.Directories) {
		for _, f := range c.Files {
			if f.Name == "NOTICE.txt" && f.Source == "$(var.Notice)" {
				id = c.ID
			}
		}
	}
	if id == "" {
		t.Fatal("no component in flarefs.wxs installs NOTICE.txt")
	}
	installed := false
	for _, f := range w.Product.Features {
		for _, c := range f.Components {
			installed = installed || c.ID == id
		}
	}
	if !installed {
		t.Errorf("no feature in flarefs.wxs has the component %s", id)
	}

	for name, want := range map[string]string{
		"build-msi.sh":           `-D Notice="$here/NOTICE.txt"`,
		"../../.goreleaser.yaml": `{{ if eq .Os "windows" }}packaging/windows/NOTICE.txt{{ end }}`,
	} {
		t.Run(name, func(t *testing.T) {
			text, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(text), want) {
				t.Errorf("doesn't have %s", want)
			}
		})
	}
}

// TestLauncherMatchesScript checks the MSI registers the WinFsp Launcher
// class with the values client/contrib/windows/flarefs-launcher.ps1 writes
// for a zip install (ADR 0032), other than Executable, which is where each
// puts flarefs.exe.
func TestLauncherMatchesScript(t *testing.T) {
	_, comps := readWix(t)

	const msiKey = `SOFTWARE\WOW6432Node\WinFsp\Services\flarefs`
	msi := map[string]string{}
	for _, c := range comps {
		for _, r := range c.Registry {
			if r.Key != msiKey || r.Name == "Executable" {
				continue
			}
			typ := map[string]string{"string": "String", "integer": "DWord"}[r.Type]
			msi[r.Name] = typ + " " + r.Value
		}
	}

	script, err := os.ReadFile("../../contrib/windows/flarefs-launcher.ps1")
	if err != nil {
		t.Fatalf("reading the Launcher script: %v", err)
	}
	if !strings.Contains(string(script), `'HKLM:\`+msiKey+`'`) {
		t.Errorf("the Launcher script doesn't write %s", msiKey)
	}
	values := regexp.MustCompile(`@\{ Name = '(\w+)'; Type = '(\w+)'; Value = (?:'([^']*)'|(\d+)) \}`).FindAllStringSubmatch(string(script), -1)
	ps := map[string]string{}
	for _, v := range values {
		if v[1] == "Executable" {
			continue
		}
		ps[v[1]] = v[2] + " " + v[3] + v[4]
	}
	if len(ps) == 0 {
		t.Fatal("no registry values found in the Launcher script")
	}

	for name, want := range ps {
		if got, ok := msi[name]; !ok {
			t.Errorf("the MSI doesn't write %s, which the script writes as %s", name, want)
		} else if got != want {
			t.Errorf("the MSI writes %s as %s, the script as %s", name, got, want)
		}
	}
	for name, got := range msi {
		if _, ok := ps[name]; !ok {
			t.Errorf("the MSI writes %s as %s, which the script doesn't write", name, got)
		}
	}
}
