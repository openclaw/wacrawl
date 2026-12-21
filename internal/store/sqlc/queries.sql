-- name: ArchiveCounts :one
select
	cast((select count(*) from chats where deleted_at is null) as integer) as chats,
	cast((select count(*) from chats where deleted_at is null and unread_count > 0) as integer) as unread_chats,
	cast((select coalesce(sum(unread_count), 0) from chats where deleted_at is null) as integer) as unread_messages,
	cast((select count(*) from contacts where deleted_at is null) as integer) as contacts,
	cast((select count(*) from groups where deleted_at is null) as integer) as live_groups,
	cast((select count(*) from group_participants where deleted_at is null) as integer) as participants,
	cast((select count(*) from messages where deleted_at is null) as integer) as messages,
	cast((select count(*) from messages where deleted_at is null and (media_type <> '' or media_path <> '' or media_url <> '')) as integer) as media_messages,
	cast((select count(*) from chats where deleted_at is not null) as integer) as deleted_chats,
	cast((select count(*) from contacts where deleted_at is not null) as integer) as deleted_contacts,
	cast((select count(*) from groups where deleted_at is not null) as integer) as deleted_groups,
	cast((select count(*) from group_participants where deleted_at is not null) as integer) as deleted_participants,
	cast((select count(*) from messages where deleted_at is not null) as integer) as deleted_messages,
	cast((select count(*) from message_revisions) as integer) as message_revisions;

-- name: GetMessageTimeBounds :one
select
	cast(coalesce(min(case when ts > 0 and ts <= 253402300799 then ts end), 0) as integer) as oldest_ts,
	cast(coalesce(max(case when ts > 0 and ts <= 253402300799 then ts end), 0) as integer) as newest_ts
from messages
where deleted_at is null;

-- name: GetSyncState :one
select value from sync_state where key = sqlc.arg(key);

-- name: ListChats :many
with recent as (
	select jid, case when last_message_at > 0 and last_message_at <= 253402300799 then last_message_at else 0 end as sort_at
	from chats
	where deleted_at is null and (cast(sqlc.arg(only_unread) as integer) = 0 or unread_count > 0)
	order by sort_at desc, jid
	limit sqlc.arg(limit)
)
select
	c.jid,
	c.kind,
	coalesce(c.name, '') as name,
	coalesce(c.last_message_at, 0) as last_message_at,
	c.unread_count,
	c.archived,
	c.removed,
	c.hidden,
	c.raw_session_type,
	(select count(*) from messages m where m.chat_jid = c.jid and m.deleted_at is null) as message_count
from recent r
join chats c on c.jid = r.jid
order by r.sort_at desc, r.jid;

-- name: ExportContacts :many
select
	jid,
	coalesce(phone, '') as phone,
	coalesce(full_name, '') as full_name,
	coalesce(first_name, '') as first_name,
	coalesce(last_name, '') as last_name,
	coalesce(business_name, '') as business_name,
	coalesce(username, '') as username,
	coalesce(lid, '') as lid,
	lid_evidence,
	coalesce(about_text, '') as about_text,
	coalesce(updated_at, 0) as updated_at,
	coalesce(deleted_at, 0) as deleted_at,
	coalesce(deletion_source, '') as deletion_source,
	coalesce(deletion_reason, '') as deletion_reason,
	last_seen_at
from contacts
order by jid;

-- name: ExportChats :many
select
	jid,
	kind,
	coalesce(name, '') as name,
	coalesce(last_message_at, 0) as last_message_at,
	unread_count,
	archived,
	removed,
	hidden,
	raw_session_type,
	coalesce(deleted_at, 0) as deleted_at,
	coalesce(deletion_source, '') as deletion_source,
	coalesce(deletion_reason, '') as deletion_reason,
	last_seen_at
from chats
order by jid;

-- name: ExportGroups :many
select
	jid,
	coalesce(name, '') as name,
	coalesce(owner_jid, '') as owner_jid,
	coalesce(created_at, 0) as created_at,
	coalesce(deleted_at, 0) as deleted_at,
	coalesce(deletion_source, '') as deletion_source,
	coalesce(deletion_reason, '') as deletion_reason,
	last_seen_at
from groups
order by jid;

-- name: ExportParticipants :many
select
	group_jid,
	user_jid,
	coalesce(contact_name, '') as contact_name,
	coalesce(first_name, '') as first_name,
	is_admin,
	is_active,
	coalesce(deleted_at, 0) as deleted_at,
	coalesce(deletion_source, '') as deletion_source,
	coalesce(deletion_reason, '') as deletion_reason,
	last_seen_at
from group_participants
order by group_jid, user_jid;
