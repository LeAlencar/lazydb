# Check a delivery before sharing it

Use `lazydb receipts trend NAME --conn PROFILE` to compare the row count of
the latest retained [saved report](report-templates.md) with its previous
delivery and a rolling median. Add **both** `--keep-receipts N` and
`--delivery-id ID` to each `report run` you want to compare. History is
[private and opt-in](report-history.md). Existing untagged exports still work.

## Try a synthetic drop

This Unix shell example uses Python 3 with SQLite and a temporary lazydb
configuration. Each delivery runs the same template against the same profile.
The last delivery drops from 11 rows to 2.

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
  echo 'SELECT id FROM orders ORDER BY id' > "$reports/orders.sql"
  export SAMPLE_URL="sqlite:$work/sample.db"
  lazydb connections add reader --env SAMPLE_URL --json
  delivery=0
  for count in 10 12 11 2; do
    delivery=$((delivery + 1))
    python3 - "$work/sample.db" "$count" <<'PY'
import sqlite3, sys
with sqlite3.connect(sys.argv[1]) as db:
    db.execute("CREATE TABLE IF NOT EXISTS orders(id INTEGER PRIMARY KEY)")
    db.execute("DELETE FROM orders")
    db.executemany("INSERT INTO orders VALUES (?)", [(i,) for i in range(int(sys.argv[2]))])
PY
    lazydb --conn reader report run orders --keep-receipts 20 \
      --delivery-id "sample-$delivery" --csv "$work/orders-$delivery.csv" --json
  done
  unset SAMPLE_URL
  lazydb receipts trend orders --conn reader --window 3 --warn-rows 9 --format table
  lazydb receipts trend orders --conn reader --window 3 --warn-rows 9 --json
)
```

Expect `status` of `compared` with `warning: true`. Both references are 11,
so both changes are −9 rows (about −81.82%). In a real job, assign a unique
delivery ID **independently of row counts**, for example a job date for a
once-daily delivery. Reuse it on retries. IDs follow the same naming rules
as report names. Choose non-secret IDs, since command arguments can be logged.

## Interpret a trend

- The exact saved profile or `CLIENT/ALIAS` resolves offline through
  `config.json`. Select the underlying template name, including for presets.
  The newest matching receipt by local ID is current. Always check its
  receipt ID and completion time against the intended export. Failed runs,
  history write failures and exports without retention can leave an older
  receipt as the latest. Retention applies across **all** profiles.
- `baseline` contains earlier comparable deliveries, newest first, up to
  `--window` (3–30, default 5). Only the newest retained attempt for each
  delivery ID on that profile and report counts, even if the retry changed
  filters or was incomplete. Different IDs for a retry cannot be detected.
  `excluded` counts skipped matching receipts by reason until the window fills.
- `previous` uses the first baseline entry. `median` needs at least three
  prior deliveries and averages the two middle counts for even samples.
  Changes are current minus reference. `delta_percent` is omitted for a
  zero reference. Use an absolute threshold to catch a rise from zero.
- `--warn-percent` defaults to 25 and `--warn-rows` to 0. Both accept
  nonnegative whole numbers. Zero disables that threshold. A change in
  either direction meeting **either** enabled threshold triggers a warning
  on that comparison and on the whole result. Warnings are advisory and
  exit 0. Inspect `status` even when `warning` is false.

| Status | Available comparison |
| --- | --- |
| `no_history` | No matching retained receipt. |
| `unknown_scope` | The latest receipt lacks usable provenance or its client ownership cannot be confirmed. Counts are withheld. |
| `incomplete` | The latest export was truncated. Its count is shown without comparisons. |
| `insufficient_history` | Fewer than three comparable prior deliveries. The previous comparison appears when possible and can warn. |
| `compared` | Both previous and median comparisons are available. |

## What the evidence covers

The command reads only local settings, the private trend key and receipt
history. It never resolves credentials, opens a database target, reads SQL,
checks exported files or consults MCP activity. A matching count cannot
verify the rows or show whether a file changed. Use [report verification](report-verify.md)
for file integrity.

Only complete receipts from the same client ownership, profile and report
can enter a baseline. Lazydb compares private keyed tags for the resolved
target and SSH route, exact template bytes, typed arguments in binding order
(including preset defaults), effective masks and row cap. Formats, filenames
and display settings do not define a new comparison. Credential rotation
can start a separate scope. Changes behind an unchanged target, such as a
server restore, database replacement at the same path, changed view or
time-dependent SQL, can go undetected.

Older and untagged receipts have unknown scope. The first tagged export
creates `receipt-trend.key` beside `config.json`. Keep it private along with
history. Losing or replacing it makes earlier tags unusable. Clearing
receipts leaves the key in place. Tags reveal equality within the local
history and do not authenticate the receipts. The store contains no raw
delivery IDs, SQL, filter values or credentials. Use
`lazydb help receipts trend --json` for the result schema.
