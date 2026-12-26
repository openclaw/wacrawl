# Encrypted Git backups

`wacrawl` can export its archive into age-encrypted JSONL shards stored in a Git repository. The message data and copied media are encrypted before Git sees them.

## Repository layout

```text
README.md
manifest.json
data/chats.jsonl.gz.age
data/contacts.jsonl.gz.age
data/groups.jsonl.gz.age
data/group_participants.jsonl.gz.age
data/messages/YYYY/MM.jsonl.gz.age
data/message_revisions.jsonl.gz.age
data/archive_identity.jsonl.gz.age
data/message_sources.jsonl.gz.age
data/source_observations.jsonl.gz.age
data/files/index*.jsonl.gz.age
data/files/objects/OPAQUE_ID.gz.age
```

`manifest.json` is intentionally cleartext so a machine can inspect freshness, public age recipients, counts, shard paths, encrypted byte sizes, and plaintext hashes without decrypting the payloads. It does not contain message text, chat names, contacts, participant IDs, media metadata, filenames, or archive paths.

Copied media is included by default. Identical files share one encrypted blob with a random opaque object ID; content hashes and paths remain inside the encrypted index. Use `--no-media` when only archive rows are wanted.

## Setup

Initialize the backup checkout and a local age identity:

```bash
wacrawl backup init --repo ~/Projects/backup-wacrawl
```

There is no default remote. Without `--remote`, a saved `remote`, or an existing
Git `origin`, initialization and backups commit locally without uploading.
Existing saved remotes and origins keep working without silent rewrites; an
existing origin takes precedence. Output reports `pushed=false` when no upload
occurs. `--no-push` also keeps changes local when a remote exists.

To upload later, add an origin with `git -C ~/Projects/backup-wacrawl remote add origin <git-url>` and run `wacrawl backup push`. Replace `<git-url>` with the URL of your backup repository.

`backup init` writes `~/.wacrawl/backup.json`, creates `~/.wacrawl/age.key` if needed, clones or initializes the local checkout, and prints the public age recipient.

```json
{
  "repo": "~/Projects/backup-wacrawl",
  "remote": "<git-url>",
  "identity": "~/.wacrawl/age.key",
  "recipients": ["age1..."]
}
```

Keep the `AGE-SECRET-KEY-...` identity private. The matching `age1...` recipient is public and can be stored in the config and manifest.

## Push and inspect

```bash
wacrawl backup push
wacrawl backup status
wacrawl backup snapshots
```

`backup push` does not fetch or rebase an existing checkout. It applies the normal read-time sync policy, exports stable JSONL, compresses and encrypts each shard for every recipient, updates the manifest, removes stale encrypted shards, and commits only owned backup artifacts before checking unpublished history and attempting publication. It includes copied files already under the archive's `media/` directory; run `wacrawl sync --copy-media` first to capture media still available from WhatsApp Desktop. The backup command never reads media directly from the WhatsApp container.

Useful variants:

```bash
# Commit locally without pushing.
wacrawl backup push --no-push

# Omit copied media from the current snapshot.
wacrawl backup push --no-media

# Name the resulting snapshot commit.
wacrawl backup push --tag snapshot/before-phone-migration
```

Re-running `backup push` without archive changes leaves Git clean. When `--tag` is used without a data change, the tag points to the existing current snapshot; existing tags are never moved. The command reports the checkout path, whether data changed, encryption state, shard count, message count, and copied-media count. Tag names and commit metadata remain visible to anyone who can inspect the repository, so keep tag names non-sensitive.

A refused push can leave a completed local snapshot commit. Re-running an unchanged push retries publication after the same history checks; it does not repair divergence or unverified history. See the recovery guidance below before changing the checkout. `backup pull --ref` fetches refs and reads the selected Git objects without checking them out or rewriting the backup checkout, but still replaces the configured archive.

