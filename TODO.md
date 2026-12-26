# lazydb v0.1.0 release checklist

## Candidate

- [x] Interactive workspaces, keyboard and mouse navigation, SQL history and cancellation
- [x] Command palette, record inspector, related row previews and configurable terminal themes
- [x] JSON discovery, metadata, read-only query mode and CSV export
- [x] PostgreSQL, SQLite, MySQL, MariaDB, SQL Server and Oracle adapters
- [x] Local integration tests, isolated CI services and native CLI smoke jobs
- [x] Six cross-platform archives, checksums, README and MIT license

## Publication

- [x] Check the release commit against the local database matrix and verify all six archives.
- [ ] Check terminal colors, clipboard and key handling on native macOS and Windows machines.
- [x] Review the candidate and merge the PR.
- [x] After release approval, push the version tag, verify the draft and publish.

## Follow-ups

- [ ] Add shell completions and reusable SQL snippets.
- [ ] Support optional OS credential storage.
- [ ] Add keyset pagination and an alternative to exact counts for large tables.
