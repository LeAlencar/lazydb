# Reuse a masked report preset

Use `--preset NAME` on **both** `report preview` and `report run` to apply
the same reviewed masks, even when you omit `--mask`. A preset names a
[saved SQL template](report-templates.md), supplies optional non-secret
defaults and selects export formats and an optional HTML theme. You choose
the database on every invocation and the destination on every export.

## Try it with seven demo orders

This Unix shell example uses a temporary configuration and a fresh export
directory. The two versions of the status column share a label apart from
case. Both must be masked.

```sh
(
  set -eu
  umask 077
  work=$(mktemp -d)
  export HOME="$work" XDG_CONFIG_HOME="$work/config"
  reports="$(dirname "$(lazydb config path --format table)")/reports"
  mkdir -p "$reports" "$work/exports"

  cat > "$reports/orders.sql" <<'SQL'
SELECT id, status AS state, upper(status) AS State, total
FROM orders WHERE id >= {{first:int}} ORDER BY id
SQL

  cat > "$reports/team.json" <<'JSON'
{"version":1,"title":"Dispatch review"}
JSON

  cat > "$reports/review.preset.toml" <<'TOML'
report = "orders"
defaults = { first = 101 }
mask = ["state"]
formats = ["csv", "html"]
theme = "team.json"
TOML

  lazydb report presets --json
  lazydb report describe --preset review --json
  lazydb --demo report preview --preset review --limit 2 --json
  lazydb --demo report run --preset review --output-dir "$work/exports" --json
)
```

The [preview](report-preview.md) prints two rows and creates no files.

```json
{"columns":["id","state","State","total"],"row_count":2,"rows":[["101","[REDACTED]","[REDACTED]","92.75"],["102","[REDACTED]","[REDACTED]","154.25"]],"truncated":true}
```

The export runs a new query. Its [receipt](reports.md) reports
`"row_count":7`, `"truncated":false` and two paths in `files`. Each file
contains 14 `[REDACTED]` cells. Open the HTML offline to see the theme.
Use `--csv NEW.csv --html NEW.html` in place of `--output-dir DIR` to
choose the two filenames yourself.

## Review the definition offline

Save `NAME.preset.toml` in the `reports` directory beside `config.json`
(see `lazydb config path`). Use a regular UTF-8 file up to 64 KiB. Keep
the directory private and use `chmod 600` on the preset. On Unix, group
or other permissions cause an error. On Windows, restrict access using
file properties. Symbolic links are excluded. Use the same
[name rules](report-templates.md#definition-and-value-rules) for presets,
templates and theme filename stems.

| TOML field | What to supply |
| --- | --- |
| `report` | Saved template name without `.sql`. |
| `defaults` | Optional table keyed by exact parameter name. Use TOML integers for `int`, booleans for `bool` and quoted strings for `text`, `date` and `month`. Dates use `YYYY-MM-DD` and months use `YYYY-MM`. |
| `mask` | A nonempty array of [output column labels](masking.md). All matching occurrences are masked. NULLs stay null. |
| `formats` | One or more distinct entries from `csv`, `pdf`, `html`, `xlsx` and `parquet`. |
| `theme` | Optional [local theme](report-themes.md) named `NAME.json` beside the preset. Requires `html` in `formats`. |

`report presets` lists names without opening definitions. `report describe
--preset NAME` validates the preset, template markers and theme without
opening a connection. It returns the names, parameter types and required
flags, format list, mask count and theme presence. For the example above,
the JSON includes `"first"` with `"required":false`. SQL, default values,
mask labels and theme paths stay out of discovery. Unknown fields, missing
definitions and invalid defaults fail even if a command overrides a default.

## Run with explicit inputs

- Choose one of `--conn PROFILE`, `--demo`, `--sqlite FILE` or `--dsn URL`.
  An ambient `LAZYDB_DSN` alone cannot select the target.
- Supply `--param NAME=VALUE` once for each required parameter. You can
  override a default for this invocation, for example `--param first=105`.
  Values are bound through the driver. Store only non-secret values.
  Presets are plain text and command arguments may appear in shell history.
- [Required profile masks](masking.md#require-masks-on-a-saved-profile) apply to the named report inside the preset.
  Add masks with `--mask total`. All profile, preset and command-line labels must
  match, even for an empty result. A mismatch suppresses preview output
  or discards every new export file. No command can remove a preset mask.
- Choose an [existing directory](report-output-directory.md) for fresh
  filenames or pass distinct new paths for exactly the preset formats.
  Preset runs reject `--output-format` and `--chart`. Use `--limit` to cap
  an export or omit it to stream all rows.
- For HTML, `theme` replaces the [client default](report-themes.md#set-a-client-default).
  Use `--report-theme FILE` to replace either for one invocation. The preset
  theme must still be valid. On `report run` with HTML, `--title` overrides
  the heading and also sets the PDF title if both formats are included.

Each command rereads the files. Repeat any extra masks and overrides you
need on both commands. There is no shared snapshot or remembered selection.
A direct `report run orders` or `report preview orders` uses the template
independently of `review`. Presets apply only when explicitly selected.
Use a restricted database role and review unmasked columns, including any
parameter values returned by the SQL, before sharing results.
