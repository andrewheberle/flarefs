package main

import (
	"bytes"
	"errors"
	"flag"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bep/simplecobra"
	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"
)

var updatePages = flag.Bool("update", false, "write docs/cli from the commands")

// regeneratePages writes docs/cli again, run from client/.
const regeneratePages = "go test ./cmd/flarefs -run TestCommandPages -update"

// TestCommandPages checks that docs/cli has an up-to-date page for each
// command, and no others. With -update, it writes them instead.
func TestCommandPages(t *testing.T) {
	// Go's test cache doesn't notice a change to docs/, which is outside the
	// client's module. It does to this file's time, which every checkout sets,
	// so CI doesn't repeat an earlier pass when only a page has changed.
	if _, err := os.Stat("docs_test.go"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join("..", "..", "..", "docs", "cli")
	want := commandPages(t, commandTree(t))
	if *updatePages {
		writePages(t, dir, want)
	}
	if problems := comparePages(want, readPages(t, dir)); len(problems) > 0 {
		t.Errorf("%s\nTo regenerate the pages, run this in client/:\n%s", strings.Join(problems, "\n"), regeneratePages)
	}
}

// TestComparePages checks that each way a page can be wrong is noticed.
func TestComparePages(t *testing.T) {
	want := map[string]string{"flarefs.md": "root\n", "flarefs_mount.md": "mount\n"}
	tests := []struct {
		name string
		got  map[string]string
		want []string
	}{
		{name: "up to date", got: map[string]string{"flarefs.md": "root\n", "flarefs_mount.md": "mount\n"}},
		{name: "missing", got: map[string]string{"flarefs.md": "root\n"}, want: []string{"docs/cli/flarefs_mount.md is missing"}},
		{name: "out of date", got: map[string]string{"flarefs.md": "root\n", "flarefs_mount.md": "edited\n"}, want: []string{"docs/cli/flarefs_mount.md is out of date"}},
		{name: "left over", got: map[string]string{"flarefs.md": "root\n", "flarefs_mount.md": "mount\n", "flarefs_gone.md": "gone\n"}, want: []string{"docs/cli/flarefs_gone.md is for a command that's gone"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := comparePages(want, tt.got); !slices.Equal(got, tt.want) {
				t.Errorf("found %q, want %q", got, tt.want)
			}
		})
	}
}

// TestCommandPageText checks a page for a command whose help holds what
// Markdown would take for its own: its text is escaped, and its code isn't.
func TestCommandPageText(t *testing.T) {
	root := &cobra.Command{Use: "tool", Short: "Has <things>"}
	sub := &cobra.Command{
		Use:   "sub <thing>",
		Short: "Takes <thing>",
		Long:  "Takes <thing> & \\tool\\<thing>, *.docx, [x](y), ~x~ and `a`, from MY_THING.",
		RunE:  func(*cobra.Command, []string) error { return nil },
	}
	sub.Flags().String("name", "a<b", "the <name> of *it*")
	root.AddCommand(sub)
	pages := commandPages(t, root)

	if got, want := slices.Sorted(maps.Keys(pages)), []string{"tool.md", "tool_sub.md"}; !slices.Equal(got, want) {
		t.Fatalf("the pages are %q, want %q", got, want)
	}
	for page, lines := range map[string][]string{
		"tool.md": {
			`Has \<things\>`,
			"* [tool sub](tool_sub.md)\t - Takes \\<thing\\>",
		},
		"tool_sub.md": {
			`Takes \<thing\>`,
			`Takes \<thing\> \& \\tool\\\<thing\>, \*.docx, \[x\](y), \~x\~ and ` + "\\`a\\`" + `, from MY_THING.`,
			"tool sub <thing> [flags]",
			`      --name string         the <name> of *it* (default "a<b")`,
			"* [tool](tool.md)\t - Has \\<things\\>",
		},
	} {
		for _, line := range lines {
			if !slices.Contains(strings.Split(pages[page], "\n"), line) {
				t.Errorf("%s has no line %q:\n%s", page, line, pages[page])
			}
		}
	}
}

// treeCommand is flarefs, keeping the cobra command that simplecobra builds
// for it, which simplecobra otherwise gives only once a command has run.
type treeCommand struct {
	*rootCommand
	built *cobra.Command
}

func (c *treeCommand) Init(cd *simplecobra.Commandeer) error {
	c.built = cd.CobraCommand
	return c.rootCommand.Init(cd)
}

// commandTree returns flarefs as cobra has it. Cobra adds the completion
// commands only when it runs one, so they aren't there.
func commandTree(t *testing.T) *cobra.Command {
	t.Helper()
	root := &treeCommand{rootCommand: newRootCommand(fakeEnv(false, &bytes.Buffer{}))}
	if _, err := simplecobra.New(root); err != nil {
		t.Fatal(err)
	}
	return root.built
}

// markdownText escapes what GitHub would take for Markdown or HTML in a
// command's help, such as <volume-id>, which it would drop. An underscore
// inside a word, as in FLAREFS_SERVICE_KEY, means nothing to it.
var markdownText = strings.NewReplacer(
	`\`, `\\`, "`", "\\`", "*", `\*`, "[", `\[`, "]", `\]`, "<", `\<`, ">", `\>`, "&", `\&`, "~", `\~`,
)

// commandPages returns the page of cmd and of each command under it, by file
// name. It escapes the commands' text in place, so it's for one use of a tree.
func commandPages(t *testing.T, cmd *cobra.Command) map[string]string {
	t.Helper()
	// Every command's text first, as a page quotes its parent's and its
	// subcommands'. Options and usage go in code blocks, so they stay as
	// they are.
	var escape func(*cobra.Command)
	escape = func(c *cobra.Command) {
		c.Short, c.Long = markdownText.Replace(c.Short), markdownText.Replace(c.Long)
		// Cobra's own tag has the date, so the pages would change every day.
		c.DisableAutoGenTag = true
		for _, sub := range c.Commands() {
			escape(sub)
		}
	}
	escape(cmd)

	pages := make(map[string]string)
	var add func(*cobra.Command)
	add = func(c *cobra.Command) {
		// Before cobra adds the help command, which has no page.
		subs := slices.Clone(c.Commands())
		var page bytes.Buffer
		if err := doc.GenMarkdown(c, &page); err != nil {
			t.Fatal(err)
		}
		pages[strings.ReplaceAll(c.CommandPath(), " ", "_")+".md"] = strings.TrimRight(page.String(), "\n") + "\n\n" +
			"This page is generated from the command's help, so don't edit it. To regenerate it, run `" + regeneratePages + "` in `client/`.\n"
		for _, sub := range subs {
			if sub.IsAvailableCommand() {
				add(sub)
			}
		}
	}
	add(cmd)
	return pages
}

// comparePages says what's wrong with the pages in docs/cli, got, given
// those the commands make.
func comparePages(want, got map[string]string) []string {
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if page, ok := got[name]; !ok {
			problems = append(problems, "docs/cli/"+name+" is missing")
		} else if page != want[name] {
			problems = append(problems, "docs/cli/"+name+" is out of date")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(got)) {
		if _, ok := want[name]; !ok {
			problems = append(problems, "docs/cli/"+name+" is for a command that's gone")
		}
	}
	return problems
}

// readPages returns the pages in dir, by file name.
func readPages(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	pages := make(map[string]string)
	for _, entry := range entries {
		page, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		// A checkout on Windows may have CRLF line endings.
		pages[entry.Name()] = strings.ReplaceAll(string(page), "\r\n", "\n")
	}
	return pages
}

// writePages writes pages to dir, and removes any others there.
func writePages(t *testing.T, dir string, pages map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name := range readPages(t, dir) {
		if _, ok := pages[name]; !ok {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, page := range pages {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(page), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
