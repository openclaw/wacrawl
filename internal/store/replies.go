package store

import (
	"context"
	"database/sql"
)

// Resolve at read time. A parent can arrive later, be tombstoned, or become
// ambiguous after another login. Never guess from the timestamp or row number.
func migrateReplies(ctx context.Context, tx *sql.Tx) error {
	if err := ensureColumn(ctx, tx, "messages", "reply_to_msg_id", "text"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
create index if not exists idx_messages_replies on messages(chat_jid,reply_to_msg_id)
 where reply_to_msg_id is not null and deleted_at is null;
create view if not exists message_targets as
select r.event_id, r.chat_jid, r.target_id, r.ts, r.raw_type,
    case when p.deleted_at is null then p.event_id end as parent_event_id,
    case when p.deleted_at is null then p.ts end as parent_ts,
    case when p.event_id is null then
          case when exists (select 1 from messages c where c.chat_jid=r.chat_jid
                 and c.msg_id=r.target_id and c.event_id<>r.event_id and c.raw_type<>14)
               then 'ambiguous' else 'missing' end
         when p.deleted_at is not null then 'deleted'
         else 'resolved' end as resolution
from (
    select event_id, chat_jid, ts, raw_type,
           case when raw_type=14 then nullif(media_title,'') else reply_to_msg_id end as target_id
    from messages where deleted_at is null and (raw_type=14 or reply_to_msg_id is not null)
) r
left join messages p on p.source_pk=(
    select min(candidate.source_pk) from messages candidate
    where candidate.chat_jid=r.chat_jid and candidate.msg_id=r.target_id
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
	return err
}
