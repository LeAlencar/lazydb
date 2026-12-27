# Brand an HTML report

Pass `--report-theme FILE` with `--html` on [report](reports.md),
[report run](report-templates.md) or [render](render.md). One local JSON
file can serve several reports. Keep it separate from the SQL and connection
profile. Omitting the flag preserves the standard page.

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

Use regular files without symlinks. The logo must be at most 1024 pixels per
side and 256 KiB before and after PNG re-encoding. The report embeds the pixels
and discards metadata. Paths inside `logo`, URLs, SVG and raw CSS are unsupported.

Supply nonempty strings without angle brackets or control characters.
The HTML escapes text and never evaluates expressions, runs scripts or loads
external assets. Invalid themes return exit code 2 before input, connection
lookup or file creation. CSV, XLSX and the receipt stay unchanged. Review
the visible text, logo and selected rows before sharing the HTML.
