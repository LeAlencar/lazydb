# Deliver a reviewed report as one ZIP

Use `lazydb report bundle` to package selected formats of **one export** for
one recipient. It works offline with local files and their [JSON file
receipt](receipts.md). It never queries a database, looks up a profile,
reads receipt history, scans a directory or contacts a service.

## Try it with demo data

Start in a fresh private directory. Save the successful export's stdout
as the receipt. The demo command writes seven rows in each format and
masks the second column.

```sh
umask 077
lazydb --demo report --mask customer_id --csv orders.csv --html orders.html \
  --json > orders.json <<'SQL'
SELECT id, customer_id, total FROM orders ORDER BY id
SQL
```

Review the receipt and both files. Confirm the intended client, row count,
column masks, headers and titles. Then choose exactly which files to send.

```sh
lazydb report bundle --receipt orders.json \
  --include orders.csv --include orders.html --zip delivery.zip --format table
unzip -p delivery.zip summary.txt
```

The recipient can start with `summary.txt` in any text editor. It reports
the row count **per file**, explains completeness, numbers masked columns
from one and suggests how to open each format. The files contain the same
rows in different formats. Adding their row counts would double-count them.

## Choose the inputs

- Use one successful `report`, `report run` or file-producing `render` JSON
  receipt with metadata, up to 1 MiB. Keep the receipt private.
- Repeat `--include` once per selected path, spelling it exactly as it
  appears in `files`. Run from the original working directory for relative
  paths. Unselected paths are never opened. Use a separate bundle per client.
- The v0.6 receipt lists paths without a separate format field. Use the
  correct extension when exporting. The bundle recognizes `.csv`, `.pdf`,
  `.html`, `.xlsx` and `.parquet` case-insensitively, once each. Inside the
  ZIP they become `report.csv`, `report.pdf` and so on. This keeps Unicode
  client names, local paths and filename collisions out of the archive.
- Choose nonempty regular files in trusted local directories. Use existing
  directories without symbolic links, parent traversal (`..`), URLs or
  network shares. The ZIP must be a new path. On Unix its requested mode is
  `0600`. Use a private directory on Windows.

**Review the actual files.** The receipt has no original content checksums.
A file can change after export or another client can have the same relative
path. Bundling copies the selected bytes unchanged. It cannot infer or verify
masking by inspecting arbitrary data. The generated summary and inventory
omit the original paths, receipt, credentials, SQL, parameters and row data.
Anything already in a selected file travels with it. The ZIP is unencrypted.

## Verify before bundling

If the original export used `--manifest`, run [report verify](report-verify.md)
against a trusted copy before packaging. Keep the receipt and ZIP outside
the directory under verification or specify the filenames explicitly.
For example, after reviewing the files, run

```sh
lazydb report verify exports/delivery.json orders.csv orders.html --require-mask 1 --json
lazydb report bundle --receipt orders.json --include exports/orders.csv --include exports/orders.html --zip delivery.zip --json
```

Check that verification exited successfully and keep the files unchanged
between steps. Bundling accepts a receipt with a `manifest` path. It never
opens that path or packs the manifest. The inventory describes the bytes
read at packaging time.

## Review partial or unknown results

Check `metadata.completeness`. For `complete`, omit `--reviewed-status`.
For `incomplete`, some rows were omitted. For `unknown`, the producer did
not declare whether it supplied all rows. Check both truncation flags and
the row limit. If the recipient needs all rows, obtain a complete export.

If the recipient can use the sample, acknowledge its exact status after
review. A missing or mismatched acknowledgment stops before ZIP creation.
The warning remains in the summary and inventory.

```sh
lazydb --demo report 'SELECT id FROM orders ORDER BY id' \
  --limit 2 --csv sample.csv --json > sample.json
lazydb report bundle --receipt sample.json --include sample.csv \
  --reviewed-status incomplete --zip sample.zip --json
```

For a reviewed `render` receipt with `"completeness":"unknown"`, use
`--reviewed-status unknown`. Missing or inconsistent metadata always fails.

## Automate delivery checks

For machine-readable output, choose a fresh ZIP name and add `--json`.
Omit `--include orders.html` to deliver only the CSV. Read the result
schema with `lazydb help report bundle --json`.

```sh
lazydb report bundle --receipt orders.json --include orders.csv --include orders.html \
  --zip data.zip --json
```

The JSON result is also `inventory.json` in the ZIP. Each selected file
and the summary have an uncompressed byte count and a SHA-256 checksum of
the exact bytes. The inventory excludes itself. Compare the extracted
files with the inventory to detect changes. Keep the original JSON result
separately if you need to compare against a trusted copy.

```json
{
  "version": 1,
  "row_count": 7,
  "truncated": false,
  "metadata": {
    "scope": "query_result",
    "completeness": "complete",
    "limit": 0,
    "output_truncated": false,
    "masked_columns": [1]
  },
  "files": [
    {
      "name": "report.csv",
      "format": "csv",
      "size_bytes": 216,
      "sha256": "95f7b7166bfa665edba90559b3ed75fd1ee2105f2ce4e0d5e0218818afbc7fc4"
    },
    {
      "name": "report.html",
      "format": "html",
      "size_bytes": 3682,
      "sha256": "069035889a873fa5394a5c5acb1b6e4f02079bf8c08bd182a08b4b79d369b20d"
    }
  ],
  "summary": {
    "name": "summary.txt",
    "format": "txt",
    "size_bytes": 457,
    "sha256": "08b5402c242958a5326de24514ddcf319dcaa6570b61fc4eebfad65997b588d7"
  }
}
```

Wait for exit status 0 before sharing. The command streams the selected
files and attempts to remove its new ZIP on write failure or cancellation.
It preserves existing files. If stdout fails after the ZIP closes, the
finished archive can remain. Check it before retrying with a new name.
