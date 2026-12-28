# Run a saved report on a daily schedule

`schedule plan` shows what would run without resolving credentials, connecting,
writing files or creating an audit event. `schedule enable` saves a private
local definition. **Only `schedule run NAME` can query the database.** It
checks one schedule once and exits. Installation and every command leave
your system scheduler alone. No daemon, network listener or MCP tool is added.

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
from an existing local timer, for example every five minutes under the same
account. No stdin or confirmation is needed. Use the same configuration
directory and trusted executable search path on every invocation.

- The first poll at or after the chosen minute on that local date runs it.
  Enabling or resuming at or after the minute starts with the next eligible
  day. Prior dates and paused periods are skipped. There is no backlog.
- Use 24-hour `HH:MM` and UTC or an IANA zone. A missing local minute is
  skipped. During a backward clock change, the first occurrence sets the
  due time. A second occurrence cannot trigger another export.
- A per-name lock excludes competing runners and state changes. A busy
  lock fails immediately. Before connecting, the runner records a claim
  for that date. Success, failure and interruption all consume the slot.
  Run again on the same day and it returns `already_attempted`. Other
  no-op results are `paused` and `not_due`.
- Each output uses `NAME-YYYY-MM-DD.FORMAT` in the chosen directory, with
  the scheduled local date. Existing files are never replaced. A normal
  failure discards the new set. After a forced exit or storage failure,
  a `claimed` record can remain and files may be incomplete. Check the
  receipt for `success` and inspect `metadata.completeness` before sharing.
  For a deliberate recovery, use [report run](report-templates.md) with
  fresh paths after checking the destination.
- Up to 30 attempts are kept newest first within 256 KiB of private state
  per schedule. A receipt records the name,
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
