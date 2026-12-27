package whatsappdb

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/openclaw/wacrawl/internal/store"
)

func TestQuotedStanzaID(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"\x2a\x03A12", "A12"},
		{"\x08\x80\x01\x2a\x03A12\x32\x05a@lid\x9a\x01\x05\x2a\x03B34", "A12"},
		{"\x9a\x01\x05\x2a\x03B34", ""},
		{"\x2a\x03A12\x2a\x03B34", ""},
		{"\x2a\x03A12\x80", ""},
		{"\x2a\x03A12\x39", ""},
		{"\x2a\x03A12\x3d", ""},
		{"\x2a\x03A12\x08\x80", ""},
		{"\x2a\x03A\x00B", ""},
		{"\x2a\x03A1", ""},
		{"\x28\x05", ""},
		{"\x2a\xff\xff\xff\xff\xff\xff\xff\xff\xff\x01", ""},
	} {
		if got := quotedStanzaID([]byte(tc.in)); got != tc.want {
			t.Errorf("%x: got %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestReplySnapshot(t *testing.T) {
	src := t.TempDir()
	createFixtureDBs(t, src)
	db, err := sql.Open("sqlite", filepath.Join(src, chatDBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	mustExec(t, db, `alter table ZWAMEDIAITEM add column ZMETADATA blob;
        insert into ZWAMEDIAITEM (Z_PK,ZMESSAGE,ZMETADATA) values (2,1,x'2a06646d2d6f7574'),(3,2,x'2a036278');
        update ZWAMEDIAITEM set ZMETADATA=x'2a02646d' where Z_PK=1;
        update ZWAMESSAGE set ZMEDIAITEM=1,ZMESSAGETYPE=14 where Z_PK=4`)
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "isolated.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	for i := range 2 {
		if i == 1 {
			mustExec(t, db, "update ZWAMEDIAITEM set ZMETADATA=null where Z_PK=2")
		}
		if _, err := Import(t.Context(), st, src); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := st.ExportAll(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Messages) != 4 {
		t.Fatal("message count")
	}
	for _, m := range snapshot.Messages {
		want := map[int64]string{1: "dm-out", 3: "dm"}[m.SourceRowPK]
		if m.ReplyToMessageID != want {
			t.Errorf("row %d: got %q want %q", m.SourceRowPK, m.ReplyToMessageID, want)
		}
	}
	var n int
	if err := st.DB().QueryRow("select count(*) from message_replies where resolution='resolved' and parent_ts<>reply_ts").Scan(&n); err != nil || n != 1 {
		t.Fatalf("resolved %d: %v", n, err)
	}
}