`backup status` reads the local cleartext manifest and works offline even with an origin. It reports the snapshot in the checkout, which may be older than the remote. If the checkout is missing, a configured remote can still supply the initial clone. `backup snapshots --limit N` fetches from an existing origin and lists the newest manifest-changing commits and their tags. With no checkout or remote, neither inspection command creates a Git repository.

## Restore

```bash
wacrawl backup pull
```

The pull command updates the configured checkout, decrypts every shard with the local identity, verifies plaintext hashes, restores copied media, validates cross-table references, and replaces the configured archive in one transaction.

Omit `--ref` to restore the current snapshot. A blank `--ref`, `--repo`, `--remote`, `--config`, or `--identity` stops the command before it reads the backup configuration or opens the destination archive.

Test a restore without touching the primary archive:

```bash
wacrawl --db /tmp/wacrawl-restore-test.db backup pull
wacrawl --db /tmp/wacrawl-restore-test.db --sync never status
```

Restore a historical tag, commit, or branch without changing the backup checkout:

```bash
wacrawl --db /tmp/wacrawl-history.db backup pull \
  --ref snapshot/before-phone-migration
```

Pass `--no-media` to restore archive rows without copied media. On push, `--no-media` removes media from the current snapshot, but earlier Git commits still retain their encrypted media blobs.

## Multiple machines

Each machine that restores the backup should have its own age identity. On the new machine, run `backup init`, then copy its printed public recipient into the `recipients` list on a machine that can already decrypt the backup. The next `backup push` re-encrypts shards for all configured recipients, including unchanged plaintext shards when the recipient set changes.

Keep a recovery copy of each `~/.wacrawl/age.key` in a password manager. Never commit the identity or paste it into issues, logs, documentation, or chat.

## Upgrading archive and backup readers

Schema 6 adds optional reply IDs. Opening an archive with this build upgrades
it in place, including for read commands. Back up the archive and media first.
Older releases through v0.6.0 reject the upgraded database and can silently
discard reply IDs in a backup transfer. Upgrade every reader and writer together.

v0.4.0 uses archive schema 5 and upgrades an existing schema-3 or schema-4 archive when it opens the database, including for a read command. Older schema-3 builds (through v0.3.13) cannot reopen the upgraded archive. New backups also contain source-provenance tables that schema-3 backup readers reject. Experimental schema-4 backup readers silently ignore the new contact-link evidence field and can discard conflict history on restore or re-export. They must also be upgraded before reading or writing schema-5 backups. SQLite version checks reject newer databases, but the existing backup format has no minimum-reader negotiation; do not rely on a backup error to protect mixed-version use. This is a reader-version requirement, not a decryption failure.

Before upgrading:

1. Keep the previous executable and a consistent pre-upgrade database snapshot together with its copied `media/` directory. Stop archive writers while making a filesystem copy, or use SQLite's backup API; copying only a live database file can omit its WAL transactions.
2. Preserve a pre-upgrade encrypted snapshot and its commit or tag, plus the matching private age identity and backup configuration. A tag identifies the snapshot; it does not make its format compatible with an older reader.
3. Upgrade every machine that reads or writes this backup to v0.4.0 or newer before publishing its first new snapshot. This includes machines using Homebrew; v0.3.13 and earlier are insufficient.
4. First test migration and encrypted restoration into separate archive paths. Verify history, revisions, source provenance and copied media, then repeat an unchanged import and backup. Keep using the existing primary archive after acceptance; validation copies are not additional active archives.

The new reader accepts earlier backups and reconstructs evidence only from records actually present. Older snapshots cannot contain provenance they never recorded. Never delete unfamiliar shards, lower SQLite's `user_version`, or strip provenance to make an old reader accept a new snapshot.

For rollback, stop upgraded writers and use the previous executable with the preserved pre-upgrade database/media pair, or restore the preserved old-format snapshot into a separate database using a compatible reader. Keep the upgraded archive and newer backup generations intact: rollback restores the earlier point in time and does not include messages collected afterward. Do not pull an old snapshot over the only current archive.

