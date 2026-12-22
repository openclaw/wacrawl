package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/openclaw/wacrawl/internal/store"
)

type cliError struct {
	code int
	err  error
}

func (e *cliError) Error() string { return e.err.Error() }

func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var ce *cliError
	if errors.As(err, &ce) {
		return ce.code
	}
	return 1
}

type app struct {
	stdout     io.Writer
	stderr     io.Writer
	json       bool
	version    bool
	syncFlag   string
	dbPath     string
	source     string
	syncMode   archiveSyncMode
	syncMaxAge time.Duration
}

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	a := &app{stdout: stdout, stderr: stderr}
	cmd, help, err := a.commands(ctx).parse(args)
	if err != nil {
		return usageErr(err)
	}
	if !help && a.version {
		_, _ = io.WriteString(stdout, currentVersion()+"\n")
		return nil
	}
	if !help {
		a.syncMode, err = parseArchiveSyncMode(a.syncFlag)
		if err != nil {
			return usageErr(err)
		}
	}
	if help || cmd.run == nil {
		printCommandUsage(stdout, cmd.Name())
		return nil
	}
	return cmd.run()
}

func (a *app) commands(ctx context.Context) *command {
	root := a.globalFlags()
	root.add("metadata", func() error { return a.print(controlManifest()) })
	a.addReadCommands(ctx, root)
	contacts := root.add("contacts", nil)
	contacts.subcommandErr = errors.New("contacts supports export only")
	contacts.add("export", func() error { return a.runContacts(ctx) })
	a.addMessageCommands(ctx, root)
	var query string
	sql := root.add("sql", func() error { return a.runSQL(ctx, query) })
	sql.query, sql.variadic = &query, true
	var port int
	root.add("web", func() error { return a.runWeb(ctx, port) }).IntVar(&port, "port", 0, "")
	a.addBackupCommands(ctx, root.add("backup", nil))
	return root
}

func (a *app) withStore(ctx context.Context, fn func(*store.Store) error) error {
	st, err := store.Open(ctx, a.dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	return fn(st)
}

func (a *app) withArchiveStore(ctx context.Context, fn func(*store.Store) error) error {
	return a.withStore(ctx, func(st *store.Store) error {
		if err := a.syncArchive(ctx, st); err != nil {
			return err
		}
		return fn(st)
	})
}

func defaultDBPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "wacrawl.db"
	}
	return filepath.Join(home, ".wacrawl", "wacrawl.db")
}

func usageErr(err error) error {
	return &cliError{code: 2, err: err}
}
