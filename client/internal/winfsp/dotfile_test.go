package winfsp

import (
	"slices"
	"testing"

	"github.com/andrewheberle/flarefs/client/internal/vfs"
)

// addDotfile adds Docs\.env (4) to fake, stored with attributes.
func addDotfile(fake *fakeFS, attributes uint32) {
	fake.entries[4] = vfs.Entry{ID: 4, Parent: 2, Name: ".env", Attributes: attributes}
}

// TestOpenShowsDotfilesHidden checks what each kind of open returns: WinFsp
// refuses to overwrite a file Open returned as hidden for a request that
// doesn't ask for a hidden one, so only a stored attribute may show there.
func TestOpenShowsDotfilesHidden(t *testing.T) {
	tests := []struct {
		name        string
		disposition uint32
		stored      uint32
		want        uint32
	}{
		{"an open", fileOpen, attributeArchive, attributeArchive | attributeHidden},
		{"an open or create", fileOpenIf, attributeArchive, attributeArchive | attributeHidden},
		{"an overwrite", fileOverwrite, attributeArchive, attributeArchive},
		{"an overwrite or create", fileOverwriteIf, attributeArchive, attributeArchive},
		{"a supersede", fileSupersede, attributeArchive, attributeArchive},
		{"an overwrite with no attributes", fileOverwrite, 0, attributeNormal},
		{"an overwrite, stored hidden", fileOverwrite, attributeHidden, attributeHidden},
		{"a supersede, stored hidden", fileSupersede, attributeHidden, attributeHidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, fake := newTestFS(t)
			addDotfile(fake, tt.stored)
			fc, info, err := f.Open(`\Docs\.env`, tt.disposition<<24, fileWriteData, 0)
			if err != nil {
				t.Fatal(err)
			}
			if info.Attributes != tt.want {
				t.Errorf("Open returned attributes %#x, want %#x", info.Attributes, tt.want)
			}
			if info, err := f.GetFileInfo(fc); err != nil || info.Attributes&attributeHidden == 0 {
				t.Errorf("GetFileInfo = %#x, %v: want it hidden", info.Attributes, err)
			}
		})
	}
}

func TestDotfilesListAsHidden(t *testing.T) {
	f, fake := newTestFS(t)
	addDotfile(fake, 0)
	if attrs, err := f.SecurityByName(`\Docs\.env`); err != nil || attrs != attributeHidden {
		t.Errorf("SecurityByName = %#x, %v; want it hidden", attrs, err)
	}
	fake.entries[5] = vfs.Entry{ID: 5, Parent: 2, Name: ".git", Folder: true}
	fake.entries[6] = vfs.Entry{ID: 6, Parent: 5, Name: "hooks", Folder: true}
	tests := []struct {
		folder string
		want   []string
	}{
		{`\Docs`, []string{".env", ".git"}},
		// "." and ".." have the attributes of the folders they stand for,
		// as NTFS gives them in a hidden folder and in a folder inside one.
		{`\Docs\.git`, []string{"."}},
		{`\Docs\.git\hooks`, []string{".."}},
	}
	for _, tt := range tests {
		t.Run(tt.folder, func(t *testing.T) {
			fc, _, err := f.Open(tt.folder, fileOpen<<24|fileDirectoryFile, fileReadData, fileShareRead)
			if err != nil {
				t.Fatal(err)
			}
			entries, err := f.ReadDir(fc)
			if err != nil {
				t.Fatal(err)
			}
			var hidden []string
			for _, e := range entries {
				if e.Info.Attributes&attributeHidden != 0 {
					hidden = append(hidden, e.Name)
				}
			}
			if !slices.Equal(hidden, tt.want) {
				t.Errorf("hidden in the listing: %q, want %q", hidden, tt.want)
			}
		})
	}
}

// TestDotfilesHiddenIsNotStored checks that the hidden attribute a dotfile
// gets from its name isn't stored when an application gives it back, and
// that one stored already is kept.
func TestDotfilesHiddenIsNotStored(t *testing.T) {
	const asked = attributeHidden | attributeArchive
	tests := []struct {
		name   string
		path   string
		stored uint32
		want   uint32
	}{
		{"a dotfile", `\Docs\.env`, 0, attributeArchive},
		{"a dotfile stored hidden", `\Docs\.env`, attributeHidden, asked},
		{"another file", `\Docs\a.txt`, 0, asked},
	}
	open := func(t *testing.T, path string, stored uint32) (*FS, *fakeFS, uintptr) {
		t.Helper()
		f, fake := newTestFS(t)
		addDotfile(fake, stored)
		fc, _, err := f.Open(path, fileOpen<<24, fileWriteData, 0)
		if err != nil {
			t.Fatal(err)
		}
		return f, fake, fc
	}
	for _, tt := range tests {
		t.Run("setting attributes of "+tt.name, func(t *testing.T) {
			f, fake, fc := open(t, tt.path, tt.stored)
			attributes := uint32(asked)
			if _, err := f.SetBasicInfo(fc, &attributes, 0, 0, 0); err != nil {
				t.Fatal(err)
			}
			if len(fake.infos) != 1 || !equalInfo(fake.infos[0], vfs.Info{Attributes: &tt.want}) {
				t.Errorf("set %+v, want attributes %#x", fake.infos, tt.want)
			}
		})
		for _, replace := range []bool{false, true} {
			name := "overwriting "
			if replace {
				name = "superseding "
			}
			t.Run(name+tt.name, func(t *testing.T) {
				f, fake, fc := open(t, tt.path, tt.stored)
				info, err := f.Overwrite(fc, asked, replace, 0)
				if err != nil {
					t.Fatal(err)
				}
				want := []string{"overwrite false 0x22"}
				if replace {
					want = []string{"overwrite true 0x22"}
				}
				if tt.want&attributeHidden == 0 {
					want[0] = want[0][:len(want[0])-1] + "0"
				}
				if got := fake.calls(); !slices.Equal(got, want) {
					t.Errorf("calls %q, want %q", got, want)
				}
				if info.Attributes != asked {
					t.Errorf("Overwrite returned attributes %#x, want %#x", info.Attributes, uint32(asked))
				}
			})
		}
	}

	t.Run("clearing a stored one", func(t *testing.T) {
		f, fake, fc := open(t, `\Docs\.env`, attributeHidden)
		attributes := uint32(attributeNormal)
		if _, err := f.SetBasicInfo(fc, &attributes, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		if len(fake.infos) != 1 || !equalInfo(fake.infos[0], vfs.Info{Attributes: new(uint32)}) {
			t.Errorf("set %+v, want no attributes", fake.infos)
		}
	})

	t.Run("creating a dotfile", func(t *testing.T) {
		f, fake := newTestFS(t)
		_, info, err := f.Create(`\Docs\.env`, fileCreate<<24, fileWriteData, asked, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := fake.opens[0].Attributes; got != attributeArchive {
			t.Errorf("created with attributes %#x, want %#x", got, uint32(attributeArchive))
		}
		if info.Attributes != asked {
			t.Errorf("Create returned attributes %#x, want %#x", info.Attributes, uint32(asked))
		}
	})
}
