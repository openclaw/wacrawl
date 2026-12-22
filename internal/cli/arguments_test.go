package cli

import (
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/wacrawl/internal/store"
	"github.com/openclaw/wacrawl/internal/whatsappdb"
)

func isolatedHome(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Chdir(root)
	return root
}

func TestRegisteredArguments(t *testing.T) {
	root := isolatedHome(t)
	var commands, options, values, cases int
	var walk func(*command)
	walk = func(cmd *command) {
		commands++
		path := strings.Fields(cmd.Name())
		var usage bytes.Buffer
		if !printCommandUsage(&usage, cmd.Name()) {
			t.Fatalf("missing help for %q", path)
		}
		check := func(wantError string, args ...string) {
			t.Helper()
			cases++
			var out, stderr bytes.Buffer
			err := Run(t.Context(), args, &out, &stderr)
			if wantError == "" {
				if err != nil || out.String() != usage.String() || stderr.Len() != 0 {
					t.Errorf("%q: expected %q help, got %v, %q", args, path, err, out.String())
				}
			} else if ExitCode(err) != 2 || !strings.Contains(err.Error(), wantError) || out.Len() != 0 {
				t.Errorf("%q: expected usage error containing %q, got %v", args, wantError, err)
			}
		}
		check("", append([]string{"help"}, path...)...)
		check("", append([]string{"--help"}, path...)...)
		if cmd.query != nil {
			check("query", path...)
			for _, blank := range []string{"", " \t", "\u2003"} {
				check("non-blank", append(path, blank)...)
				check("non-blank", append(path, "--", blank)...)
			}
			path = append(path, "example")
		}
		check("", append(path, "-h")...)
		cmd.VisitAll(func(f *flag.Flag) {
			options++
			if !isBool(f) {
				values++
			}
			name := "--" + f.Name
			for _, opt := range []string{name, "-" + f.Name} {
				for _, blank := range []string{"", "  ", "\t\u2003"} {
					check(name+" needs a value", append(path, opt+"="+blank)...)
					if !isBool(f) {
						check(name+" needs a value", append(path, opt, blank)...)
					}
				}
				if !isBool(f) {
					check(name+" needs a value", append(path, opt)...)
					check(name+"=value", append(path, opt, "--other")...)
				}
				check("", append(path, opt, "--help")...)
				check("", append(path, opt, "-h")...)
			}
		})
		for _, child := range cmd.children {
			walk(child)
		}
	}
	walk((&app{}).commands(t.Context()))
	t.Logf("%d command paths, %d options (%d value options), %d cases", commands, options, values, cases)
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatalf("argument checks touched files: %v, %v", files, err)
	}
}

func TestArgumentBoundaries(t *testing.T) {
	isolatedHome(t)
	for _, args := range [][]string{
		{"", "messages"},
		{"backup", "  "},
		{"contacts", ""},
		{"metadata", "extra"},
		{"search", "one", "two"},
		{"sql", "SELECT", "", "1"},
		{"search", "-query"},
		{"--db", "", "--db", "valid.db", "messages"},
		{"messages", "--chat=", "--chat=valid"},
		{"backup", "push", "--recipient=first", "--recipient", " "},
		{"--db", "--", "messages"},
		{"messages", "--", "--help"},
	} {
		if err := Run(t.Context(), args, io.Discard, io.Discard); ExitCode(err) != 2 {
			t.Errorf("%q: expected usage error, got %v", args, err)
		}
	}
	for _, tc := range []struct {
		args  []string
		topic string
	}{
		{[]string{"--db", "--help", "messages"}, "messages"},
		{[]string{"--source", "search", "--db", "-h", "backup", "pull"}, "backup pull"},
		{[]string{"--sync-max-age=invalid", "backup", "-h", "init"}, "backup init"},
		{[]string{"--version", "metadata", "--help"}, "metadata"},
		{[]string{"backup", "pull", "--ref=", "--help"}, "backup pull"},
		{[]string{"search", "one", "two", "-h"}, "search"},
		{[]string{"--help", "--", "messages"}, ""},
	} {
		var out, want bytes.Buffer
		printCommandUsage(&want, tc.topic)
		if err := Run(t.Context(), tc.args, &out, io.Discard); err != nil || out.String() != want.String() {
			t.Errorf("%q: expected %q help, got %v, %q", tc.args, tc.topic, err, out.String())
		}
	}
	for _, tc := range []struct {
		args  []string
		query string
	}{
		{[]string{"search", "--", "--help"}, "--help"},
		{[]string{"--", "search", "-h"}, "-h"},
		{[]string{"sql", "--", "-- comment\nSELECT", "1"}, "-- comment\nSELECT 1"},
		{[]string{"search", "--limit=5", "launch", "--sender=alice"}, "launch"},
	} {
		a := &app{}
		cmd, help, err := a.commands(t.Context()).parse(append([]string{"--db=--help", "--sync-max-age=-1s"}, tc.args...))
		if err != nil || help || a.dbPath != "--help" || cmd.query == nil || *cmd.query != tc.query {
			t.Errorf("%q: expected literal query %q, got help=%t, err=%v", tc.args, tc.query, help, err)
		}
	}
}

func TestBlankRestoreOptionsPreserveHistory(t *testing.T) {
	root := isolatedHome(t)
	source := whatsappdb.DefaultPath()
	if source == "" {
		source = t.TempDir()
	}
	if err := os.MkdirAll(source, 0o700); err != nil {
		t.Fatal(err)
	}
	createDesktopFixture(t, source)
	for _, args := range [][]string{
		{"--db", "from.db", "import", "--source", source},
		{"backup", "init", "--repo", filepath.Join(root, "repo"), "--no-push"},
		{"--sync", "never", "--db", "from.db", "backup", "push", "--no-push"},
	} {
		if err := Run(t.Context(), args, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}

	for _, option := range []string{"--source", "--ref", "--repo", "--config", "--identity", "--remote"} {
		t.Run(option, func(t *testing.T) {
			t.Chdir(t.TempDir())
			const path = "history.db"
			st, err := store.Open(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			err = st.ReplaceAll(t.Context(), store.ImportStats{}, nil, []store.Chat{{JID: "old", Kind: "dm"}}, nil, nil, []store.Message{
				{SourcePK: 1, ChatJID: "old", MessageID: "retained-1"},
				{SourcePK: 2, ChatJID: "old", MessageID: "retained-2"},
			})
			if closeErr := st.Close(); err != nil || closeErr != nil {
				t.Fatalf("seed archive: %v, close: %v", err, closeErr)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"--db", path, "backup", "pull", option, ""}
			if option == "--source" {
				args = []string{"--db", path, "import", "--restore", option, ""}
			}
			err = Run(t.Context(), args, io.Discard, io.Discard)
			if ExitCode(err) != 2 || !strings.Contains(err.Error(), option) {
				t.Errorf("expected usage error for %s, got %v", option, err)
			}
			if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
				t.Fatalf("restore changed destination history (read error %v)", err)
			}
		})
	}
}

func TestHelpDoesNotWriteFiles(t *testing.T) {
	for _, args := range [][]string{
		{"--db", "--help", "messages"},
		{"backup", "init", "--repo", "share", "--no-push", "--config", "--help"},
	} {
		root := isolatedHome(t)
		var out bytes.Buffer
		err := Run(t.Context(), args, &out, io.Discard)
		if files, readErr := os.ReadDir(root); err != nil || readErr != nil || len(files) != 0 || !strings.Contains(out.String(), "Usage:") {
			t.Errorf("%q: %v, files %v, read error %v", args, err, files, readErr)
		}
	}
}
