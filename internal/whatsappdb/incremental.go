package whatsappdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"time"

	"github.com/openclaw/wacrawl/internal/store"
)

// The cursor lives in the same transaction as the archive merge. A different
// importer clears it. The snapshot timestamp also invalidates stale cursors
// after a downgrade or archive replacement.
type desktopCursor struct {
	Store, Account, Path string
	High                 int64
	Count                int
	Reconciled, Snapshot time.Time
}

func extractForImport(ctx context.Context, st *store.Store, snap Snapshot, opts ImportOptions, stats *store.ImportStats) (Data, error) {
	if !opts.Incremental && !opts.CopyMedia && !opts.Full {
		return Extract(ctx, snap)
	}
	path := filepath.Join(snap.Root, chatDBName)
	db, closeDB, err := openReadOnly(path)
	if err != nil {
		return Data{}, err
	}
	defer closeDB()
	var high int64
	var count int
	if err := db.QueryRowContext(ctx, "select coalesce(max(Z_PK),0) from ZWAMESSAGE").Scan(&high); err != nil {
		return Data{}, err
	}
	if err := db.QueryRowContext(ctx, "select count(*) from ZWAMESSAGE").Scan(&count); err != nil {
		return Data{}, err
	}
	current := desktopCursor{Path: stats.SourceIdentity, High: high, Count: count, Snapshot: stats.SourceSnapshotAt, Reconciled: stats.SourceSnapshotAt}
	floor := int64(math.MinInt64)
	if opts.Incremental && !opts.CopyMedia && high > 0 {
		previous, err := previousCursor(ctx, st, current)
		if err != nil {
			return Data{}, err
		}
		if previous.High > 0 {
			floor, err = windowStart(ctx, db, previous, current)
			if err != nil {
				return Data{}, err
			}
			if floor > 0 {
				stats.BaseSnapshot = previous.Snapshot
				current.Reconciled = previous.Reconciled
				current.Store = previous.Store
				current.Account = previous.Account
			}
		}
	}
	data, err := extractWindow(ctx, snap, floor)
	if err != nil {
		return Data{}, err
	}
	if floor > 0 && (data.SourceStoreIdentity != current.Store || data.AccountIdentity != current.Account) {
		floor = math.MinInt64
		stats.BaseSnapshot = time.Time{}
		current.Reconciled = current.Snapshot
		data, err = Extract(ctx, snap)
		if err != nil {
			return Data{}, err
		}
	}
	if floor > 0 {
		stats.Incremental = true
		var newest sql.NullFloat64
		if err := db.QueryRowContext(ctx, `select count(*),max(m.ZMESSAGEDATE) from ZWAMESSAGE m join ZWACHATSESSION c on c.Z_PK=m.ZCHATSESSION where c.ZCONTACTJID<>'' and m.ZSTANZAID<>''`).Scan(&stats.Messages, &newest); err != nil {
			return Data{}, err
		}
		stats.SourceNewestMessage = appleNullTime(newest)
	}
	current.Store, current.Account = data.SourceStoreIdentity, data.AccountIdentity
	encoded, err := json.Marshal(current)
	stats.Checkpoint = string(encoded)
	return data, err
}

func previousCursor(ctx context.Context, st *store.Store, current desktopCursor) (desktopCursor, error) {
	var raw, stamp string
	err := st.DB().QueryRowContext(ctx, `select c.value,s.value from sync_state c
        join sync_state s on s.key='source_snapshot_at' where c.key='desktop_cursor_v1'`).Scan(&raw, &stamp)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return desktopCursor{}, err
	}
	var prev desktopCursor
	// An unreadable cursor is recoverable by scanning the entire snapshot.
	if json.Unmarshal([]byte(raw), &prev) != nil {
		return desktopCursor{}, nil //nolint:nilerr // Corrupt metadata triggers a full import.
	}
	if prev.Snapshot.UTC().Format(time.RFC3339Nano) != stamp ||
		prev.Path != current.Path || prev.Store == "" || prev.Account == "" || prev.High <= 0 || prev.High > current.High ||
		prev.Count <= 0 || prev.Count > current.Count || prev.Snapshot.After(current.Snapshot) || prev.Reconciled.After(prev.Snapshot) ||
		current.Snapshot.Sub(prev.Reconciled) >= 24*time.Hour {
		return desktopCursor{}, nil
	}
	return prev, nil
}

func windowStart(ctx context.Context, db *sql.DB, prev, current desktopCursor) (int64, error) {
	var added int
	if err := db.QueryRowContext(ctx, "select count(*) from ZWAMESSAGE where Z_PK>?", prev.High).Scan(&added); err != nil {
		return 0, err
	}
	if current.Count-prev.Count != added {
		return math.MinInt64, nil
	}
	// Use row offsets so gaps in the primary keys do not shrink the overlap.
	var floor int64
	err := db.QueryRowContext(ctx, `select Z_PK from ZWAMESSAGE where Z_PK<=? order by Z_PK desc limit 1 offset 999`, prev.High).Scan(&floor)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && floor <= 0) {
		return math.MinInt64, nil
	}
	return floor, err
}
