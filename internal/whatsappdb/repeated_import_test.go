package whatsappdb

import (
	"database/sql"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/openclaw/wacrawl/internal/store"
)

// Replay the same snapshots at the same observation times. A fresh archive per
// step would lose the revisions, deleted events and prior logins under test.
func TestRepeatedImportsMatchFullMerge(t *testing.T) {
	for seed := range uint64(24) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			source := t.TempDir()
			createFixtureDBs(t, source)
			snap, err := SnapshotPath(source)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.RemoveAll(snap.Root) }()
			open := func(name string) *store.Store {
				st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), name))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = st.Close() })
				return st
			}
			fast, full := open("fast.db"), open("full.db")
			db, err := sql.Open("sqlite", filepath.Join(snap.Root, chatDBName))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			db.SetMaxOpenConns(1)
			if _, err := db.Exec("attach database ? as contacts", filepath.Join(snap.Root, contactsDBName)); err != nil {
				t.Fatal(err)
			}
			changes := []string{
				`update ZWAMESSAGE set ZTEXT='edited' where Z_PK=1`,
				`update ZWAMESSAGE set ZTEXT='hello' where Z_PK=1`,
				`update ZWAMESSAGE set ZTEXT=null where Z_PK=2`,
				`update ZWAMESSAGE set ZSTARRED=1-ZSTARRED where Z_PK=1`,
				`update ZWAMESSAGE set ZMESSAGEDATE=ZMESSAGEDATE-86400 where Z_PK=1`,
				`update ZWAMESSAGE set ZMESSAGEDATE=null where Z_PK=2`,
				`delete from ZWAMESSAGE where Z_PK=4`,
				`insert into ZWAMESSAGE values (5,1,null,null,'late',0,610000000,'history',0,0,'111@s.whatsapp.net','','')`,
				`update ZWAMESSAGE set ZSTANZAID='reaction', ZTEXT='👍', ZMESSAGETYPE=14 where Z_PK=3;
update ZWAMEDIAITEM set ZTITLE='group-image' where Z_PK=1`,
				`update ZWAMESSAGE set ZSTANZAID='revoked', ZTEXT='222@lid', ZMESSAGETYPE=14 where Z_PK=3;
update ZWAMEDIAITEM set ZTITLE='reaction' where Z_PK=1`,
				`update ZWACHATSESSION set ZREMOVED=1 where Z_PK=2`,
				`update ZWACHATSESSION set ZREMOVED=0, ZLASTMESSAGEDATE=900000000 where Z_PK=2`,
				`update ZWACHATSESSION set ZPARTNERNAME='Renamed group' where Z_PK=2`,
				`update ZWAGROUPMEMBER set ZCONTACTNAME='New member name', ZISACTIVE=0`,
				`update contacts.ZWAADDRESSBOOKCONTACT set ZFULLNAME='Robert', ZLID='333' where ZWHATSAPPID='111@s.whatsapp.net'`,
				`update ZWAMESSAGE set ZMESSAGETYPE=1, ZMEDIAITEM=2 where Z_PK=1;
insert into ZWAMEDIAITEM values (2,1,'Media/late.jpg','','late photo','',42)`,
				`update Z_METADATA set Z_UUID='another-store'; update ZWAMESSAGE set ZSTANZAID='reused' where Z_PK=2`,
				`update Z_METADATA set Z_UUID='fixture-account-a'`,
			}
			rng := rand.New(rand.NewPCG(seed, 175)) // #nosec G404 -- reproducible fixture order.
			compareDesktopMerges(t, snap, fast, full, 0)
			for step, index := range rng.Perm(len(changes)) {
				t.Logf("step %d: %s", step+1, changes[index])
				mustExec(t, db, changes[index])
				compareDesktopMerges(t, snap, fast, full, step+1)
			}
			compareDesktopMerges(t, snap, fast, full, len(changes)+1)
		})
	}
}

func compareDesktopMerges(t *testing.T, snap Snapshot, fast, full *store.Store, step int) {
	t.Helper()
	ctx := t.Context()
	data, err := Extract(ctx, snap)
	if err != nil {
		t.Fatal(err)
	}
	merge := func(st *store.Store) store.SnapshotData {
		t.Helper()
		stats := store.ImportStats{
			SourcePath: snap.SourcePath, SourceIdentity: snap.SourcePath, Full: st == full,
			SourceStoreIdentity: data.SourceStoreIdentity, AccountIdentity: data.AccountIdentity,
			Messages: len(data.Messages), Contacts: len(data.Contacts), FinishedAt: time.Unix(1800000000+int64(step), 0).UTC(),
		}
		if err := st.MergeAll(ctx, stats, slices.Clone(data.Contacts), slices.Clone(data.Chats), slices.Clone(data.Groups), slices.Clone(data.Participants), slices.Clone(data.Messages)); err != nil {
			t.Fatalf("full=%t: %v", stats.Full, err)
		}
		out, err := st.ExportAll(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := out.Validate(); err != nil {
			t.Fatal(err)
		}
		mustExec(t, st.DB(), `insert into messages_fts(messages_fts) values('integrity-check')`)
		return out
	}
	got, want := merge(fast), merge(full)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("step %d: archive exports differ\ngot %+v\nwant %+v", step, got, want)
	}
	for _, query := range []string{
		`select json_group_array(json_array(rowid,event_id) order by rowid) from messages`,
		`select json_group_array(json_array(rowid,text,chat,sender,media) order by rowid) from messages_fts`,
		`select json_group_array(json_array(key,value,updated_at) order by key) from sync_state`,
		`select json_group_array(json_array(name,seq) order by name) from sqlite_sequence`,
	} {
		read := func(st *store.Store) string {
			t.Helper()
			var rows string
			if err := st.DB().QueryRowContext(ctx, query).Scan(&rows); err != nil {
				t.Fatal(err)
			}
			return rows
		}
		if got, want := read(fast), read(full); got != want {
			t.Fatalf("step %d: %s\ngot %s\nwant %s", step, query, got, want)
		}
	}
}
