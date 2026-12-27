# Compare two saved schemas

Run `lazydb diff --from staging --to production` to compare the **default schema**
of each saved connection. Both targets open read-only. The command reads
catalogs only. It never samples application rows, generates migration scripts
or applies changes. Use accounts with the minimum necessary catalog access.

## Try it with SQLite

This example uses the SQLite CLI and a temporary lazydb configuration on Linux.

```sh
(
  set -e
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  export XDG_CONFIG_HOME="$work/config"
  sqlite3 "$work/a.db" 'CREATE TABLE items (id INTEGER PRIMARY KEY, qty INT);'
  sqlite3 "$work/b.db" 'CREATE TABLE items (id INTEGER PRIMARY KEY, qty INT NOT NULL CHECK (qty >= 0)); CREATE INDEX by_qty ON items(qty);'
  lazydb connections add staging --sqlite "$work/a.db"
  lazydb connections add production --sqlite "$work/b.db"
  lazydb diff --from staging --to production --format table
  lazydb diff --from staging --to production --json
)
```

Look for the change to `items.qty` nullability and the new check and index.
SQLite also records a change to the stored table definition.

## Read the result

- `from` and `to` give the saved name, driver, schema, visible object count and
  `issues`. The command uses the same default schema as [context](catalog.md).
  It reads all visible tables and views there without a row or object limit.
- `changes` is sorted by exact object name, then by kind and member name,
  with the object first. Each record has `change` set to `from_only`, `to_only`
  or `changed`. Compare `before` and `after` and inspect `changed_fields`.
  An empty array means no differences were found in the metadata compared.
- Column order, types, nullability and defaults count. Indexes and declared
  primary, unique, foreign and check constraints are compared separately.
  Pair `columns` and `target_columns` by position. Local references match
  across differently named default schemas. External schema names must match.
- Stored SQL, including defaults, checks and view definitions, is compared
  as text. Output marks expressions as `present` and withholds the SQL.
  Formatting and generated names can differ even for equivalent declarations.
  Keep object names and other metadata private.
- **Review both issue lists.** `partial` is true for known gaps. A lookup
  failure (`unavailable`), incomplete definition (`partial`) or unsupported
  feature (`unsupported`) identifies the affected metadata. Missing sections
  are skipped on both sides. Server catalogs can silently filter by role,
  so a `visibility` advisory applies even when no gaps were detected. A
  one-sided entry means it was only visible on that side.
- `different_dialects` flags different drivers. Only fields shared by both
  dialects are compared. Types and identifiers are compared literally. SQLite reports synthetic
  foreign key IDs, index names for unique constraints and ordinal labels for
  unnamed checks. Its stored table definition also covers declaration details
  absent from the PRAGMAs. This comparison covers table and view metadata,
  excluding routines, grants, triggers and data. Avoid concurrent DDL because
  the catalog reads occur sequentially.

Output defaults to a table on a terminal and JSON on a pipe. Increase
`--timeout 15s` for large catalogs. The deadline covers both connections.
Exit status is 0 for a completed comparison, including differences or partial
results, 1 for connection, listing or runtime failures and 2 for invalid usage.
Errors go to stderr. Both names are required. Single-target and row flags
are rejected. [Offline result comparison](diff.md) keeps its original
`diff BEFORE AFTER --key COLUMN` syntax and reads no profiles.
