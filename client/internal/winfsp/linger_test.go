package winfsp

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// prompts records the prompts an FS sends, and closes what a view no
// longer holds open, as WinFsp does.
type prompts struct {
	mu     sync.Mutex
	at     []time.Duration
	names  [][]string
	start  time.Time
	err    error
	mapped bool
	purged func() // closes the file, on a goroutine of its own
}

func (p *prompts) send(ns []Notification) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.at = append(p.at, time.Since(p.start))
	var names []string
	for _, n := range ns {
		if n.Filter != 0 || n.Action != 0 {
			return errors.New("a prompt must report no change, or it wakes folder watchers")
		}
		names = append(names, n.Path)
	}
	p.names = append(p.names, names)
	if p.err == nil && !p.mapped && p.purged != nil {
		go p.purged()
		p.purged = nil
	}
	return p.err
}

func (p *prompts) unmap() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mapped = false
}

func (p *prompts) sent() ([]time.Duration, [][]string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.at), slices.Clone(p.names)
}

// lingerFS returns an FS that prompts through p.
func lingerFS(t *testing.T, p *prompts) (*FS, *fakeFS) {
	t.Helper()
	fake := newFakeFS()
	f := NewFS(t.Context(), fake, nil, nil)
	f.promptWith(p.send)
	p.start = time.Now()
	return f, fake
}

// TestLingeringFileIsPrompted checks that a file written through a view
// that outlived its close is saved soon after it's unmapped: Windows sends
// Close only once it drops what it cached of the file, which it can put off
// for as long as it likes, so it's prompted until it does (ADR 0047).
func TestLingeringFileIsPrompted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &prompts{mapped: true}
		f, fake := lingerFS(t, p)
		fc, _ := openA(t, f, fake)
		p.purged = func() { f.Close(fc) }
		f.Cleanup(fc, `\Docs\a.txt`, 0)
		if _, _, err := f.Write(fc, []byte("ab"), 0, false, true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Second)
		at, names := p.sent()
		// Further and further apart while the view stays.
		if want := []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond, 3500 * time.Millisecond}; !slices.Equal(at, want) {
			t.Errorf("prompted at %v, want %v", at, want)
		}
		if !slices.Equal(names[0], []string{`\Docs\a.txt`}) {
			t.Errorf("prompted for %q, want the file", names[0])
		}
		if slices.Contains(fake.calls(), "flush") {
			t.Errorf("calls %q: want nothing saved while the view stays", fake.calls())
		}

		p.unmap()
		time.Sleep(maxPrompt)
		if want := []string{"cleanup false", `write "ab" at 0`, "flush", "close"}; !slices.Equal(fake.calls(), want) {
			t.Errorf("calls %q, want %q", fake.calls(), want)
		}
		before, _ := p.sent()
		time.Sleep(time.Hour)
		if after, _ := p.sent(); len(after) != len(before) {
			t.Errorf("prompted %d times after Close", len(after)-len(before))
		}
	})
}

// TestPromptsSettle checks that prompts stop getting further apart, so a
// view held for hours is still saved soon after it goes, and that one that
// fails is tried again.
func TestPromptsSettle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &prompts{mapped: true, err: errors.New("a rename is in progress")}
		f, fake := lingerFS(t, p)
		fc, _ := openA(t, f, fake)
		f.Cleanup(fc, `\Docs\a.txt`, 0)
		time.Sleep(time.Hour)
		at, _ := p.sent()
		if last := at[len(at)-1] - at[len(at)-2]; last != maxPrompt {
			t.Errorf("prompts settled %v apart, want %v", last, maxPrompt)
		}
		f.Close(fc)
	})
}

// TestNotPrompted checks the opens that aren't prompted for.
func TestNotPrompted(t *testing.T) {
	tests := []struct {
		name   string
		access uint32
		do     func(f *FS, fc uintptr)
	}{
		{"closed at once", fileReadData | fileWriteData, func(f *FS, fc uintptr) { f.Cleanup(fc, `\Docs\a.txt`, 0); f.Close(fc) }},
		{"still open", fileReadData | fileWriteData, func(*FS, uintptr) {}},
		{"only read", fileReadData, func(f *FS, fc uintptr) { f.Cleanup(fc, `\Docs\a.txt`, 0) }},
		{"deleted", fileReadData | fileWriteData | accessDelete, func(f *FS, fc uintptr) {
			if err := f.SetDelete(fc, true); err != nil {
				panic(err)
			}
			f.Cleanup(fc, `\Docs\a.txt`, cleanupDelete)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &prompts{mapped: true}
				f, _ := lingerFS(t, p)
				fc, _, err := f.Open(`\Docs\a.txt`, fileOpen<<24, tt.access, fileShareRead|fileShareWrite|fileShareDelete)
				if err != nil {
					t.Fatal(err)
				}
				tt.do(f, fc)
				time.Sleep(time.Hour)
				if at, _ := p.sent(); len(at) != 0 {
					t.Errorf("prompted at %v, want no prompt", at)
				}
			})
		})
	}
}

