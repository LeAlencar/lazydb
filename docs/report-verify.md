# Verify a report before sharing

Add `--manifest NEW.json` to a [report](reports.md) or
[saved report run](report-templates.md). Keep a trusted copy of that
manifest. Use `report verify` on the files you plan to send.

A match means the files have the sizes and SHA-256 digests recorded at
export. **Trust the manifest separately.** Someone who replaces both the
files and the manifest can make them agree. There is no signature.
Verification does not open a database, load profiles or contact a credential
provider. It cannot establish data quality, confirm which query ran, count
rows in the files or determine whether sensitive values remain.

## Try the round trip

Run this in a Unix shell. The demo uses a fresh directory and masks the
second output column.

```sh
delivery=$(mktemp -d)
lazydb --demo report 'SELECT id, customer_id FROM orders ORDER BY id' \
  --mask customer_id --csv "$delivery/orders.csv" --html "$delivery/orders.html" \
  --manifest "$delivery/delivery.json" --json
lazydb report verify "$delivery/delivery.json" --require-mask 1 --format table
lazydb report verify "$delivery/delivery.json" --require-mask 1 --json
```

Both checks should pass. Change one byte of the demo CSV without changing
its length, then repeat the check.

```sh
printf X | dd of="$delivery/orders.csv" bs=1 count=1 conv=notrunc
lazydb report verify "$delivery/delivery.json" --require-mask 1 --json
```

The second JSON check exits 1. The CSV status becomes `changed`, the HTML
still reports `match`, and the original declaration remains visible.

## Choose the delivery set

By default the entire directory beside the manifest is the delivery.
Any extra entry fails the check, including a hidden file or subdirectory.
Lazydb counts extras without printing their names or opening them.
In a shared directory, specify exactly the **filenames** you intend to
share. These are relative to the manifest, even when you run the command
elsewhere. Only the listed set is checked. An extra name or an omitted
manifest entry fails the check.

```sh
lazydb report verify exports/delivery.json orders.csv orders.html --require-mask 1 --json
```

For [generated names](report-output-directory.md), put the manifest in
the same directory. With the example [orders template](report-templates.md),
choose an existing, empty directory named `exports`.

```sh
lazydb --demo report run orders --param minimum=50 --param status=paid \
  --output-dir exports --output-format csv --output-format pdf \
  --manifest exports/delivery.json --json
lazydb report verify exports/delivery.json --json
```

## Interpret the result

- `observed.ok` checks the file set and the bytes. Each entry in
  `observed.files` has a name and status of `match`, `changed`, `missing`,
  `not_selected`, `unsafe` or `unreadable`. `observed.extra_files` counts extras.
- `declared` contains the version 1 manifest. Each file has a relative
  `name`, `format`, byte `size` and lowercase hexadecimal `sha256`.
  `row_count`, `column_count`, `completeness` and `masked_columns` describe
  the common query result. As in the [receipt](receipts.md), completeness
  refers only to the executed query, including its filters and SQL limits.
- Repeat `--require-mask INDEX` for each required position, starting at
  zero. `missing_masks` lists positions absent from the declaration.
  The declaration includes applied profile, preset and command-line masks.
  Review your policy and choose required indexes independently.
- Top-level `ok` and exit **0** require passing integrity, declared
  `complete` coverage and no missing masks. An export cut short by
  `--limit` can match every byte and still fail with `incomplete` coverage.
  Unknown coverage also fails. These findings return a result on stdout,
  exit **1** and a diagnostic on stderr. An unreadable or invalid manifest,
  cancellation or an unstable file set can prevent a result. Invalid
  command arguments exit **2**. Use `lazydb help report verify --json`
  for the schemas.

## File handling

Choose public filenames and a private local directory. All report files
and the manifest must be distinct siblings, including when compared
without case. Avoid leading dashes, path traversal, symlinks and special
files. The manifest includes the filenames you chose. It omits parent
paths, SQL, parameter values, credentials, column labels and row values.
The usual CLI receipt keeps the requested paths in `files` and adds a
separate `manifest` path only when requested. A [dry run](report-dry-run.md)
checks path syntax without inspecting the destination.

Wait for a successful export and receipt. Lazydb reserves new files
exclusively, streams digests while writing and fills the manifest only
after the report files close. An error or cancellation triggers
[cleanup](receipts.md#interrupted-reports). A forced exit may leave partial
files. Preserve the original compact JSON encoding including its final
newline (maximum 1 MiB). Verification reads report files in bounded chunks
and rejects detected replacements during the check. Keep the directory
stable through delivery. A later change requires another check.
