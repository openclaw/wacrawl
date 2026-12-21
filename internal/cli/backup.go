package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/openclaw/wacrawl/internal/backup"
	"github.com/openclaw/wacrawl/internal/store"
)

func (a *app) runBackup(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		printCommandUsage(a.stdout, "backup")
		return nil
	}
	if args[0] == "help" {
		if len(args) == 1 {
			printCommandUsage(a.stdout, "backup")
			return nil
		}
		if printCommandUsage(a.stdout, append([]string{"backup"}, args[1:]...)...) {
			return nil
		}
		return usageErr(fmt.Errorf("unknown backup help topic %q", strings.Join(args[1:], " ")))
	}
	command := args[0]
	fs := commandFlags("backup " + command)
	var opts backup.Options
	fs.StringVar(&opts.ConfigPath, "config", backup.DefaultConfigPath(), "")
	fs.StringVar(&opts.Repo, "repo", "", "")
	fs.StringVar(&opts.Remote, "remote", "", "")
	fs.StringVar(&opts.Identity, "identity", "", "")
	fs.Func("recipient", "", func(value string) error {
		opts.Recipients = append(opts.Recipients, value)
		return nil
	})
	noPush := fs.Bool("no-push", false, "")
	var run func(context.Context, backup.Options) error
	switch command {
	case "init":
		run = a.runBackupInit
	case "status":
		run = a.runBackupStatus
	case "push":
		run = a.runBackupPush
		fs.StringVar(&opts.Tag, "tag", "", "")
		fs.BoolVar(&opts.NoMedia, "no-media", false, "")
	case "pull":
		run = a.runBackupPull
		fs.StringVar(&opts.Ref, "ref", "", "")
		fs.BoolVar(&opts.NoMedia, "no-media", false, "")
	case "snapshots":
		run = a.runBackupSnapshots
		fs.IntVar(&opts.Limit, "limit", 20, "")
	default:
		return usageErr(fmt.Errorf("unknown backup command %q", command))
	}
	if ok, err := a.parseFlags(fs, args[1:]); !ok {
		return err
	}
	if command == "init" || command == "push" {
		opts.Push = !*noPush
		opts.ArchivePath, opts.SourcePath = a.dbPath, a.source
	}
	return run(ctx, opts)
}

func (a *app) runBackupInit(ctx context.Context, opts backup.Options) error {
	cfg, recipient, err := backup.Init(ctx, opts)
	if err != nil {
		return err
	}
	hasRemote, err := backup.HasRemote(ctx, cfg)
	if err != nil {
		return err
	}
	if a.json {
		return a.print(map[string]any{"repo": cfg.Repo, "remote": cfg.Remote, "identity": cfg.Identity, "recipient": recipient, "pushed": opts.Push && hasRemote})
	}
	_, err = fmt.Fprintf(a.stdout, "repo=%s\nremote=%s\nidentity=%s\nrecipient=%s\npushed=%t\n", cfg.Repo, cfg.Remote, cfg.Identity, recipient, opts.Push && hasRemote)
	return err
}

func (a *app) runBackupPush(ctx context.Context, opts backup.Options) error {
	if err := backup.ValidateWriteOptions(opts); err != nil {
		return err
	}
	return a.withArchiveStore(ctx, func(st *store.Store) error {
		result, err := backup.Push(ctx, st, opts)
		if err != nil {
			return err
		}
		return a.print(result)
	})
}

func (a *app) runBackupPull(ctx context.Context, opts backup.Options) error {
	return a.withStore(ctx, func(st *store.Store) error {
		result, err := backup.Pull(ctx, st, opts)
		if err != nil {
			return err
		}
		return a.print(result)
	})
}

func (a *app) runBackupSnapshots(ctx context.Context, opts backup.Options) error {
	if opts.Limit < 1 {
		return usageErr(errors.New("backup snapshots --limit must be greater than zero"))
	}
	snapshots, repo, err := backup.Snapshots(ctx, opts)
	if err != nil {
		return err
	}
	if a.json {
		return a.print(map[string]any{"repo": repo, "snapshots": snapshots})
	}
	return a.print(snapshots)
}

func (a *app) runBackupStatus(ctx context.Context, opts backup.Options) error {
	manifest, repo, err := backup.Status(ctx, opts)
	if err != nil {
		return err
	}
	if a.json {
		return a.print(map[string]any{"repo": repo, "manifest": manifest})
	}
	if err := a.print(manifest); err != nil {
		return err
	}
	_, err = fmt.Fprintf(a.stdout, "repo=%s\n", repo)
	return err
}
