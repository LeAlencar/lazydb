# Browse large local files

Use `render --interactive --paged` to open a local result file on demand.
The grid reads the first page without scanning to the end. It needs a
terminal and a regular file. It ignores `LAZYDB_DSN` and never opens a
profile, keyring or database. Supply the format explicitly for non-JSON files.

```sh
lazydb render --interactive --paged --input csv -f orders.csv \
  --column id --column city --column email --mask email
lazydb render --interactive --paged --input jsonl -f events.jsonl
lazydb render --interactive --paged -f result.json --limit 50000
lazydb render --interactive --paged --input parquet -f sales.parquet
```

Repeat `--column` with exact labels in display order, or omit it for all
columns. A label selects every occurrence, including duplicates. Supply each
label once. [Masks](masking.md) match against the original header before
column selection. The grid, search, record view and clipboard all use the
selected, masked values. NULLs stay distinct from empty strings.

## Navigate

- Use arrows, **h j k l**, the mouse wheel or **PgUp** and **PgDn**.
  **g** goes to the first row and **G** to the last. The header shows
  absolute positions. **P** pins the current column across pages.
- Press **/**, type a term and press **Enter**. Search starts at the first
  row, ignores case and stops at a matching cell. **n** and **N** move to
  the next and previous matches, wrapping once. A pinned column keeps its
  original search position. **Esc** clears the search.
- **Enter** opens a [record](records.md). Use **← →** to compare adjacent
  records, **/** to find a field and **Esc** to return. **y** copies a cell.
- A search or a jump to the end can scan a large part of the file. Press
  **Esc** to cancel a scan and stay on the previous page. **q** quits the
  grid or record and **Ctrl+C** exits anywhere.

For text files, **partial** and a `?` mean the end has not been reached.
Parquet supplies the total in its footer. **truncated** warns that a local
`--limit` omitted rows or the producer marked the result incomplete.
Metadata after JSON rows is checked only when the reader reaches it.
A known total alone does not verify every page. Malformed input encountered
later closes the viewer with an error. The viewer checks the path, file
identity, size and modification time on reads, before copying and while
idle. Reopen the file if it changes. Use a stable snapshot for files
being actively rewritten.

## Formats and bounds

CSV, JSON Lines and JSON follow the [render input shapes](render.md#choose-the-input-shape).
A paged positional JSON object must put `columns` before `rows`. Quoted CSV
fields can span lines. JSON preserves the original spelling of numbers.
The reader accepts up to 256 columns, 256 UTF-8 bytes per label and 1 MiB
per record, including text delimiters and whitespace. Shorten oversized
records before browsing.

[Parquet](parquet.md) accepts flat required or optional booleans, signed
and unsigned integers, floats, doubles, UTF-8 strings and binary byte arrays
(shown as hex). Flatten nested data and cast other types such as dates or
decimals to strings first. Use a single unencrypted file, uncompressed or compressed with Snappy,
Zstandard or gzip, with up to 65,536
column chunks and an 8 MiB footer. The reader checks page headers in each
row group as it enters it. It budgets the larger of compressed and
uncompressed sizes plus eight bytes per value, up to 32 MiB per page and
128 MiB across the largest pages and dictionaries of the group's columns.
Rewrite with smaller pages if the file exceeds these bounds.

A window holds at most 128 rows and ends when cell text reaches 2 MiB,
plus the remainder of that record. The previous grid stays visible during
a read. Text files have a sparse in-memory index of up to 65,536 offsets.
Beyond that the stride doubles, so revisiting a row may require a longer
scan. Parquet uses row groups. There are no temporary files or persistent
indexes. Decoder buffers, the grid and Go runtime also use memory.

Use ordinary [render](render.md) for stdin, complete validation before
display, charts, JSON output and exports. Its existing input limits apply.

## Repeat the memory benchmark

From the source checkout, allow about 220 MiB of temporary disk space.
The benchmark generates 150,000 and 1,500,000 CSV rows and jumps to the
last page of each file. Compare `live-B` for the Go heap after garbage
collection with the reader and final page still live. The cumulative
allocation counter `B/op` includes discarded rows throughout the scan.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/rowdata -run '^$' \
  -bench '^BenchmarkPagedCSV$' -benchtime=1x -benchmem
```