// TestPromptedByBothNames checks which names are prompted for once the file
// is elsewhere. WinFsp's kernel knows an open file by the name it was
// opened under, or that this machine renamed it to. It doesn't hear of
// another Session's rename, but does move a file with its folder.
func TestPromptedByBothNames(t *testing.T) {
	move := func(fake *fakeFS) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		e := fake.entries[3]
		e.Name = "b.txt"
		fake.entries[3] = e
	}
	tests := []struct {
		name   string
		rename func(t *testing.T, f *FS, fake *fakeFS, fc uintptr)
		want   []string
	}{
		{"moved elsewhere", func(_ *testing.T, _ *FS, fake *fakeFS, _ uintptr) { move(fake) }, []string{`\Docs\a.txt`, `\Docs\b.txt`}},
		{"renamed here", func(t *testing.T, f *FS, fake *fakeFS, fc uintptr) {
			if err := f.Rename(fc, `\Docs\b.txt`, false); err != nil {
				t.Fatal(err)
			}
			move(fake)
		}, []string{`\Docs\b.txt`}},
		{"nowhere to be found", func(_ *testing.T, _ *FS, fake *fakeFS, _ uintptr) {
			fake.mu.Lock()
			defer fake.mu.Unlock()
			fake.unplaced = []uint64{3}
		}, []string{`\Docs\a.txt`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &prompts{mapped: true}
				f, fake := lingerFS(t, p)
				fc, _ := openA(t, f, fake)
				tt.rename(t, f, fake, fc)
				f.Cleanup(fc, `\Docs\a.txt`, 0)
				time.Sleep(firstPrompt)
				synctest.Wait()
				if _, names := p.sent(); len(names) != 1 || !slices.Equal(names[0], tt.want) {
					t.Errorf("prompted for %q, want once for %q", names, tt.want)
				}
				f.Close(fc)
			})
		})
	}
}

// TestFinishLingering checks that an unmount saves files that are unmapped
// but not yet closed, without waiting long for one that's still mapped,
// and that nothing is prompted once it returns.
func TestFinishLingering(t *testing.T) {
	for _, mapped := range []bool{false, true} {
		t.Run(map[bool]string{false: "unmapped", true: "still mapped"}[mapped], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &prompts{mapped: mapped}
				f, fake := lingerFS(t, p)
				fc, _ := openA(t, f, fake)
				p.purged = func() {
					time.Sleep(100 * time.Millisecond)
					f.Close(fc)
				}
				f.Cleanup(fc, `\Docs\a.txt`, 0)
				if _, _, err := f.Write(fc, []byte("ab"), 0, false, true); err != nil {
					t.Fatal(err)
				}
				f.finishLingering()
				took := time.Since(p.start)
				if saved := slices.Contains(fake.calls(), "flush"); saved == mapped {
					t.Errorf("saved: %t after the unmount, want %t", saved, !mapped)
				}
				if want := map[bool]time.Duration{false: 100 * time.Millisecond, true: lingerAtUnmount}[mapped]; took != want {
					t.Errorf("took %v, want %v", took, want)
				}
				before, _ := p.sent()
				time.Sleep(time.Hour)
				if after, _ := p.sent(); len(after) != len(before) {
					t.Error("prompted after the unmount")
				}
			})
		})
	}
	t.Run("nothing lingers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			p := &prompts{}
			f, _ := lingerFS(t, p)
			f.finishLingering()
			if took := time.Since(p.start); took != 0 {
				t.Errorf("took %v, want no wait", took)
			}
		})
	})
}

// slowPathFS is a fakeFS whose Path waits for ctx to end, as a lookup does
// that needs the server while the connection is down.
type slowPathFS struct{ *fakeFS }

func (s slowPathFS) Path(ctx context.Context, _ uint64) ([]string, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestFinishLingeringIsBounded checks that an unmount waits no longer than
// it says for prompts that are stuck, whether one was already being sent or
// it sends them itself, and that none is sent once it returns, as the file
// system is gone by then.
func TestFinishLingeringIsBounded(t *testing.T) {
	for _, tt := range []struct {
		name  string
		after time.Duration // from Cleanup to the unmount
	}{{"its own prompts", 0}, {"a prompt under way", firstPrompt + time.Millisecond}} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &prompts{mapped: true}
				fake := newFakeFS()
				f := NewFS(t.Context(), slowPathFS{fake}, nil, nil)
				f.promptWith(p.send)
				fc, _ := openA(t, f, fake)
				f.Cleanup(fc, `\Docs\a.txt`, 0)
				time.Sleep(tt.after)
				start := time.Now()
				f.finishLingering()
				if took := time.Since(start); took != lingerAtUnmount {
					t.Errorf("took %v, want %v", took, lingerAtUnmount)
				}
				time.Sleep(time.Hour)
				if at, _ := p.sent(); len(at) != 0 {
					t.Errorf("prompted at %v, want no prompt once the unmount gave up", at)
				}
			})
		})
	}
}
