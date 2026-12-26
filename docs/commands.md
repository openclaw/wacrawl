# Command reference

`wacrawl` reads macOS WhatsApp Desktop data into its own local SQLite archive. This page covers paths, import behavior, commands, filters, and automatic sync.

## Arguments and help

Put global options before the command. Omit an option to use its default. An explicit value must contain at least one non-whitespace character, including in `--name=value` form. Missing or blank values and blank query arguments exit with code 2 before opening the archive. For example, omit `--chat` to include all chats. Passing `--chat ""` is an error.

Use `--db=-archive.db` for a value starting with a dash. Put `--` before a literal query that starts with a dash, as in `wacrawl search -- --help`. Before `--`, `-h` and `--help` show the most specific command's usage and exit successfully, even after a query or in place of an option value. You can also run `wacrawl help backup pull`.

## Paths

The default WhatsApp Desktop source is:

```text
~/Library/Group Containers/group.net.whatsapp.WhatsApp.shared
```

The importer reads:

```text
ChatStorage.sqlite
ContactsV2.sqlite
Axolotl.sqlite
Message/Media/
```

The local archive defaults to:

```text
~/.wacrawl/wacrawl.db
```

Override either location with global flags:

```bash
wacrawl --source "/path/to/WhatsApp.shared" doctor
wacrawl --db /tmp/wacrawl.db sync
```

## Import and sync

`sync` and `import` are aliases. They copy the WhatsApp SQLite database, WAL, and SHM files into a temporary snapshot, then merge the useful records into the archive in one transaction.

```bash
wacrawl sync
wacrawl sync --copy-media
wacrawl import --full
wacrawl import --adopt-source
wacrawl import --restore
```

Routine imports merge by stable archive event identity, with Desktop row identities scoped to their source store. When WhatsApp reuses a message row for a reaction or delete-for-everyone event, the original message remains intact and the new event receives its own stable archive identity. Rows absent from the current Desktop snapshot stay in the archive because absence alone is not a deletion signal. This preserves older history after WhatsApp evicts it locally.

Every import reads the complete Desktop snapshot, including late arrivals and changes to older messages. For a known source, an unchanged live message normally needs only a `last_seen_at` update. The importer checks the saved source observation, archived message and search entry before skipping a rewrite. A new login, missing store identity or copied media can require more work. With `--copy-media`, each run still checks the source files for late downloads.

### Incremental Desktop imports (experimental)

Use `wacrawl sync --incremental` or `wacrawl import --incremental` for frequent refreshes. The first run scans all messages. Subsequent runs read new primary keys and revisit the last 1,000 prior rows in primary key order. This includes newly inserted messages with old timestamps. The snapshot copy, identity checks, aggregate queries and chat, group and contact processing still cover the full source. JSON reports the actual window mode in `incremental`, the extracted window size in `messages_read`, and the total eligible source count in `messages`. Media counts describe the processed window.

Older edits, reused rows, late attachments, contact name changes and backfills below the window can lag until reconciliation. The first incremental run at least 24 hours after the last complete scan reads the entire history. Run a regular sync for immediate reconciliation. A regular sync clears the cursor, so the next incremental run also scans all rows. A media copy always scans all rows and seeds the cursor. Missing identities, changed stores, shrinking row counts or inconsistent growth trigger a complete read. The archive commits the cursor together with the merge. Use a single importer per archive.

The flag conflicts with `--full`, `--restore` and `--adopt-source`. Use `--copy-media` when you need archived attachment bytes.

Use `wacrawl import --full` or `wacrawl sync --full` to bypass this shortcut and reprocess every message in the snapshot. This keeps the same account checks, retained history, revisions and deletion rules as a regular merge. It can be combined with `--copy-media`. The separate `--restore` option replaces history and cannot be combined with `--full`.

The archive binds the canonical Desktop source and a separately hashed account-owned JID from `Axolotl.sqlite`. Logging out and back in can replace the CoreData store and reuse its row numbers. Routine imports accept a replacement store for the same verified account, preserving archive event identities and recording each store’s message origins. They retain unmatched historical messages and conservatively match overlapping events; ambiguous events remain distinct. Repeated logins use the same `--db`, so existing search commands cover the cumulative history. A different or unknown account still refuses the merge. A nonempty legacy archive without a verified account binding requires explicit `--adopt-source`. `--restore` intentionally replaces history; it is not a relogin recovery command. `--adopt-source` and `--restore` are mutually exclusive. Encrypted backup and restore retain source origins and account binding. All backup readers and writers must support schema 5 to preserve contact-link evidence; see [backup compatibility](backups.md).

If an existing archive has no verified account binding and the current Desktop source exposes no account identity, neither ordinary import nor `--adopt-source` can safely resume merges. A matching store fingerprint alone does not verify the account. Read retained history without syncing:

