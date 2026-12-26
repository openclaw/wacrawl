package cli

import (
	"context"

	"github.com/openclaw/wacrawl/internal/store"
	"github.com/openclaw/wacrawl/internal/whatsappdb"
)

func (a *app) addReadCommands(ctx context.Context, root *command) {
	root.add("status", func() error { return a.runStatus(ctx) })
	root.add("doctor", func() error { return a.runDoctor(ctx) }).StringVar(&a.source, "source", "", "")
	for _, name := range []string{"import", "sync"} {
		var opts whatsappdb.ImportOptions
		cmd := root.add(name, func() error {
			opts.SourcePath = a.source
			return a.runImport(ctx, opts)
		})
		cmd.StringVar(&a.source, "source", "", "")
		cmd.BoolVar(&opts.CopyMedia, "copy-media", false, "")
		cmd.BoolVar(&opts.Incremental, "incremental", false, "")
		cmd.BoolVar(&opts.Full, "full", false, "")
		cmd.BoolVar(&opts.Restore, "restore", false, "")
		cmd.BoolVar(&opts.AdoptSource, "adopt-source", false, "")
	}
	for _, name := range []string{"chats", "unread"} {
		var limit int
		unread := name == "unread"
		cmd := root.add(name, func() error { return a.runChats(ctx, limit, unread) })
		cmd.IntVar(&limit, "limit", 50, "")
		if !unread {
			cmd.BoolVar(&unread, "unread", false, "")
		}
	}
}

func (a *app) runStatus(ctx context.Context) error {
	return a.withArchiveStore(ctx, func(st *store.Store) error {
		status, err := st.Status(ctx)
		if err != nil {
			return err
		}
		return a.print(status)
	})
}

func (a *app) runDoctor(ctx context.Context) error {
	src, err := whatsappdb.Discover(ctx, a.source)
	if err != nil {
		return err
	}
	return a.print(map[string]any{
		"desktop":  src,
		"db_path":  a.dbPath,
		"readonly": true,
	})
}

func (a *app) runImport(ctx context.Context, opts whatsappdb.ImportOptions) error {
	if err := opts.Validate(); err != nil {
		return usageErr(err)
	}
	return a.withStore(ctx, func(st *store.Store) error {
		// Only this command owns the connection until close. Keep temporary
		// statement journals off disk here, leaving large backup sorts alone.
		if _, err := st.DB().ExecContext(ctx, "pragma temp_store=MEMORY"); err != nil {
			return err
		}
		stats, err := whatsappdb.ImportWithOptions(ctx, st, opts)
		if err != nil {
			return err
		}
		return a.print(stats)
	})
}

func (a *app) runChats(ctx context.Context, limit int, unread bool) error {
	return a.withArchiveStore(ctx, func(st *store.Store) error {
		list := st.ListChats
		if unread {
			list = st.ListUnreadChats
		}
		chats, err := list(ctx, limit)
		if err != nil {
			return err
		}
		return a.print(chats)
	})
}
