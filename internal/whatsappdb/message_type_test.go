package whatsappdb

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/wacrawl/internal/store"
)

func TestContactAndLocationClassificationAcrossReimport(t *testing.T) {
	ctx := context.Background()
	source := t.TempDir()
	createFixtureDBs(t, source)
	db, err := sql.Open("sqlite", filepath.Join(source, chatDBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	mustExec(t, db, `update ZWAMESSAGE set ZMESSAGETYPE=4 where Z_PK=1;
update ZWAMESSAGE set ZMESSAGETYPE=5 where Z_PK=2;`)
	archive, err := store.Open(ctx, filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = archive.Close() }()
	if _, err := Import(ctx, archive, source); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		pk   int64
		want string
	}{{1, "contact"}, {2, "location"}} {
		message, err := archive.MessageBySourcePK(ctx, tc.pk)
		if err != nil || message.MessageType != tc.want {
			t.Fatalf("message %d: type=%q, want=%q, err=%v", tc.pk, message.MessageType, tc.want, err)
		}
	}
	// Recreate only the old derived labels, preserving the real source payload.
	mustExec(t, archive.DB(), `update messages set message_type=case raw_type when 4 then 'location' when 5 then 'contact' end where raw_type in (4,5);`)
	before, err := archive.MessageBySourcePK(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := Import(ctx, archive, source); err != nil {
			t.Fatal(err)
		}
	}
	after, err := archive.MessageBySourcePK(ctx, 1)
	if err != nil || after.EventID != before.EventID || after.MessageType != "contact" {
		t.Fatalf("corrected message=%+v, err=%v", after, err)
	}
	var revisions int
	if err := archive.DB().QueryRowContext(ctx, `select count(*) from message_revisions`).Scan(&revisions); err != nil {
		t.Fatal(err)
	}
	if revisions != 0 {
		t.Fatalf("label correction created %d revisions", revisions)
	}
	mustExec(t, archive.DB(), `update messages set message_type='location' where source_pk=1;`)
	mustExec(t, db, `update ZWAMESSAGE set ZTEXT='edited contact' where Z_PK=1;`)
	if _, err := Import(ctx, archive, source); err != nil {
		t.Fatal(err)
	}
	var reason, payload string
	if err := archive.DB().QueryRowContext(ctx, `select reason,payload_json from message_revisions where event_id=?`, before.EventID).Scan(&reason, &payload); err != nil {
		t.Fatal(err)
	}
	if reason != "whatsapp_edit" || !strings.Contains(payload, `"message_type":"location"`) {
		t.Fatalf("real edit lost: reason=%q payload=%q", reason, payload)
	}
	results, err := archive.Search(ctx, store.MessageFilter{Query: "edited", Limit: 10})
	if err != nil || len(results) != 1 || results[0].MessageType != "contact" {
		t.Fatalf("search results=%+v, err=%v", results, err)
	}
}
