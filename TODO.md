# lazydb release checklist

## Implemented

- [x] Runnable Go binary with CLI help, machine-readable discovery and version flag
- [x] Saved connections and temporary DSNs, connection switching and deletion confirmation
- [x] Schema filtering, collapsible tree, paginated tables, structure and indexes
- [x] SQL highlighting, history, cancellation, error locations and expandable result records
- [x] Keyboard guide, context hints, dark and light palettes, responsive layouts
- [x] Read-only CLI queries, JSON metadata including foreign keys, CSV export
- [x] Local build and verification targets, PostgreSQL integration tests and CI workflow
- [x] PostgreSQL 16, 17 and 18 integration checks
- [x] Cross-compilation for Linux, macOS and Windows on amd64 and arm64

## Before publishing a release

- [ ] Confirm hosted CI passes on the release commit.
- [ ] Smoke-test the native binaries on macOS and Windows. Check clipboard, keyboard and terminal colors.
- [ ] Confirm license text, choose a version, and publish tagged binaries with checksums.

## Later improvements

- [ ] Add shell completions and reusable SQL snippets.
- [ ] Support optional OS credential storage.
- [ ] Add keyset pagination for large tables and an alternative to exact counts.
- [ ] Add a short terminal demonstration to the README.
