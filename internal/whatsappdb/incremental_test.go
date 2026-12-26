package whatsappdb

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/wacrawl/internal/store"
)

func TestIncrementalWindow(t *testing.T) {
	source := t.TempDir()
	createFixtureDBs(t, source)
	db, err := sql.Open("sqlite", filepath.Join(source, chatDBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	mustExec(t, db, `with recursive seq(n) as (values(5) union all select n+1 from seq where n<1100)
    insert into ZWAMESSAGE select n,1,null,null,'test-'||n,0,700000000+n,'sample',0,0,'111@s.whatsapp.net','','Bob' from seq`)
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "isolated.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	run := func(wantDelta bool, read, total int) {
		t.Helper()
		stats, err := ImportWithOptions(t.Context(), st, ImportOptions{SourcePath: source, Incremental: true})
		if err != nil {
			t.Fatal(err)
		}
		if stats.Incremental != wantDelta || stats.MessagesRead != read || stats.Messages != total {
			t.Fatalf("delta=%t read=%d total=%d", stats.Incremental, stats.MessagesRead, stats.Messages)
		}
	}
	run(false, 1100, 1100)
	mustExec(t, db, `insert into ZWAMESSAGE values (1200,1,null,null,'late',0,690000000,'backdated',0,0,'111@s.whatsapp.net','','Bob');
    update ZWAMESSAGE set ZTEXT='edited' where Z_PK=1099;
    update ZWAMESSAGE set ZTEXT='old edit' where Z_PK=1`)
	run(true, 1001, 1101)
	check := func(want int) {
		t.Helper()
		var n int
		if err := st.DB().QueryRow("select count(*) from messages where text in ('backdated','edited','old edit')").Scan(&n); err != nil || n != want {
			t.Fatalf("found %d, want %d, err %v", n, want, err)
		}
	}
	check(2)
	run(true, 1000, 1101)
	mustExec(t, st.DB(), `update sync_state set value=json_set(value,'$.Reconciled','2000-01-01T00:00:00Z') where key='desktop_cursor_v1'`)
	run(false, 1101, 1101)
	check(3)
	run(true, 1000, 1101)
	mustExec(t, db, "delete from ZWAMESSAGE where Z_PK=1200")
	run(false, 1100, 1100)
	check(3) // archive retains evicted history
	mustExec(t, db, "update Z_METADATA set Z_UUID='another-store'")
	run(false, 1100, 1100)
	mustExec(t, st.DB(), "update sync_state set value='invalid' where key='desktop_cursor_v1'")
	run(false, 1100, 1100)
	run(true, 1000, 1100)
	stats, err := ImportWithOptions(t.Context(), st, ImportOptions{SourcePath: source, Incremental: true, CopyMedia: true})
	if err != nil || stats.Incremental || stats.MessagesRead != 1100 {
		t.Fatalf("media scan: %v %+v", err, stats)
	}
	run(true, 1000, 1100)
	if err := st.MergeAll(t.Context(), store.ImportStats{Incremental: true, BaseSnapshot: stats.SourceSnapshotAt}, nil, nil, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "archive changed") {
		t.Fatalf("stale import: %v", err)
	}
	run(true, 1000, 1100)
}

func TestIncrementalOptions(t *testing.T) {
	for _, o := range []ImportOptions{{Full: true}, {Restore: true}, {AdoptSource: true}} {
		o.Incremental = true
		if o.Validate() == nil {
			t.Fatal("accepted conflicting options")
		}
	}
}

func BenchmarkDesktopWindow(b *testing.B) {
	source := b.TempDir()
	createFixtureDBs(b, source)
	db, err := sql.Open("sqlite", filepath.Join(source, chatDBName))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	mustExec(b, db, `with recursive seq(n) as (values(5) union all select n+1 from seq where n<10000)
    insert into ZWAMESSAGE select n,1,null,null,'sample-'||n,0,700000000+n,'sample',0,0,'111@s.whatsapp.net','','Bob' from seq`)
	for _, delta := range []bool{false, true} {
		name := "regular"
		if delta {
			name = "incremental"
		}
		b.Run(name, func(b *testing.B) {
			st, err := store.Open(b.Context(), filepath.Join(b.TempDir(), "bench.db"))
			if err != nil {
				b.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			opts := ImportOptions{SourcePath: source, Incremental: delta}
			if _, err := ImportWithOptions(b.Context(), st, opts); err != nil {
				b.Fatal(err)
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				mustExec(b, db, `insert into ZWAMESSAGE select max(Z_PK)+1,1,null,null,'new-'||max(Z_PK),0,700000001+max(Z_PK),'sample',0,0,'111@s.whatsapp.net','','Bob' from ZWAMESSAGE`)
				b.StartTimer()
				stats, err := ImportWithOptions(b.Context(), st, opts)
				if err != nil {
					b.Fatal(err)
				}
				if stats.Incremental != delta {
					b.Fatal("unexpected import mode")
				}
				b.ReportMetric(float64(stats.MessagesRead), "rows/op")
			}
		})
	}
}
