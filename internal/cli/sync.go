package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/openclaw/crawlkit/cache"
	"github.com/openclaw/wacrawl/internal/store"
	"github.com/openclaw/wacrawl/internal/whatsappdb"
)

type archiveSyncMode string

const (
	archiveSyncAuto   archiveSyncMode = "auto"
	archiveSyncAlways archiveSyncMode = "always"
	archiveSyncNever  archiveSyncMode = "never"
)

func parseArchiveSyncMode(value string) (archiveSyncMode, error) {
	mode := archiveSyncMode(strings.TrimSpace(value))
	switch mode {
	case archiveSyncAuto, archiveSyncAlways, archiveSyncNever:
		return mode, nil
	default:
		return "", fmt.Errorf("--sync must be one of auto, always, never")
	}
}

func (a *app) syncArchive(ctx context.Context, st *store.Store) error {
	if a.syncMode == archiveSyncNever {
		return nil
	}

	var status store.Status
	if a.syncMode == archiveSyncAuto {
		if !archiveNeedsSyncCheck(st.LastImportAt(ctx), a.syncMaxAge) {
			return nil
		}
		var err error
		status, err = st.Status(ctx)
		if err != nil {
			return err
		}
	}

	source, err := whatsappdb.Discover(ctx, a.source)
	if err != nil {
		if a.syncMode == archiveSyncAuto && status.Messages > 0 {
			a.warnSync("source check failed; using existing archive: %v", err)
			return nil
		}
		return err
	}
	if !source.Available {
		if a.syncMode == archiveSyncAlways {
			return fmt.Errorf("WhatsApp Desktop source unavailable: %s", source.Path)
		}
		if status.Messages > 0 {
			a.warnSync("WhatsApp Desktop source unavailable; using existing archive")
		}
		return nil
	}
	if a.syncMode == archiveSyncAuto && !sourceAheadOfArchive(source, status) {
		return nil
	}

	a.warnSync("syncing WhatsApp Desktop snapshot")
	_, err = whatsappdb.Import(ctx, st, a.source)
	return err
}

func archiveNeedsSyncCheck(lastImport time.Time, maxAge time.Duration) bool {
	if lastImport.IsZero() {
		return true
	}
	if maxAge < 0 {
		return false
	}
	return time.Since(lastImport) >= maxAge
}

func sourceAheadOfArchive(source whatsappdb.Source, status store.Status) bool {
	if status.LastImportAt.IsZero() {
		return true
	}
	lastMessages := status.LastSourceMessages
	if !status.SourceMessagesKnown {
		lastMessages = status.Messages + status.DeletedMessages
	}
	if source.MessageRowsKnown && source.MessageRows != lastMessages {
		return true
	}
	lastContacts := status.LastSourceContacts
	if !status.SourceContactsKnown {
		lastContacts = status.Contacts + status.DeletedContacts
	}
	if source.ContactRowsKnown && source.ContactRows != lastContacts {
		return true
	}
	snapshotAt := status.LastSourceSnapshot
	if snapshotAt.IsZero() {
		snapshotAt = status.LastImportAt
	}
	if cache.SQLiteModifiedAfter(source.ContactsDB, snapshotAt) || cache.SQLiteModifiedAfter(source.ChatDB, snapshotAt) {
		return true
	}
	if strings.TrimSpace(source.NewestMessage) == "" {
		return false
	}
	sourceNewest, err := time.Parse(time.RFC3339, source.NewestMessage)
	if err != nil {
		return false
	}
	watermark := status.LastSourceNewest
	if watermark.IsZero() {
		watermark = status.NewestObserved
	}
	return sourceNewest.After(watermark)
}

func (a *app) warnSync(format string, args ...any) {
	if a.stderr == nil {
		return
	}
	_, _ = fmt.Fprintf(a.stderr, "sync: "+format+"\n", args...)
}
