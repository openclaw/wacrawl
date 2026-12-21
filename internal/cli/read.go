package cli

import (
	"context"
	"errors"

	"github.com/openclaw/wacrawl/internal/store"
	"github.com/openclaw/wacrawl/internal/whatsappdb"
)

func (a *app) runStatus(ctx context.Context, args []string) error {
	if ok, err := a.parseFlags(commandFlags("status"), args); !ok {
		return err
	}
	return a.withArchiveStore(ctx, func(st *store.Store) error {
		status, err := st.Status(ctx)
		if err != nil {
			return err
		}
		return a.print(status)
	})
}

func (a *app) runDoctor(ctx context.Context, args []string) error {
	fs := commandFlags("doctor")
	source := fs.String("source", a.source, "")
	if ok, err := a.parseFlags(fs, args); !ok {
		return err
	}
	src, err := whatsappdb.Discover(ctx, *source)
	if err != nil {
		return err
	}
	return a.print(map[string]any{
		"desktop":  src,
		"db_path":  a.dbPath,
		"readonly": true,
	})
}

func (a *app) runImport(ctx context.Context, command string, args []string) error {
	fs := commandFlags(command)
	var opts whatsappdb.ImportOptions
	fs.StringVar(&opts.SourcePath, "source", a.source, "")
	fs.BoolVar(&opts.CopyMedia, "copy-media", false, "")
	fs.BoolVar(&opts.Restore, "restore", false, "")
	fs.BoolVar(&opts.AdoptSource, "adopt-source", false, "")
	if ok, err := a.parseFlags(fs, args); !ok {
		return err
	}
	if opts.Restore && opts.AdoptSource {
		return usageErr(errors.New("--restore and --adopt-source are mutually exclusive"))
	}
	return a.withStore(ctx, func(st *store.Store) error {
		stats, err := whatsappdb.ImportWithOptions(ctx, st, opts)
		if err != nil {
			return err
		}
		return a.print(stats)
	})
}

func (a *app) runChats(ctx context.Context, command string, args []string) error {
	fs := commandFlags(command)
	limit := fs.Int("limit", 50, "")
	unread := command == "unread"
	if !unread {
		fs.BoolVar(&unread, "unread", false, "")
	}
	if ok, err := a.parseFlags(fs, args); !ok {
		return err
	}
	return a.withArchiveStore(ctx, func(st *store.Store) error {
		list := st.ListChats
		if unread {
			list = st.ListUnreadChats
		}
		chats, err := list(ctx, *limit)
		if err != nil {
			return err
		}
		return a.print(chats)
	})
}
