# Archive identities and data model

WhatsApp Desktop stores CoreData-style records in SQLite. `wacrawl` imports the useful entities into a portable archive with an FTS5 search index.

## Source tables

The importer reads these WhatsApp tables:

```text
ZWACHATSESSION
ZWAMESSAGE
ZWAMEDIAITEM
ZWAGROUPINFO
ZWAGROUPMEMBER
Axolotl.sqlite: ZWAZMDACCOUNT (account identity only)
```

## Identity and merge rules

- WhatsApp timestamps are seconds since `2001-01-01T00:00:00Z`.
- Archive `source_pk` and `event_id` remain stable across Desktop relogins. Existing archive event IDs and revision links survive migration. Desktop `ZWAMESSAGE.Z_PK` is a source-local row number, not a cross-login identity.
- Source mappings retain the account, Desktop store, raw row and event identity associated with each canonical event. Multiple login stores can point to the same event. Reused rows can describe distinct events, including reactions; these retain separate identities and provenance.
- Imports match overlapping events conservatively across verified same-account stores. Unambiguous contact-provided JID/LID links establish equivalent chat and sender identifiers; names and message overlap never establish person identity. Incomplete or ambiguous matches remain distinct. Contact-link conflicts disable new alias derivations; established event IDs and source mappings remain immutable. An unchanged import adds no new events or revisions merely because Desktop row IDs changed.
- Routine merges bind the archive to the canonical source path and a separately hashed account JID. A replacement Desktop store is accepted only for the same verified account. Event overlap is not an account-identity substitute. A relogin uses ordinary `import` against the existing archive, never exact `--restore`.
- Legacy archives without verified account binding require one explicit `--adopt-source` once the source exposes a verified account identity. Adoption rejects accountless sources, even for an empty archive; a matching store fingerprint is not account proof. Until account metadata returns, read retained history with `--sync never`. Use a separate `--db` for another account or `--restore` for intentional source replacement.
- `ZSTANZAID` is not unique enough to identify archived messages.
- Canonical entities carry `deleted_at`, `deletion_source`, `deletion_reason`, and `last_seen_at`; an unobserved row is never implicitly tombstoned.
- Prior observable message payloads are append-only `message_revisions` rows keyed by stable event ID. Source mappings and distinct raw source payloads are retained in `message_sources` and `source_observations`; encrypted backups preserve both. Recorded timestamps describe when the importer observed a payload, not an inferred upstream edit time.
- Desktop raw message types `4` and `5` represent contact cards and locations, respectively. Reimport affected messages to correct labels written by older versions; label-only corrections do not create edit revisions, and existing historical payloads remain unchanged.
- Group senders resolve through `ZWAMESSAGE.ZGROUPMEMBER`.
- Media joins through both `ZWAMESSAGE.ZMEDIAITEM` and `ZWAMEDIAITEM.ZMESSAGE`.
- WhatsApp's search database uses its own `wa_tokenizer`; `wacrawl` builds a portable SQLite FTS5 index instead.

## Quoted replies (schema 6)

