<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme-banner-dark.png">
  <img src="docs/assets/readme-banner-light.png" alt="wacrawl: WhatsApp archaeology. Old messages buried in layers of earth by year, and wacrawl search finding them.">
</picture>

[![CI](https://img.shields.io/github/actions/workflow/status/openclaw/wacrawl/ci.yml?branch=main&style=flat-square&label=ci)](https://github.com/openclaw/wacrawl/actions/workflows/ci.yml)
[![GitHub release](https://img.shields.io/github/v/release/openclaw/wacrawl?style=flat-square)](https://github.com/openclaw/wacrawl/releases/latest)
[![Go version](https://img.shields.io/github/go-mod/go-version/openclaw/wacrawl?style=flat-square&logo=go)](go.mod)
[![License](https://img.shields.io/github/license/openclaw/wacrawl?style=flat-square)](LICENSE)
[![Homebrew](https://img.shields.io/badge/Homebrew-openclaw%2Ftap%2Fwacrawl-FBB040?style=flat-square&logo=homebrew&logoColor=black)](https://github.com/openclaw/homebrew-tap/blob/main/Formula/wacrawl.rb)

**wacrawl** copies your WhatsApp Desktop history on macOS into an archive you own. Search it, browse it in a private web viewer, export contacts, and keep encrypted backups in Git. It only ever reads WhatsApp's data.

[Install](#install) · [Quick start](#quick-start) · [Commands](docs/commands.md) · [Backups](docs/backups.md) · [Changelog](CHANGELOG.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/webui-chat-dark.png">
  <img src="docs/assets/webui-chat-light.png" alt="The wacrawl web viewer with an example conversation">
</picture>

## Install

```bash
brew install openclaw/tap/wacrawl
```

Importing needs macOS 13 or newer and the WhatsApp desktop app. The macOS, Linux and Windows builds on [GitHub Releases](https://github.com/openclaw/wacrawl/releases/latest) can also open an existing archive or encrypted backup. v0.3.9 is the last release for macOS 12.

From source, with Go 1.27.0 or newer:

```bash
go install github.com/openclaw/wacrawl/cmd/wacrawl@latest
```

**Upgrading from v0.6.0 or earlier?** This build migrates the archive to schema 6 when opened, including for read commands. Keep a copy of the old archive, its media and an encrypted snapshot, and upgrade every machine that reads or writes the backup. Read the [upgrade and rollback guide](docs/backups.md#upgrading-archive-and-backup-readers) first.

## Quick start

Check the source, import it, then inspect the archive:

```bash
wacrawl doctor
wacrawl sync
wacrawl status
wacrawl search "invoice"
```

Read commands refresh a stale archive when the WhatsApp source is newer. To browse instead:

```bash
wacrawl web
```

The viewer prints a private local URL, binds only to `127.0.0.1`, and stops with Ctrl-C.

## What it reads

WhatsApp Desktop keeps its macOS data under:

```text
~/Library/Group Containers/group.net.whatsapp.WhatsApp.shared
```

`wacrawl` snapshots `ChatStorage.sqlite` and, when available, `ContactsV2.sqlite` and `Axolotl.sqlite`, including their SQLite sidecars. It uses account identifiers from the snapshot to prevent mixed-account imports. With `--copy-media`, it also copies referenced files from `Message/Media/` or `Media/`. Its own archive defaults to `~/.wacrawl/wacrawl.db`.

Imports merge by stable source identity, retain older history that has disappeared from the current desktop snapshot, and preserve explicit edits and deletions as revisions or tombstones. Incoming group destinations do not count as account identities; distinct direct-account identities and mismatched archive bindings still stop the import. Use a separate `--db` for another WhatsApp account; source adoption and exact restore are deliberate operations described in the [command reference](docs/commands.md#import-and-sync).

## Search and automation

Search covers message text, chat and sender names, and media titles:

```bash
wacrawl search "release notes" --from-them --after 2026-01-01
wacrawl messages --chat 1234567890@s.whatsapp.net --has-media
wacrawl sql "SELECT count(*) FROM messages"
```

Add `--json` for scripts and agents:

```bash
wacrawl --json --sync never search "invoice"
wacrawl --json --sync never contacts export
```

See the [command reference](docs/commands.md) for filters, sync modes, SQL constraints, and every subcommand.

### Community integrations

[wacrawl-mcp](https://github.com/renzactus/wacrawl-mcp) is an independently maintained MCP server that gives AI assistants access to wacrawl archives. Its setup, live reads, and optional messaging features belong to that project; wacrawl itself remains a read-only archive tool.

Running imports on a launchd or cron schedule? macOS prompts "would like to access data from other apps" on every background run, and Allow does not persist. The [scheduled imports guide](docs/scheduled-imports.md) covers the Full Disk Access setup that makes unattended imports work.

## Encrypted backups

There is no default backup remote. `backup init` and `backup push` stay local unless
you pass `--remote`, save a remote in the backup config, or already have a Git
`origin`. Existing saved remotes and origins are preserved; an existing origin
takes precedence. Output reports `pushed=false` when no upload occurs, including
with `--no-push`.

`wacrawl backup` exports deterministic JSONL shards, compresses them, and encrypts them to one or more X25519 age recipients before Git sees the data. Copied media can travel in content-deduplicated encrypted blobs, and restores verify hashes and cross-table references before replacing the archive.

```bash
wacrawl backup init --repo ~/Projects/backup-wacrawl
wacrawl backup push
wacrawl backup snapshots
wacrawl backup pull
```

The manifest remains cleartext and reveals backup timing, public recipients, counts, shard paths, encrypted sizes, and hashes. Read the [backup guide and threat model](docs/backups.md) before relying on it for recovery.

## Safety boundary

- The WhatsApp databases are opened read-only through a temporary SQLite snapshot.
- Normal archive and search commands do not upload data or write into WhatsApp's app container.
- The web viewer is loopback-only, read-only, protected by a random per-run access key, and restricts media reads to known roots.
- `backup init` and `backup push` can contact a configured Git remote; `--no-push` suppresses uploads.

The archive still contains private message data in plaintext. Keep `~/.wacrawl/wacrawl.db` and copied media out of commits, shared logs, and untrusted backups unless sharing them is intentional.

## Commands

| Command | Purpose |
| --- | --- |
| `doctor` | Inspect source and archive paths |
| `sync`, `import` | Snapshot and merge WhatsApp Desktop data |
| `status`, `chats`, `unread`, `messages` | Inspect archived conversations |
| `contacts export` | Export named contacts with phone numbers |
| `search` | Search the portable SQLite FTS5 index |
| `sql` | Run one read-only `SELECT` statement |
| `web` | Open the private local viewer |
| `backup` | Initialize, push, inspect, or restore encrypted Git backups |
| `metadata` | Print CrawlKit control metadata for automation |

Run `wacrawl help <command>` or open the [full command reference](docs/commands.md).

## Documentation

- [Commands, filters, paths, and sync behavior](docs/commands.md)
- [Scheduled imports on macOS and the TCC prompt loop](docs/scheduled-imports.md)
- [Encrypted backups, recovery, and threat model](docs/backups.md)
- [Archive identities and data model](docs/data-model.md)
- [Release process](docs/releasing.md)

## Development

macOS CI runs on the Apple Silicon macOS 27 `xcode-27` image while retaining
the macOS 13 deployment target.

The preferred build toolchain is Go 1.27.5, selected automatically by `go.mod` and CI. The source minimum remains Go 1.27.0.

Keep `modernc.org/libc` at the exact version required by `modernc.org/sqlite`; SQLite's generated code depends on that runtime pairing. Update them together, and check test-only compiler updates for indirect libc upgrades. `make deps` and CI verify the resolved versions.

The `tools` module pins gosec separately from the application so its Go importer can stay compatible with the build toolchain. `make lint` and CI run the same scanner wrapper; `make deps` also verifies this tools module.

```bash
make build
make test
make check
```

Use the GoReleaser version pinned in [CI](.github/workflows/ci.yml) for local snapshots.

`make check` mirrors the local CI gates: formatting, analysis, tests, race and coverage checks, dependency and vulnerability checks, a credential-free GoReleaser snapshot, release-script tests, and secret scans.

## License

MIT. See [LICENSE](LICENSE).
