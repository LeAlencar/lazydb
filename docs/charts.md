# Plot result columns

Use `--chart line` for an ordered series or `--chart bar` for a comparison.
Set `--x` and `--y` to distinct, exact, unique output column names.
An optional `--unit` labels the measure without converting it.

```sh
printf '%s\n' '[{"day":"Mon","net":-3},{"day":"Tue","net":5},{"day":"Wed","net":null},{"day":"Thu","net":2}]' |
  lazydb render --chart line --x day --y net --unit USD

lazydb --demo report --chart bar --x status --y amount --unit USD \
  --html totals.html --title 'Order totals' --json <<'SQL'
SELECT status, SUM(total) AS amount FROM orders GROUP BY status ORDER BY status
SQL
```

Both commands and [saved reports](report-templates.md) support terminal
text or a new `--html` file. Without a destination, a chart writes text
even to a pipe. Very narrow displays fall back to labeled values. HTML
includes an offline SVG and a keyboard-scrollable data table with every
returned column. The chart may shorten or space out axis labels. The
table keeps the original values. Add `--json` to get a file receipt.
Use a separate command for `--interactive`.

- Each row occupies one equally spaced position. Order and aggregate in
  the input. SQL or JSON null measures make gaps marked ×. Empty strings
  and nonnumeric values fail explicit plots. Geometry uses finite decimal
  numbers converted to floating point. Keep chart fields within 256 bytes.
- `--chart auto` takes no column flags. It needs two columns, one typed
  numeric measure and distinct nonnumeric labels. Increasing YYYY-MM-DD
  labels select a line. Categories select bars. Ambiguous data, including
  CSV or quoted numbers without numeric metadata, keeps the table with
  a notice. Use explicit mappings for those inputs.
- [Masks](masking.md) apply before inference and plotting. A redacted
  measure cannot be plotted. A redacted label stays redacted. Select
  only columns you want in the table.
- Charts default to 200 rows. A positive `--limit` up to 500 applies to
  every requested output, including accompanying CSV and XLSX files.
  Check `truncated` for partial data. Live charts allow 256 columns with
  names up to 256 bytes and 4 MiB of masked text. Offline [render
  limits](render.md) still apply. Omit `--chart` for ordinary streaming
  reports.
