# Schedule a saved report

`schedule plan` shows what would run without resolving credentials, connecting,
writing files or creating an audit event. `schedule enable` saves a private
local definition. **Only `schedule run NAME` can query the database.** It
checks one schedule once and exits. Installation and every command leave
your system scheduler alone. No daemon, network listener or MCP tool is added.
No alerts are sent.

## Review before enabling

Start with a reviewed [template](report-templates.md) that takes no
parameters or a [preset](report-presets.md) with typed defaults for every
parameter. Use an exact, non-production saved profile backed by an
environment variable, a [secret reference](../README.md#connect) or an absolute
SQLite file. Choose a restricted database account. Aliases, active profiles,
inline server credentials, OS keyrings that can prompt and direct targets
are excluded. There is no fallback to `LAZYDB_DSN`.

For example, suppose `reader` is a saved profile and `review` is the preset
in the [dispatch example](report-presets.md#try-it-with-seven-demo-orders).
Save the following in a private UTF-8 file named `daily.toml`. Substitute an
existing absolute local directory you control. On Unix use mode 0600 on
the plan and 0700 on the directory. On Windows restrict access with ACLs.
Keep their parent directories trusted. Use regular files and real directories
without symlinks. The plan must fit in 16 KiB.

```toml
profile = "reader"
preset = "review"
directory = "/home/operator/exports"
daily = "08:30"
zone = "America/Sao_Paulo"
timeout = "2m"
limit = 5000
```

For a parameterless template, replace the `preset` line with both lines below.

```toml
report = "orders_summary"
formats = ["csv", "html"]
```

Choose distinct formats from `csv`, `html`, `xlsx`, `pdf` and `parquet`.
A preset fixes the formats and optional HTML theme. Without a preset
theme, HTML uses the [client default](report-themes.md#set-a-client-default).
Changing the selected theme path requires a new plan. The timeout covers
credential resolution, connection and streaming, defaults to 15 seconds
and must be between 1 second and 1 hour. A positive `limit` caps rows.
Omit it to stream all rows. The plan takes no SQL, URLs, shell commands,
parameter values or mask overrides.

```sh
lazydb schedule plan dispatch -f daily.toml
lazydb schedule plan dispatch -f daily.toml --json
lazydb help schedule plan --json
```

Use a [report-style name](report-templates.md#definition-and-value-rules)
for the schedule. Check the profile and its reference type, resolved
template, parameters, formats, destination, time zone and next three times
with offsets. The plan shows separate counts for required profile and
preset masks. Inspect the trusted files privately to review the labels.
SQL, values, secret references and labels stay out of the plan. Database
access, SQL execution, column matches and write access are checked on a
due run. Every required mask must match, including for an empty result.

## Choose one calendar

Keep exactly one of these lines in the TOML file. Existing daily definitions
and enabled schedules continue to work. Use 24-hour `HH:MM` and set `zone`
to `UTC` or an IANA name such as `America/Sao_Paulo`.

| Timing | Local occurrences |
| --- | --- |
| `daily = "08:30"` | Every day at 08:30. |
| `weekly = "Mon 08:30"` | Mondays at 08:30. Use an English weekday name or its first three letters, in any case. |
| `monthly = "31 08:30"` | The 31st at 08:30. Choose 1–31. Months without that date are skipped. |
| `cron = "0,30 8-17 * * 1-5"` | Weekdays every half hour from 08:00 through 17:30. |

Cron takes **five numeric fields** separated by spaces, in this order.

| Minute | Hour | Day of month | Month | Weekday |
| --- | --- | --- | --- | --- |
| 0–59 | 0–23 | 1–31 | 1–12 | 0–7, Sunday is 0 or 7 |

- Use `*` for all values, commas for lists, inclusive ascending ranges
  such as `1-5`, and steps on a wildcard or range such as `*/15` or
  `8-16/2`. A positive step counts from the first value and can be at
  most the size of the range. Duplicate matches produce one occurrence.
  Names, macros, seconds, commands and environment assignments are invalid.
- If both day fields differ from `*`, either may match. For example,
  `0 9 1 * 1` selects every Monday and the first of every month.
  The month must always match. `0 9 29 2 *` runs only on leap days.
- Leave **at least five minutes** between expanded times on the 24-hour
  clock, including the wrap at midnight, even when some dates are skipped.
  For example, `*/5 * * * *` passes and `0,59 * * * *` fails. Planning
  requires three actual occurrences in the next 20 years, so impossible
  dates such as February 31 fail before enablement.
- The plan and runner skip nonexistent local minutes during a forward
  clock change. During a backward change, only the first instant for
  each repeated local minute counts. Check `next_runs` for the offsets.

## Try a synthetic weekday plan offline

This Unix shell example uses a temporary configuration and a synthetic
report. It stops at planning and leaves the profile variable unset.

```sh
(
  set -eu
  umask 077
  work=$(mktemp -d)
  export HOME="$work" XDG_CONFIG_HOME="$work/config"
  unset LAZYDB_DSN LAZYDB_AUDIT_DIR SCHEDULE_EXAMPLE_DSN
  reports="$(dirname "$(lazydb config path --format table)")/reports"
  mkdir -p "$reports" "$work/exports"
  printf '%s\n' 'SELECT 1 AS example' > "$reports/sample.sql"
  lazydb connections add reader --env SCHEDULE_EXAMPLE_DSN
  cat > "$work/weekdays.toml" <<TOML
profile = "reader"
report = "sample"
formats = ["csv"]
directory = "$work/exports"
cron = "*/15 8-17 * * 1-5"
zone = "America/New_York"
TOML
  lazydb schedule plan dispatch -f "$work/weekdays.toml" --json
)
```

The result shows `"status":"planned"`, `"profile_source":"env"` and three
upcoming weekday times at quarter-hour intervals during business hours.
For example, planning at 17:45 on Friday, March 6, 2026 gives 08:00,
08:15 and 08:30 on Monday, March 9 with the new offset `-04:00`.

## Enable and invoke locally

Run these commands only when ready to save and poll the schedule.

```sh
lazydb schedule enable dispatch -f daily.toml
lazydb schedule list
lazydb schedule plan dispatch
lazydb schedule run dispatch --json
lazydb schedule receipts dispatch --json
```

Enable rechecks the inputs and refuses an existing name. It copies the
definition into the private `schedules` directory beside `config.json`.
Editing the original TOML has no effect. Omit `-f` on `schedule plan`
to inspect the saved copy. A paused schedule shows the next three times
it would run if resumed now. The runner reloads the saved
profile, SQL and preset and checks their fingerprint before resolving
credentials. Changes to the target reference, SQL, defaults, masks or
formats require reviewing and enabling a new plan. Rotating a secret at
the same reference is supported. Keep the environment, provider session,
SSH agent and theme files under operator control, since their live contents
cannot be approved by an offline plan. Supply any provider authentication
noninteractively outside lazydb. Never pass a credential as an argument.

An operator can invoke `lazydb schedule run dispatch --json` manually or
from an existing external scheduler under the same account. For example,
an operator-managed cron entry could poll every minute with
`* * * * * /absolute/path/to/lazydb schedule run dispatch --json`.
This polling interval is independent of the report calendar. Use the same
configuration directory and trusted executable search path every time.
No stdin or confirmation is needed. Capture the exit status and stderr in
your scheduler if you need notifications.

- Each occurrence must be strictly after enable or resume. Its window
  opens at the scheduled minute and closes at the next occurrence or
  local midnight, whichever comes first. Only the latest occurrence due
  today can run. Restarts do not replay earlier windows or paused periods.
  For the quarter-hour weekday plan, a first poll on Monday at 08:34
  after enabling at 08:00 runs 08:30 and reports 08:15 as the first
  missed occurrence.
- A per-name lock excludes competing runners and state changes. A busy
  lock fails immediately. Before connecting, the runner records a claim
  for that local date and minute. Success, failure and interruption all
  consume the slot. Another poll in the same window returns
  `already_attempted`. Other no-op results are `paused` and `not_due`.
- Daily, weekly and monthly outputs use `NAME-YYYY-MM-DD.FORMAT` in the
  chosen directory. Cron adds the scheduled local hour and minute, for
  example `dispatch-2026-03-09-0830.csv`. Existing files are never replaced.
  A normal failure discards the new set. After a forced exit or storage failure,
  a `claimed` record can remain and files may be incomplete. Check the
  receipt for `success` and inspect `metadata.completeness` before sharing.
  For a deliberate recovery, use [report run](report-templates.md) with
  fresh paths after checking the destination.
- `schedule list --json` shows `last_success` (scheduled time) and
  `last_failure` (scheduled time and status) when available. These survive
  receipt rotation. Existing daily schedules start with their retained
  history. A `claimed` attempt has no known outcome.
- `schedule receipts NAME --json` shows up to 30 attempts newest first
  within 256 KiB of private state per schedule. After missed windows, the
  next claim includes `first_missed_at`, the earliest unclaimed occurrence
  since the last claim, enable or resume. A receipt records the name,
  outcome, scheduled and start times and, on success, row count,
  completeness and masked column indexes. Failures such as `invalid_plan`,
  `profile_failed`, `connection_failed`, `destination_failed`, `conflict`,
  `export_failed`, `timeout` and `canceled` omit driver details. A failed
  run exits 1 with a diagnostic on stderr. A successful or skipped run
  exits 0. Invalid usage exits 2.

## Manage a schedule

```sh
lazydb schedule pause dispatch
lazydb schedule resume dispatch
lazydb schedule remove dispatch
```

Pause preserves the definition and receipts. Resume checks the references
again. Remove deletes the saved definition and receipts. Exported files
and the input TOML remain. An empty lock file can remain for safe reuse.
Stop invoking any external timer you configured separately.
