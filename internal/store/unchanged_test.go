package store

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMergeWritesOnlyChangedMessages(t *testing.T) {
	ctx := context.Background()
	st := reloginStore(t)
	stats := reloginStats("unchanged")
	merge := func(messages ...Message) {
		t.Helper()
		stats.FinishedAt = stats.FinishedAt.Add(time.Hour)
		if err := st.MergeAll(ctx, stats, nil, nil, nil, nil, messages); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(query string, want int64) {
		t.Helper()
		var got int64
		if err := st.DB().QueryRowContext(ctx, query).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
	same, edited, null := reloginMessage(1, "same"), reloginMessage(2, "edited"), reloginMessage(3, "")
	null.Text = ""
	broken := reloginMessage(5, "broken")
	broken.Text = "\xff"
	merge(same, edited, null, broken)
	if _, err := st.DB().ExecContext(ctx, `create table rewritten(source_pk integer);
create trigger record_rewrite after update of text on messages begin insert into rewritten values(new.source_pk); end`); err != nil {
		t.Fatal(err)
	}

	corrected, cleared, added := edited, null, reloginMessage(4, "added")
	corrected.Text = "corrected"
	cleared.SourceTextNull = true // new evidence, same archived message
	added.Timestamp = added.Timestamp.Add(time.Hour)
	broken.Text = "\ufffd" // equal once encoded as JSON
	merge(same, corrected, cleared, added, broken)
	expect(`select count(*) from rewritten where source_pk=5`, 1)
	expect(`select count(*) from rewritten where source_pk=1`, 0)
	expect(`select count(*) from messages_fts where messages_fts match 'edited'`, 0)
	expect(`select count(*) from messages_fts where messages_fts match 'corrected'`, 1)
	expect(`select count(*) from source_observations where source_row_pk=3`, 2)
	expect(`select count(*) from messages where msg_id='added' and event_id like 'wa-event:%'`, 1)
	expect(`select min(last_seen_at) from messages`, stats.FinishedAt.Unix())

	same.LastSeenAt = stats.FinishedAt.Add(-time.Hour)
	merge(same)
	expect(`select last_seen_at from messages where source_pk=1`, same.LastSeenAt.Unix())

	// The archive has observed the original payload before, but no longer holds it.
	merge(same, edited, null, added)
	expect(`select count(*) from messages_fts where messages_fts match 'edited'`, 1)
	expect(`select count(*) from message_revisions where event_id=(select event_id from messages where source_pk=2)`, 2)

	// Several observations of a source row must not hide the matching one.
	for _, messages := range [][]Message{{same, edited, null, added}, {same, corrected, cleared, added}} {
		merge(messages...)
		if _, err := st.DB().ExecContext(ctx, `delete from rewritten`); err != nil {
			t.Fatal(err)
		}
		merge(messages...)
		expect(`select count(*) from rewritten`, 0)
	}

	stats.Full = true
	merge(same, corrected, cleared, added)
	expect(`select count(*) from rewritten`, 4)
}

func TestMergeRepairsMissingAndStaleSearchEntries(t *testing.T) {
	st := reloginStore(t)
	first, second := reloginMessage(1, "alpha"), reloginMessage(2, "beta")
	second.SenderName = "original"
	mergeRelogin(t, st, "repair", first, second)
	if _, err := st.DB().ExecContext(t.Context(), `
delete from messages_fts where rowid=1;
update messages_fts set sender='stale' where rowid=2`); err != nil {
		t.Fatal(err)
	}
	mergeRelogin(t, st, "repair", first, second)
	for query, want := range map[string]int{"alpha": 1, "original": 1, "stale": 0} {
		got, err := st.Search(t.Context(), MessageFilter{Query: query, Limit: 10})
		if err != nil || len(got) != want {
			t.Errorf("search %q: %d results, %v, want %d", query, len(got), err, want)
		}
	}
}

func TestInterruptedMergeRollsBackUnchangedAndEditedRows(t *testing.T) {
	ctx := t.Context()
	st := reloginStore(t)
	stats := reloginStats("interrupted")
	input := []Message{reloginMessage(1, "same"), reloginMessage(2, "before")}
	merge := func() error { return st.MergeAll(ctx, stats, nil, nil, nil, nil, input) }
	if err := merge(); err != nil {
		t.Fatal(err)
	}
	before := snapshotRelogin(t, st)
	if _, err := st.DB().ExecContext(ctx, `create trigger interrupt before update on sync_state
begin select raise(abort,'interrupted'); end`); err != nil {
		t.Fatal(err)
	}
	stats.FinishedAt = stats.FinishedAt.Add(time.Hour)
	input[1].Text = "after"
	if err := merge(); err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("merge error = %v", err)
	}
	if !reflect.DeepEqual(before, snapshotRelogin(t, st)) {
		t.Fatal("interrupted merge changed the archive")
	}
	check := func(query string) {
		t.Helper()
		rows, err := st.Search(ctx, MessageFilter{Query: query, Limit: 10})
		if err != nil || len(rows) != 1 {
			t.Fatalf("search %q: %d results, %v", query, len(rows), err)
		}
	}
	check("before")
	if _, err := st.DB().ExecContext(ctx, "drop trigger interrupt"); err != nil {
		t.Fatal(err)
	}
	if err := merge(); err != nil {
		t.Fatal(err)
	}
	check("after")
	if data := snapshotRelogin(t, st); len(data.Revisions) != 1 || !data.Messages[0].LastSeenAt.Equal(stats.FinishedAt) {
		t.Fatal("retry did not commit both the observation time and exactly one edit")
	}
}

func TestMergeMatchesLateMessageToEarlierStore(t *testing.T) {
	ctx := context.Background()
	st := reloginStore(t)
	old, late := reloginMessage(1, "old"), reloginMessage(2, "late")
	late.Timestamp = old.Timestamp.Add(-24 * time.Hour)
	if err := st.MergeAll(ctx, reloginStats("first"), nil, nil, nil, nil, []Message{old, late}); err != nil {
		t.Fatal(err)
	}
	old.SourcePK, late.SourcePK = 11, 12
	for _, messages := range [][]Message{{old}, {old, late}, {old, late}} {
		if err := st.MergeAll(ctx, reloginStats("second"), nil, nil, nil, nil, messages); err != nil {
			t.Fatal(err)
		}
	}
	var messages, sources int
	if err := st.DB().QueryRowContext(ctx, `select (select count(*) from messages), (select count(*) from message_sources)`).Scan(&messages, &sources); err != nil {
		t.Fatal(err)
	}
	if messages != 2 || sources != 4 {
		t.Fatalf("messages=%d sources=%d, want 2 and 4", messages, sources)
	}
}

func TestSparseIdentityCandidatesPreserveTies(t *testing.T) {
	st := reloginStore(t)
	old := reloginMessage(4, "old")
	middle := reloginMessage(3, "middle")
	newer := reloginMessage(2, "newer")
	tied := reloginMessage(1, "tied")
	old.Timestamp = time.Time{}
	newer.Timestamp = middle.Timestamp.Add(time.Hour)
	tied.Timestamp = newer.Timestamp
	mergeRelogin(t, st, "first", old, middle, newer, tied)
	tx, err := st.DB().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rollback(tx)
	// Duplicate, out-of-order timestamps and more than 32766 SQL variables.
	times := make([]int64, 35000)
	times[0], times[1] = newer.Timestamp.Unix(), tied.Timestamp.Unix()
	got, err := messagesAtTimestamps(t.Context(), tx, times)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].SourcePK != 4 || got[1].SourcePK != 2 || got[2].SourcePK != 1 {
		t.Fatalf("unexpected identity candidates: %+v", got)
	}
}

