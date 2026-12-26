package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestReplyResolution(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "fixture.db")
	st, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	// Emulate a schema-5 archive without the column, view or reply index.
	if _, err := st.DB().Exec(`drop view message_replies; drop view message_reactions; drop view message_targets; drop index idx_messages_replies; alter table messages drop column reply_to_msg_id; pragma user_version=5`); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	now := time.Unix(1700000000, 0).UTC()
	reply := Message{SourcePK: 1, ChatJID: "room", MessageID: "reply", Text: "responding", ReplyToMessageID: "parent", Timestamp: now}
	parent := Message{SourcePK: 2, ChatJID: "room", MessageID: "parent", Text: "original", Timestamp: now.Add(-time.Minute)}
	elsewhere := parent
	elsewhere.SourcePK, elsewhere.ChatJID = 3, "other"
	reaction := parent
	reaction.SourcePK, reaction.RawType = 4, 14
	merge := func(messages ...Message) {
		t.Helper()
		if err := st.MergeAll(ctx, reloginStats("desktop"), nil, nil, nil, nil, messages); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		var resolution string
		var id sql.NullString
		var ts sql.NullInt64
		err := st.DB().QueryRowContext(ctx, `select resolution,parent_event_id,parent_ts from message_replies where chat_jid='room' and reply_ts=?`, now.Unix()).Scan(&resolution, &id, &ts)
		if err != nil || resolution != want || id.Valid != (want == "resolved") || ts.Valid != id.Valid {
			t.Fatalf("%v %v %s, want %s: %v", id, ts, resolution, want, err)
		}
		if id.Valid && (id.String == "" || ts.Int64 != parent.Timestamp.Unix()) {
			t.Fatal("unexpected reply target")
		}
	}
	merge(reply, elsewhere, reaction)
	check("missing")
	merge(parent)
	check("resolved")
	matches, err := st.Search(ctx, MessageFilter{Query: "responding"})
	if err != nil || len(matches) != 1 || matches[0].ReplyToMessageID != "parent" {
		t.Fatalf("reply search: %v", err)
	}
	if _, err := st.DB().Exec("update messages set deleted_at=1 where source_row_pk=2"); err != nil {
		t.Fatal(err)
	}
	check("deleted")
	other := parent
	other.SourcePK = 5
	merge(other)
	check("ambiguous")
	if _, err := st.DB().Exec("update messages set deleted_at=1 where source_row_pk=1"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := st.DB().QueryRow("select count(*) from message_replies").Scan(&count); err != nil || count != 0 {
		t.Fatalf("deleted reply visible: %v", err)
	}
}

func TestReactionTargetsAndQuoteHistory(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "timeline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	now := time.Unix(1700000000, 0).UTC()
	merge := func(ms ...Message) {
		t.Helper()
		if err := st.MergeAll(ctx, reloginStats("desktop"), nil, nil, nil, nil, ms); err != nil {
			t.Fatal(err)
		}
	}
	parent := Message{SourcePK: 1, ChatJID: "chat", MessageID: "original", Timestamp: now, Text: "first"}
	reply := Message{SourcePK: 2, ChatJID: "chat", MessageID: "reply", Timestamp: now.Add(time.Minute), Text: "second"}
	reaction := Message{SourcePK: 3, ChatJID: "chat", MessageID: "reaction", Timestamp: now.Add(2 * time.Minute), Text: "👍", RawType: 14, MediaTitle: "reply", FromMe: true}
	missing := reaction
	missing.SourcePK, missing.MessageID, missing.MediaTitle, missing.Text = 4, "event2", "missing", "missing"
	merge(parent, reply, reaction, missing)
	reply.ReplyToMessageID = "original"
	merge(reply)
	var n int
	if err := st.DB().QueryRow("select count(*) from message_revisions").Scan(&n); err != nil || n != 0 {
		t.Fatalf("quote backfill created an edit: %d %v", n, err)
	}
	reply.Text = "edited"
	merge(reply)
	var id string
	if err := st.DB().QueryRow("select json_extract(payload_json,'$.reply_to_message_id') from message_revisions").Scan(&id); err != nil || id != "original" {
		t.Fatalf("revision lost quoted ID: %v", err)
	}
	if err := st.DB().QueryRow(`select count(*) from message_reactions
 where (resolution='resolved' and from_me=1 and reaction_text='👍' and target_msg_id='reply'
 and parent_ts=? and reaction_ts=?) or (resolution='missing' and reaction_text is null)`, reply.Timestamp.Unix(), reaction.Timestamp.Unix()).Scan(&n); err != nil || n != 2 {
		t.Fatalf("reaction rows: %d %v", n, err)
	}
}
