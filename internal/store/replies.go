package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

// Resolve at read time. A parent can arrive later, be tombstoned, or become
// ambiguous after another login. Never guess from the timestamp or row number.
func migrateReplies(ctx context.Context, tx *sql.Tx) error {
	if err := ensureColumn(ctx, tx, "messages", "reply_to_msg_id", "text"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
create table if not exists message_chat_aliases (
 jid text primary key, alias text not null
) without rowid;
create index if not exists idx_messages_replies on messages(chat_jid,reply_to_msg_id)
 where reply_to_msg_id is not null and deleted_at is null;
create view if not exists message_targets as
select r.event_id, r.chat_jid, r.target_id, r.ts, r.raw_type,
    case when p.deleted_at is null then p.event_id end as parent_event_id,
    case when p.deleted_at is null then p.ts end as parent_ts,
    case when p.event_id is null then
          case when exists (select 1 from messages c where c.chat_jid in (r.chat_jid,a.alias)
                 and c.msg_id=r.target_id and c.event_id<>r.event_id and c.raw_type<>14)
               then 'ambiguous' else 'missing' end
         when p.deleted_at is not null then 'deleted'
         else 'resolved' end as resolution
from (
    select event_id, chat_jid, ts, raw_type,
           case when raw_type=14 then nullif(media_title,'') else reply_to_msg_id end as target_id
    from messages where deleted_at is null and (raw_type=14 or reply_to_msg_id is not null)
) r
left join message_chat_aliases a on a.jid=r.chat_jid
left join messages p on p.source_pk=(
    select min(candidate.source_pk) from messages candidate
    where candidate.chat_jid in (r.chat_jid,a.alias) and candidate.msg_id=r.target_id
      and candidate.event_id<>r.event_id and candidate.raw_type<>14
    having count(*)=1
);
create view if not exists message_replies as
select event_id, chat_jid, target_id as reply_to_msg_id, ts as reply_ts,
       parent_event_id, parent_ts, resolution
from message_targets where raw_type<>14;
create view if not exists message_reactions as
select t.event_id, t.chat_jid, t.target_id as target_msg_id, t.ts as reaction_ts,
       t.parent_event_id, t.parent_ts, t.resolution, m.from_me, m.sender_name,
       nullif(nullif(m.text,m.media_title),'') as reaction_text
from message_targets t join messages m on m.event_id=t.event_id
where t.raw_type=14;`)
	if err != nil {
		return err
	}
	return refreshMessageAliases(ctx, tx)
}

// Standalone SQLite readers need the same verified pairs as search. Derive
// them from all retained evidence, including conflicts from prior logins.
func refreshMessageAliases(ctx context.Context, tx *sql.Tx) error {
	contacts, err := readContactIdentities(ctx, tx)
	if err != nil {
		return err
	}
	aliases, err := json.Marshal(verifiedContactAliases(contacts))
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "delete from message_chat_aliases"); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `insert into message_chat_aliases(jid,alias) select key,value from json_each(?)`, string(aliases))
	return err
}
