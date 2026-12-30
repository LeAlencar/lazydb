# Compare environments in the browser

Choose **Ctrl+K** → **Compare environments** from a tab. Select two distinct
saved names with **↑/↓** and **Enter**. Neither the current tab nor a client
alias supplies a default. Choosing profiles only updates the review.

## Try it with local fixtures

In a Linux shell with lazydb and SQLite installed, create two disposable files
and a separate configuration. The production flag marks a local fixture.

```sh
(
  set -eu
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  export XDG_CONFIG_HOME="$work/config"
  unset LAZYDB_DSN LAZYDB_AUDIT_DIR
  sqlite3 -init /dev/null "$work/a.db" <<'SQL'
CREATE TABLE items(id INT, qty INT, note TEXT);
INSERT INTO items VALUES (1,NULL,'old'),(2,5,'a');
SQL
  sqlite3 -init /dev/null "$work/b.db" <<'SQL'
CREATE TABLE items(id INT, qty INT NOT NULL, note TEXT);
INSERT INTO items VALUES (1,0,'new'),(3,7,'b');
SQL
  lazydb connections add staging --sqlite "$work/a.db"
  lazydb connections add live --sqlite "$work/b.db" --production
  lazydb --conn staging
)
```

1. Press **:** and type `SELECT id, qty, note FROM items ORDER BY id` in the
   empty draft. Leave it unexecuted. Press **Ctrl+K**, type `environments`
   and press **Enter**. Choose **staging** as From and **live** as To.
2. Review the names. Press **Enter** to read the default schemas. Open
   **Targets and visibility** to check the resolved databases, schemas and
   effective production guards. **Esc** returns to the list. Select the
   change to `items.qty` and press **Enter** to see nullability change from
   true to false. SQLite also reports a change to the table definition.
3. **Esc** returns to the summary. Press **d**, type `id`, press **Tab** and
   type `note` in the optional mask field. **Enter** opens a separate review
   of both targets, the keys, the masks and the entire active SQL draft.
   Scroll to the end with **↓** or **Page Down**. Only **Ctrl+Y** runs it.
4. The summary shows one change, one removal and one addition. **←/→**
   changes rows. **Home** and **End** jump to the first and last change.
   **↑/↓** changes fields. Item 1 goes from NULL to zero.
   Its note changed too, with both values masked. **Enter** expands a field.
   **Esc** returns one level. **Ctrl+K** closes the comparison.

## Interpret the differences

The reads are independent, first From and then To. The data can change
between reads. Each phase uses separate read-only connections with a
15-second deadline for the pair. **Esc** during a read or **Ctrl+X** cancels
the comparison. Changing profiles requires a fresh schema review. A changed
connection URL also invalidates the reviewed target.

- The [schema comparison](schema-diff.md) reads every visible object in
  each default schema. Inspect both issue lists. **Partial schema** means
  some metadata could not be compared. Different drivers share only some
  fields. Names and types compare literally. Stored expressions stay hidden.
- Use one read-only query up to 64 KiB with stable ordering. The
  [keyed comparison](query-diff.md) reads up to 200 rows, 256 columns and
  4 MiB of label and cell text per side. Use restricted roles on both.
  The whole draft is used even when text is selected. The two outputs
  need the same unique labels. Use comma-separated, case-sensitive key
  labels. Duplicate keys report the side and row numbers. Before means
  From and After means To. A question mark and `<unknown>` indicate an
  unmatched key on a truncated sample. Absence there is inconclusive.
- This is direct SQL. Supply [masks](masking.md) explicitly. Named report
  rules apply to reports only. Matching precedes masking, so even a masked
  key works. Changes to masked fields remain visible. Treat the screen
  as private. The comparison writes no history or files and leaves the
  editor and its retained results alone. Existing session settings for
  the original draft still apply.
