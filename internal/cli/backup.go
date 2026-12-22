package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/openclaw/wacrawl/internal/backup"
	"github.com/openclaw/wacrawl/internal/store"
)

func (a *app) addBackupCommands(ctx context.Context, parent *command) {
	for name, run := range map[string]func(context.Context, backup.Options) error{
		"init":      a.runBackupInit,
		"status":    a.runBackupStatus,
		"push":      a.runBackupPush,
		"pull":      a.runBackupPull,
		"snapshots": a.runBackupSnapshots,
	} {
		var opts backup.Options
		var noPush bool
		cmd := parent.add(name, func() error {
			if name == "init" || name == "push" {
				opts.Push = !noPush
				opts.ArchivePath, opts.SourcePath = a.dbPath, a.source
			}
			return run(ctx, opts)
		})
		cmd.StringVar(&opts.ConfigPath, "config", backup.DefaultConfigPath(), "")
		cmd.StringVar(&opts.Repo, "repo", "", "")
		cmd.StringVar(&opts.Remote, "remote", "", "")
		cmd.StringVar(&opts.Identity, "identity", "", "")
		cmd.Func("recipient", "", func(value string) error {
			opts.Recipients = append(opts.Recipients, value)
			return nil
		})
		cmd.BoolVar(&noPush, "no-push", false, "")
		if name == "push" {
			cmd.StringVar(&opts.Tag, "tag", "", "")
		}
		if name == "pull" {
			cmd.StringVar(&opts.Ref, "ref", "", "")
		}
		if name == "push" || name == "pull" {
			cmd.BoolVar(&opts.NoMedia, "no-media", false, "")
		}
		if name == "snapshots" {
			cmd.IntVar(&opts.Limit, "limit", 20, "")
		}
	}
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