Read the [upgrade and rollback guide](backups.md#upgrading-archive-and-backup-readers) before opening an existing archive. An ordinary Desktop import fills in links for replies that are still present in the source.

Desktop stores the quoted stanza ID in top-level protobuf field 5 of
`ZWAMEDIAITEM.ZMETADATA`, including for text replies. See the [macOS field
analysis](https://snehankekre.com/posts/whatsapp-for-mac-internals/) and
[iLEAPP parser](https://github.com/abrignoni/iLEAPP/blob/main/scripts/artifacts/whatsApp.py).
The importer saves only the ID in `messages.reply_to_msg_id`. Unsupported,
absent, oversized (>1 MiB) or malformed blobs contribute no new link. A
subsequent observation without an ID preserves a previously known link.
The original quoted body is never copied from metadata. An edited parent
therefore displays its current archived text, which can differ from what the
sender saw. A null link is insufficient evidence to classify a message as
a standalone turn.

The `message_replies` view resolves each live non-reaction reply to at most
one non-reaction event in the same chat. Both views check exact chat IDs
and unambiguous phone/LID pairs verified by the same contact evidence as
search. The archive refreshes `message_chat_aliases` on migration, contact
imports and restore. A conflict disables the affected alias. The original may be
outside the requested reply window. Missing, deleted, and ambiguous matches
retain their status with null parent fields. A later import can resolve a
missing parent automatically. Join on event IDs to avoid a duplicate stanza
ID multiplying rows. This example assumes a bound chat and UTC time bounds.

```sql
select datetime(link.reply_ts,'unixepoch') as reply_utc,
       child.from_me, child.text as reply, link.resolution,
       datetime(case when link.parent_ts>0 then link.parent_ts end,'unixepoch') as original_utc,
       parent.from_me as original_from_me, parent.text as original,
       parent.media_type, parent.media_title
from message_replies link
join messages child on child.event_id=link.event_id
left join messages parent on parent.event_id=link.parent_event_id
where link.chat_jid=? and link.reply_ts>=? and link.reply_ts<?
order by link.reply_ts, child.rowid;
```

### Reaction events

The `message_reactions` view exposes each archived type-14 event with its
own timestamp and author. Desktop supplies the target through the media title.
The importer can fall back to that title as message text. The view returns
NULL for this fallback and empty text. A reaction row records an observation,
so the result can include earlier reactions that have since changed.

```sql
select datetime(reaction_ts,'unixepoch') as reacted_utc, from_me, sender_name,
       reaction_text, resolution, parent_event_id,
       datetime(case when parent_ts>0 then parent_ts end,'unixepoch') as original_utc
from message_reactions
where chat_jid=? and reaction_ts>=? and reaction_ts<?
order by reaction_ts,event_id;
```

## Contact-link evidence (schema 5)

`contacts.lid_evidence` stores a typed JSON array of distinct raw `lid`, optional `source_store_identity`, and `first_observed_at` values. The key is the raw LID and source store; bare and full `@lid` forms remain separate source observations but normalize to one graph edge. Observation times describe archive ingestion, never upstream edits. Account scope comes from the archive binding. Routine imports merge this collection and retain the first observation of each raw/store pair.

Migration from schema 3 or 4 seeds the retained scalar LID with unknown store and zero observation time, transactionally before any replacement. It cannot reconstruct previously overwritten values or original observation dates. Empty input and contact tombstones preserve evidence. The alias graph counts all retained edges before live-contact eligibility: multiple LIDs for one PN or multiple PNs for one LID disable every touching edge. Import matching also requires a current input link. The same derivation serves filters and parent lifecycle propagation; exact identifiers remain readable.

Native duplicate rows contribute all raw observations before collapse. Missing LIDs are absent evidence, and sparse duplicates preserve nonempty contact fields from the same snapshot. Conflicting normalized LIDs retain existing contact display fields; a new conflicted contact has only JID and evidence, with unknown display and scalar LID. Equivalent bare/full observations do not conflict. Canonical snapshot contact keys must be unique, and malformed or duplicate evidence keys reject before writes. Exact restore preflight ignores destination contact evidence, then replaces it with incoming evidence; legacy snapshots seed only their own scalar values with unknown provenance.

Contact evidence is exported from the same SQLite transaction as other archive data and uses the existing encrypted contacts shard. Schema 5 readers support legacy snapshots. Experimental schema 4 backup readers can silently discard this new JSON field, so all participating readers and writers must upgrade; [backup guidance](backups.md) covers rollback and compatibility.

## Imported entities

The archive contains contacts, chats, groups, group participants, messages, message revisions, media metadata and local media paths, source identities, and import metadata. Normal readers exclude tombstoned entities; encrypted backups retain them so exact restore does not discard source deletion history.

See the [command reference](commands.md#import-and-sync) for merge, adoption, restore, and media-copy behavior.
