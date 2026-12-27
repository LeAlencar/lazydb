# Combine local results in an Excel workbook

Use `lazydb workbook` to give each result its own tab and choose which
columns support arithmetic. Review the TOML plan and input files first.
The command runs offline. It opens no database and executes no SQL.

## Try it in a new directory

```sh
printf '%s\n' \
  '[{"id":"0007","amount":12.50,"day":"2024-02-29","paid":true,"note":"=1+2","email":"sample@example.org"},{"id":"0008","amount":null,"day":null,"paid":false,"note":"","email":null}]' \
  > sales.json
printf '%s\n' 'reference,amount,email,agent' \
  '12345678901234567890,-3.50,sample@example.org,Alex' > returns.csv

cat > book.toml <<'TOML'
[[sheets]]
name = "Sales"
file = "sales.json"
types = { amount = "number", day = "date", paid = "boolean" }

[[sheets]]
name = "Returns"
file = "returns.csv"
input = "csv"
types = { amount = "number" }
mask = ["agent"]
TOML

lazydb workbook -f book.toml --xlsx orders.xlsx --mask email --json
```

```json
{"row_count":3,"truncated":false,"files":["orders.xlsx"],"sheets":[{"name":"Sales","row_count":2,"truncated":false},{"name":"Returns","row_count":1,"truncated":false}]}
```

In Excel, sum the amounts on both tabs with `=Sales!B2+Returns!B2` in an
unused cell. The result is 9. The ID keeps its leading zeros, the return
reference keeps all 20 digits and the note reads `=1+2` as text.

## Plan each sheet

- Add one `[[sheets]]` per tab, in order. Each `file` must be a regular
  file inside the plan directory or a subdirectory. Paths are relative
  to the plan. Choose `input = "json"` (default), `"jsonl"` or `"csv"`.
  [Render's formats and limits](render.md#contract-for-scripts) apply to
  each input independently. The plan can contain 1–255 sheets in 1 MiB.
- Give each sheet a unique, nonblank `name` of at most 31 UTF-16 code
  units. Names ignore case for duplicate checks. Follow
  [Excel's naming rules](https://support.microsoft.com/en-us/excel/rename-a-worksheet).
  Avoid `History`, control characters, `/ \ ? * : [ ]` and leading or
  trailing apostrophes.
- `types` keys must match one exact, case-sensitive column label. Omit
  the key or choose `"text"` to preserve identifiers, exact decimals and
  formula-like strings. [Single-sheet exports](xlsx.md) with `report` or
  `render` continue to write text for every non-NULL cell.
- `"number"` accepts a signed decimal with an optional exponent. Use a
  period for the decimal point. Values outside
  [Excel's range or 15 significant digits](https://support.microsoft.com/en-us/excel/excel-specifications-and-limits)
  fail the export. Excel uses floating-point arithmetic.
- `"date"` takes a real `YYYY-MM-DD` date from 1900-01-01 to 9999-12-31.
  `"boolean"` takes true or false (case-insensitive), 1 or 0. NULLs
  remain shaded blanks in all columns. Empty strings are text and fail
  conversion in typed columns.
- [Column masks](masking.md) take precedence over conversion. Every
  `--mask` entry must match on every sheet. Add a `mask` list to cover
  fields specific to one tab. All matching non-NULL cells become
  `[REDACTED]`, including duplicate labels.

Choose a new `--xlsx` path relative to the working directory or an absolute
path. Wait for success before using the file. A failed or canceled export
removes its partial workbook. The receipt counts data rows only. Check
`truncated` for the whole workbook and each source. A partial input keeps
its tab name. Use `--format table` for a human-readable receipt.