## Recovery checklist

On a new machine:

```bash
brew install openclaw/tap/wacrawl
# Confirm this build supports the archive/backup format before restoring.
git clone <git-url> ~/Projects/backup-wacrawl
mkdir -p ~/.wacrawl
```

Restore `~/.wacrawl/age.key` from the password manager and create `~/.wacrawl/backup.json` pointing at the clone. Then run:

```bash
wacrawl backup pull
wacrawl --sync never status
```

If decryption fails, the configured identity does not match any recipient used for the shards.

For a refused push on an existing machine, distinguish an unknown remote baseline, divergent history, unverified unpublished paths, and repository permission failures. The command does not fetch or rebase to resolve these conditions, and a completed local snapshot commit may remain unpublished.

Preserve the original checkout, including its index, local commits and tags, together with the archive database, copied media, backup configuration and private identity. Inspect the reported history or path and confirm the intended remote before retrying. Resetting, rebasing, force-pushing, or pulling a backup over the primary archive is not a general recovery procedure.

After deliberately choosing the intended remote and archive, a separate fresh checkout and configuration may be appropriate. Publishing a fresh snapshot does not merge divergent archive contents or transfer every old unpublished commit and tag. Keep the original recovery material intact; the new-machine restore steps above are not instructions to overwrite an existing primary archive.

## Encryption flow

Backups use the Go `filippo.io/age` library with X25519 recipients. There is no backup password.

For each push, `wacrawl`:

1. Exports deterministic JSONL rows.
2. Streams copied media through hashing, gzip, and age encryption.
3. Deduplicates identical media by content and encrypts the private path index.
4. Encrypts every compressed payload for each configured recipient.
5. Writes only encrypted `*.jsonl.gz.age` payloads to Git.
6. Writes cleartext manifest metadata for status, diffing, and restore verification.

Pull performs the reverse, verifies hashes, localizes portable media paths, validates references, and imports the snapshot transactionally.

The age decoder rejects encrypted headers larger than 2 MiB or containing more than 1024 recipient stanzas. Restores of older backups exceeding either limit fail before importing their contents.

## Threat model

The backup protects message text, contacts, chat names, participant IDs, media metadata, filenames, archive paths, and copied media from a read-only Git compromise or accidental clone. Each listed recipient can decrypt every shard. Age detects encrypted-file corruption, and `wacrawl` also verifies manifest hashes after decryption.

The Git repository still reveals:

- Export time, public recipients, table names, row counts, shard paths, encrypted byte sizes, and row or index hashes in `manifest.json`.
- Message activity by year and month through paths such as `data/messages/2026/04.jsonl.gz.age`.
- Backup cadence and changed shards through Git history.

Important limits:

- This is confidentiality and integrity checking, not end-to-end provenance. A writer can replace the backup with different data encrypted to your public recipient.
- Losing every matching private identity makes the backup unrecoverable.
- Removing a compromised recipient and pushing re-encrypts current shards, but old Git history can remain decryptable until it is rewritten or deleted.
- X25519 recipients are not post-quantum.
- The local WhatsApp source, archive database, and copied media remain plaintext on the machine.

## Flags

| Flag | Commands | Meaning |
| --- | --- | --- |
| `--config PATH` | all | Config path; default `~/.wacrawl/backup.json` |
| `--repo PATH` | all | Local backup checkout |
| `--remote URL` | all | Git remote |
| `--identity PATH` | init, push, pull, status | Local age identity |
| `--recipient AGE` | init, push | Public recipient; repeatable |
| `--no-push` | init, push | Commit locally without pushing |
| `--no-media` | push, pull | Omit copied media |
| `--tag NAME` | push | Tag the resulting snapshot |
| `--ref REF` | pull | Restore a tag, commit, or branch |
| `--limit N` | snapshots | Limit history results; default 20 |
