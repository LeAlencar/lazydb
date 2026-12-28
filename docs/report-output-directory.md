# Generate filenames for a saved report

Run a [saved report](report-templates.md) repeatedly in the same directory.
Choose an existing directory with `--output-dir` and pass `--output-format`
once for each file you want. Use lowercase `csv`, `pdf`, `html`, `xlsx` or `parquet`.

Try two runs with the built-in demo and a temporary configuration in a
Unix shell. The subshell keeps your usual configuration unchanged.

```sh
(
  set -eu
  work=$(mktemp -d)
  export HOME="$work" XDG_CONFIG_HOME="$work/config"
  reports="$(dirname "$(lazydb config path --format table)")/reports"
  mkdir -p "$reports" "$work/Monthly reports"
  cat > "$reports/orders.sql" <<'SQL'
SELECT id, total FROM orders WHERE status = {{status:text}} ORDER BY id
SQL
  for status in paid shipped; do
    lazydb --demo report run orders --param "status=$status" \
      --output-dir "$work/Monthly reports" --output-format html --output-format csv --json
  done
)
```

Each run executes one query and returns a [receipt](reports.md). The demo
writes four paid rows, then two shipped rows. Read the paths from `files`
after a successful exit and check `row_count` and `truncated`. Selected
files always appear in CSV, PDF, HTML, XLSX, Parquet order regardless of flag order.

The filenames share a stem such as `orders-<random>`. Only the saved name
and a fresh random suffix determine the stem. Parameters and connection
details stay out of filenames. The directory path appears in the receipt.
Choose a private directory because the files contain the selected data.
The usual [exclusive creation and cleanup rules](reports.md#file-handling)
apply to the whole set, including concurrent runs.

For several profiles, [`batch report`](batch-reports.md) uses these flags
and creates a private directory for each target. For `report run`, supply each format once and use
`--title` only when exporting HTML or PDF. To name files yourself, omit both
flags and use `--csv FILE`, `--pdf FILE`, `--html FILE`, `--xlsx FILE` or `--parquet FILE`. With either
choice, `--json` and `--format table` control the receipt.