func TestMergeTombstonesUnchangedMessageOfRemovedChat(t *testing.T) {
	ctx := context.Background()
	st := reloginStore(t)
	stats := reloginStats("removed")
	for _, removed := range []bool{false, true} {
		if err := st.MergeAll(ctx, stats, nil, []Chat{{JID: "chat@g.us", Removed: removed}}, nil, nil, []Message{reloginMessage(5, "kept")}); err != nil {
			t.Fatal(err)
		}
	}
	var sourceRow int64
	if err := st.DB().QueryRowContext(ctx, `select source_row_pk from message_revisions where reason='parent_chat_deleted'`).Scan(&sourceRow); err != nil {
		t.Fatal(err)
	}
	if sourceRow != 5 {
		t.Fatalf("revision source row = %d, want 5", sourceRow)
	}
}

func TestMergeRejectsMappingWithoutMessage(t *testing.T) {
	ctx := context.Background()
	st := reloginStore(t)
	messages := []Message{reloginMessage(1, "kept"), reloginMessage(2, "lost")}
	if err := st.MergeAll(ctx, reloginStats("damaged"), nil, nil, nil, nil, messages); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(ctx, `pragma foreign_keys=off; delete from messages where source_pk=2; pragma foreign_keys=on`); err != nil {
		t.Fatal(err)
	}
	err := st.MergeAll(ctx, reloginStats("damaged"), nil, nil, nil, nil, messages)
	if err == nil || !strings.Contains(err.Error(), "source mapping references missing event") {
		t.Fatalf("merge error = %v, want missing event", err)
	}
}