```bash
wacrawl --sync never status
wacrawl --sync never search "invoice"
```

When the source exposes a verified account identity again, explicitly run `wacrawl import --adopt-source`. Adoption rejects a source without account identity even if the archive is empty; it never reports a successful adoption without binding an account. To capture an accountless source separately, select a new `--db` and import without `--adopt-source`; keep the existing archive for its older history. Do not use `--restore` to recover this condition: it replaces retained history with the current Desktop snapshot.

First-time adoption indexes legacy message candidates once per matching pass, so unmatched Desktop messages do not repeatedly scan the entire archive. Large imports still need memory for the archive and Desktop snapshot. Schema upgrades happen when the archive opens, before adoption; if adoption is interrupted, retain the upgraded archive and retry with `import --adopt-source`. See the [upgrade and rollback guide](backups.md#upgrading-archive-and-backup-readers) before using an older binary.

Explicit WhatsApp signals create source-attributed tombstones instead of deleting rows. Removed chats tombstone their archived groups, participants, and messages; inactive group members are tombstoned; and a message payload observed changing to SQL `NULL` is retained as a deleted message with its previous payload in `message_revisions`. Message tombstones remain sticky during later merges. An exact `--restore` is authoritative and can revive a source row; it also removes destination-only rows and local revision history. A removed chat can start a new live lifecycle when WhatsApp reports post-tombstone activity without reviving its historical messages. Normal list, search, status, and web reads exclude tombstones, while encrypted backups retain them.

By default, media paths continue to point into WhatsApp Desktop's app container. `--copy-media` copies referenced files into `media/` beside the archive and rewrites the imported paths. Missing media is counted but does not fail the import.

### Checking your own reactions

Run an explicit import to bypass the automatic sync interval, then count live reactions by direction.

```bash
wacrawl import
wacrawl --sync never sql "SELECT from_me, count(*) FROM messages WHERE message_type = 'reaction' AND deleted_at IS NULL GROUP BY from_me"
```

`from_me = 1` means you sent the reaction. Desktop must expose a `ZWAMESSAGE` row with type 14, a chat JID and a nonempty stanza ID. The importer reads the direction from `ZISFROMME` and preserves the target stanza in `media_title` when Desktop supplies it in the linked media title. Stanza IDs can repeat, so check the chat as well as the ID and treat multiple matches as ambiguous.

An original message alone cannot tell you whether you reacted. If an outgoing reaction is missing, check the source counts locally. On macOS with the default Desktop path, run

```bash
sqlite3 -readonly "$HOME/Library/Group Containers/group.net.whatsapp.WhatsApp.shared/ChatStorage.sqlite" \
  "SELECT ZISFROMME, count(*) FROM ZWAMESSAGE WHERE ZMESSAGETYPE = 14 GROUP BY ZISFROMME"
```

The archive retains history, so totals can differ. To report a missing reaction, include the Desktop version, whether the import succeeded and whether the source row had type 14, an outgoing flag, a chat, a stanza ID and a target. Leave out message text, identifiers and database files.

## Read commands

### `doctor`

Inspect source availability, discovered database files, row counts, date range, archive path, and schema notes:

```bash
wacrawl doctor
wacrawl --json doctor
```

Date ranges exclude missing and invalid Desktop timestamps; row counts still include those messages.

### `status`

Show live and deleted entity counts, revisions, unread counts, media-message count, date range, last import, and source metadata:

```bash
wacrawl status
wacrawl --sync never status
```

### `chats` and `unread`

List chats by newest message, optionally filtering to chats with unread messages:

```bash
wacrawl chats --limit 100
wacrawl chats --unread
wacrawl unread --limit 20
```

Unread state comes from WhatsApp Desktop's per-chat counter; the message rows do not expose a reliable incoming per-message “read by me” flag.

### `messages`

```bash
wacrawl messages --limit 20
wacrawl messages --chat 1234567890@s.whatsapp.net --asc
wacrawl messages --after 2026-01-01 --from-them
wacrawl --json messages --has-media --limit 100
```

| Flag | Meaning |
| --- | --- |
| `--chat JID` | Restrict to one chat |
| `--sender JID` | Restrict to one sender |
| `--limit N` | Maximum rows; default 50 |
| `--after TIME` | After an RFC 3339 timestamp or `YYYY-MM-DD` |
| `--before TIME` | Before an RFC 3339 timestamp or `YYYY-MM-DD` |
| `--from-me` | Outgoing messages only |
| `--from-them` | Incoming messages only |
| `--has-media` | Messages with media metadata only |
| `--asc` | Oldest first |

Date bounds are inclusive. Date-only values mean midnight UTC. The archive stores whole seconds, so `--after 2026-01-01T00:00:00.500Z` starts at `00:00:01Z`, while the same `--before` includes `00:00:00Z`. Messages with unknown or invalid timestamps remain available without date filters, but are excluded when either `--after` or `--before` is supplied. This applies to both `messages` and `search`.

### `search`

Chat and sender filters honor unambiguous JID/LID links from the archived WhatsApp contacts, so either verified identifier finds the combined history after relogin. The importer accepts bare numeric values in the native contact LID field as well as full `@lid` values. Query arguments still require full JIDs; an unqualified number does not identify its namespace. Conflicting or missing links retain exact-identifier filtering. Schema 5 retains distinct raw LID observations on each contact. A changed or shared LID isolates the conflicting identifiers from alias matching, filtering, and parent deletion propagation while unrelated history continues importing. Empty updates, old-value replay, and contact deletion do not erase earlier contradictions. An empty incoming LID retains the last known scalar value but does not authorize new cross-store matches. When one native input contains contradictory rows for the same contact JID, all raw LID observations are retained; existing display fields stay unchanged, or a new contact contains only its JID and evidence until an unambiguous display row arrives. Exact canonical snapshots require unique contact JIDs.

Search the portable SQLite FTS5 index across message text, chat name, sender name, and media title. Search accepts the same filters as `messages`, before or after the query. Results default to relevance order; `--asc` returns the oldest matches first, with unknown dates first when no date filter is supplied.

```bash
wacrawl search "launch"
wacrawl search "invoice" --from-them --after 2026-01-01
wacrawl --json search --chat 1234567890@s.whatsapp.net "release notes"
```

### `contacts export`

Export contacts that have a display name and phone number using the CrawlKit contact schema:

```bash
wacrawl --json --sync never contacts export
```

### `sql`

Run a single read-only `SELECT` statement against the archive. Common table expressions and SQLite identifiers, including Unicode names and quoted names (double quotes, backticks, or square brackets), are supported; punctuation inside a quoted identifier is not a statement separator:

```bash
wacrawl sql "SELECT count(*) FROM messages"
wacrawl --json sql "SELECT chat_jid, count(*) FROM messages GROUP BY chat_jid"
```

Use `--db PATH` to query another archive.

### `web`

```bash
wacrawl web
wacrawl --sync never web --port 8787
```

The viewer prints a private URL and runs until Ctrl-C. It binds to IPv4 loopback, chooses a random free port by default, and uses a random access key stored in the URL fragment. The page consumes the key into memory and removes it from the address bar.

Use **Load older messages** to reach the beginning of a chat. Messages without a usable date appear together under **Undated** above the earliest dated messages.

The read-only interface uses a two-pane chat layout with day separators, deterministic contact avatars, dark and light themes, search highlighting, older-message pagination, and WhatsApp-style formatting for emphasis, code, quotes, lists, and links. Photos, stickers, and GIFs can render from local files behind the same key; media reads are content-sniffed, size-capped, and restricted to the archive media directory and bound WhatsApp source. Other attachments stay metadata-only. The viewer cannot alter archives, backup configuration, or sync schedules, and it cannot listen on a non-loopback address.

### `metadata`

Print `crawlkit.control.v1` metadata for schedulers and local automation:

```bash
wacrawl metadata
```

## Automatic sync

Before `status`, `chats`, `contacts export`, `unread`, `messages`, `search`, `sql`, `web`, or `backup push`, `wacrawl` checks the archive's last import time. If the archive is stale, it imports only when the WhatsApp Desktop source is newer.

```text
--sync auto     Sync when the archive is stale and the source is ahead. Default.
--sync always   Force a sync before every read command.
--sync never    Read only the existing archive.
```

The default staleness window is 15 minutes:

```bash
wacrawl --sync always status
wacrawl --sync never --json messages --limit 10
wacrawl --sync-max-age 1h chats
```

When the source is unavailable but an archive exists, `--sync auto` warns and continues with the archive. `--sync always` returns an error.

Concurrent commands can share an archive. Opening a current archive skips migration and can read the last committed snapshot during an import. With `--sync auto`, a recent import time also skips the archive counts and source check. Older archives still migrate on open, even with `--sync never`. Migrations and imports wait up to five seconds for another writer.

## Global flags

| Flag | Meaning |
| --- | --- |
| `--db PATH` | Archive database; default `~/.wacrawl/wacrawl.db` |
| `--source PATH` | WhatsApp Desktop source |
| `--sync MODE` | `auto`, `always`, or `never`; default `auto` |
| `--sync-max-age DURATION` | Staleness window; default `15m` |
| `--json` | Emit JSON instead of human-readable output |
| `--version` | Print the CLI version |

Text output shows control characters in names and messages as codes such as `\u001b`. Names stay on one line, while message bodies keep tabs and line breaks. Use `--json` for the original values.

Run `wacrawl --help`, `wacrawl help <command>`, or `wacrawl backup help <command>` for the flags compiled into the installed binary.
