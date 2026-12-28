# Brand an HTML report

Use a local JSON theme to set the logo, colors, headings and display
formats for a client's HTML reports. Assign it once in
[client settings](#set-a-client-default) or pass `--report-theme FILE` on
[report](reports.md), [report run](report-templates.md),
[batch report](batch-reports.md) or [render](render.md).

## Try the demo

From the repository root, use the [Harbor & Field theme](report-themes/harbor.json)
and its [logo](report-themes/harbor.png) with the built-in database. Choose a
new HTML filename each time.

```sh
lazydb --demo report --report-theme docs/report-themes/harbor.json \
  --html cities.html --json <<'SQL'
SELECT city AS City, COUNT(*) AS Orders,
       printf('$%.2f', SUM(total)) AS "Gross sales",
       printf('$%.2f', AVG(total)) AS "Average order"
FROM orders JOIN customers USING (customer_id)
GROUP BY city ORDER BY SUM(total) DESC, city
SQL
```

Open `cities.html` offline. The five cities should appear in sales order.
Print preview uses dark labels on white, repeats column headings across
pages and removes the scroll limit. The footer follows the last row.

## Make your own

Save this as `client.json` and try it without a database or logo.

```json
{
  "version": 1,
  "brand": "Harbor & Field",
  "primary": "#173653",
  "accent": "#ed7849",
  "title": "Dispatch review",
  "subtitle": "Orders waiting for collection",
  "footer": "Operations team · Internal use only"
}
```

```sh
printf '%s\n' '[{"City":"São Paulo","Orders":12},{"City":"Belém","Orders":5}]' |
  lazydb render --report-theme client.json --html dispatch.html --json
```

Only `"version": 1` is required. The file must be a single UTF-8 JSON
object up to 16 KiB. Field names are exact. Unknown and duplicate fields fail.

| Optional field | How lazydb uses it |
| --- | --- |
| `brand`, `subtitle`, `footer` | Plain text above the title, below it and after the results, respectively. |
| `title` | Document title and main heading. A nonempty `--title` wins. The fallback is `Query results`. |
| `primary` | Table header background on screen. Defaults to `#183943`. The labels switch between white and black for a contrast ratio of at least 4.5:1. |
| `accent` | Decorative rule at the top. Defaults to `#0d8273`. Both colors use `#RRGGBB`. |
| `logo` | A PNG filename such as `"harbor.png"` beside the JSON file. Use `brand` to supply the name as text. |
| `language` | `en-US` or `pt-BR`. Sets the HTML language, fallback title, table region label, counts and truncation notice. The default preserves the English page. |
| `date_format` | `MM/DD/YYYY` (English default), `DD/MM/YYYY` (Brazilian Portuguese default) or `YYYY-MM-DD`. |
| `number_format` | `1,234.56` (English default) or `1.234,56` (Brazilian Portuguese default). Applies to numbers and currency. |
| `currency` | Uppercase ISO 4217 code, required for currency columns. For example, use `BRL` for reais or `USD` for US dollars. No exchange rate is applied. |
| `columns` | An object mapping exact, case-sensitive output labels to `date`, `number` or `currency`. All occurrences match. Unused hints are ignored. |

Use regular files without symlinks. The logo must be at most 1024 pixels per
side and 256 KiB before and after PNG re-encoding. The report embeds the pixels
and discards metadata. Paths inside `logo`, URLs, SVG and raw CSS are unsupported.

Use nonempty plain text without angle brackets or control characters for
branding. The HTML escapes text and never evaluates expressions, runs
scripts or loads external assets. Invalid explicit themes fail before input
or profile lookup. Client assets are checked before credential resolution
or output creation. Review the logo, headings and selected rows before sharing.

## Set a client default

Put the theme in the `reports` directory beside `config.json`. Set
`"report_theme": "coast.json"` on the client that owns the saved profile.
Use a [report name](report-templates.md#definition-and-value-rules) followed
by `.json`. Run `lazydb config check` to validate the theme and its logo.
Each HTML export uses the first available setting in this order.

1. An explicit `--report-theme FILE`.
2. The selected [preset](report-presets.md)'s `theme`, if set.
3. The owning client's `report_theme`, resolved from the exact saved name
   or `--conn CLIENT/ALIAS`. Batch reports resolve each target separately.
4. The standard unbranded page.

Each choice replaces the entire theme, including the logo and formats.
A nonempty `--title` overrides just the title on single reports and render.
Presets still require valid definitions, masks and formats. An explicit
batch theme or a preset theme applies to **every selected target**.
Schedules use the preset or client default. One-off database targets,
dashboards, browser exports and MCP never select a client theme.

Only hinted HTML table cells receive formatting. Use the same label for the
same meaning across reports. For example, keep order IDs unhinted even if
they contain only digits. Dates accept valid `YYYY-MM-DD` values and
RFC 3339 timestamps, preserving the time and offset. Signed plain decimals
keep all fractional digits. Currency pads to at least the currency's usual
decimal places and shows `R$`, `$` or `US$`, or the ISO code for other
currencies. Unrecognized values, SQL NULL, empty text and masks keep their
usual display. Charts, CSV, PDF, XLSX, Parquet, JSON previews and receipts
use the original masked data.

## Preview two clients offline

Run this Unix shell example from the repository root. It uses a temporary
configuration, the bundled PNG and synthetic rows. The clients need no
profiles. `render --client` only selects presentation settings. Supply
`--mask` for any sensitive input because profile masks are unavailable.

```sh
(
  set -eu
  umask 077
  work=$(mktemp -d)
  export HOME="$work" XDG_CONFIG_HOME="$work/config"
  unset LAZYDB_DSN LAZYDB_AUDIT_DIR
  cfg=$(lazydb config path --format table)
  reports="$(dirname "$cfg")/reports"
  mkdir -p "$reports"
  cp docs/report-themes/harbor.png "$reports/"
  cat > "$cfg" <<'JSON'
{"active_conn_index":-1,"clients":[
  {"name":"coast","profiles":[],"report_theme":"coast.json"},
  {"name":"harbor","profiles":[],"report_theme":"harbor.json"}
]}
JSON
  cat > "$reports/coast.json" <<'JSON'
{"version":1,"brand":"Mar & Sol","language":"pt-BR","currency":"BRL",
 "date_format":"DD/MM/YYYY","number_format":"1.234,56",
 "columns":{"day":"date","units":"number","total":"currency"}}
JSON
  cat > "$reports/harbor.json" <<'JSON'
{"version":1,"brand":"Harbor & Field","logo":"harbor.png",
 "language":"en-US","currency":"USD",
 "columns":{"day":"date","units":"number","total":"currency"}}
JSON
  lazydb config check
  for client in coast harbor
  do
    printf '%s\n' '[{"day":"2026-12-05","units":2500,"total":"1234.5"}]' |
      lazydb render --client "$client" --html "$work/$client.html" \
        --csv "$work/$client.csv" --json
  done
  cmp "$work/coast.csv" "$work/harbor.csv"
  printf 'Open the two HTML files in %s\n' "$work"
)
```

Coast shows `05/12/2026`, `2.500` and `R$ 1.234,50`. Harbor shows
`12/05/2026`, `2,500` and `$1,234.50`. Both CSVs contain `2026-12-05`,
`2500` and `1234.5`.
