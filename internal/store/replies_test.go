package store

import (
	"database/sql"
	"path/filepath"
	"reflect"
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
	// Populate the old layout before opening it for migration.
	legacy := aliasMessage(70, "legacy", aliasPN)
	mergeContactLogin(t, st, "desktop", []Contact{{JID: aliasPN, LID: aliasLID}}, legacy)
	legacy.Text = "updated"
	mergeContactLogin(t, st, "desktop", nil, legacy)
	before := snapshotRelogin(t, st)
	if _, err := st.DB().Exec(`drop view message_replies; drop view message_reactions; drop view message_targets; drop table message_chat_aliases; drop index idx_messages_replies; alter table messages drop column reply_to_msg_id; pragma user_version=5`); err != nil {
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
	if !reflect.DeepEqual(before, snapshotRelogin(t, st)) {
		t.Fatal("migration changed the archived event or its history")
	}
	var peer string
	if err := st.DB().QueryRow("select alias from message_chat_aliases where jid=?", aliasPN).Scan(&peer); err != nil || peer != aliasLID {
		t.Fatalf("migrated alias %q: %v", peer, err)
	}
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

func TestReplyTargetsUseRetainedAliases(t *testing.T) {
	st := reloginStore(t)
	contacts := []Contact{{JID: aliasPN, LID: "900"}}
	parent := aliasMessage(1, "original", aliasPN)
	mergeContactLogin(t, st, "first", contacts, parent)
	reply := aliasMessage(2, "reply", aliasLID)
	reply.ReplyToMessageID = "original"
	reaction := aliasMessage(3, "reaction", aliasLID)
	reaction.RawType, reaction.MediaTitle = 14, "original"
	mergeContactLogin(t, st, "second", nil, reply, reaction)
	check := func(want string) {
		t.Helper()
		var n int
		if err := st.DB().QueryRow(`select count(*) from message_targets where resolution=? and (parent_event_id is null)=(?<>'resolved')`, want, want).Scan(&n); err != nil || n != 2 {
			t.Errorf("got %d %s targets, want 2: %v", n, want, err)
		}
	}
	check("resolved")
	saved := snapshotRelogin(t, st)
	duplicate := aliasMessage(4, "original", aliasLID)
	duplicate.Timestamp = parent.Timestamp.Add(time.Minute)
	mergeContactLogin(t, st, "second", contacts, duplicate)
	check("ambiguous")
	if err := st.ImportSnapshot(t.Context(), saved, "backup:/fixture", time.Now()); err != nil {
		t.Fatal(err)
	}
	check("resolved")
	mergeContactLogin(t, st, "third", []Contact{{JID: aliasPN, LID: "901"}})
	check("missing")
}

func TestRepeatReplyWithoutMetadata(t *testing.T) {
	st := reloginStore(t)
	reply := reloginMessage(1, "reply")
	reply.ReplyToMessageID = "original"
	mergeRelogin(t, st, "first", reply)
	reply.ReplyToMessageID = ""
	mergeRelogin(t, st, "first", reply)
	if _, err := st.DB().Exec(`create trigger reject_rewrite before update of text on messages begin select raise(abort,'rewrote unchanged reply'); end`); err != nil {
		t.Fatal(err)
	}
	mergeRelogin(t, st, "first", reply)
	data := snapshotRelogin(t, st)
	if data.Messages[0].ReplyToMessageID != "original" || len(data.Observations) != 2 || len(data.Revisions) != 0 {
		t.Fatal("expected one retained quote, two raw observations and no edit")
	}
}
