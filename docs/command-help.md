# Discover a command and validate its output

## Find operations by task

Use `lazydb help task --json` to list the installed task keys. Pick one exact
key to get a short list of operations. This works with no profiles or stdin.
Help never reads configuration, selects a target, runs SQL or creates files.

```sh
lazydb help task --json
lazydb help task delivery --limit 1 --json
lazydb help report deliver --json
```

For a saved report ZIP, the limited result suggests [`report deliver`](report-deliver.md)
and reports four omitted matches. The operation reads the database and writes
a ZIP. For files you already have, use `lazydb help task verify --json` to
find [`report verify`](report-verify.md) and [`report bundle`](report-bundle.md).
Both work offline. Only bundling creates a ZIP.

| Key | Look up |
| --- | --- |
| `discovery` | Connections, schemas, tables, columns and relationships |
| `preview` | Read-only samples of a saved report or query |
| `delivery` | Saved report parameters, exports and verified ZIP delivery |
| `verify` | Existing exports, trusted manifests and ZIP packaging |
| `render` | Display, summarize or export rows supplied locally |
| `review` | SQL proposals, query plans and MCP approval requests |
| `compare` | Local rows, live schemas, queries and report periods |

### Task JSON contract

Both responses include `schema_version: 1` and the build `version`.
Without a key, the response contains `usage`, `default_limit`, `max_limit`
and `tasks[]` entries with `key` and `description`. The full JSON guide
includes the same object under `task_help`.

With a key, `task` identifies the selection. `commands[]` lists related
forms in a fixed order for this build. Inspect the options before choosing
one. The default is six forms. Pass `--limit N` from 1 to 10 to change it.
`omitted` counts additional matches and `truncated` is true when that count
is positive. For example, `lazydb help task discovery --limit 10 --json`
includes search and joins.

- Each entry has the compact index's `name`, `description` and optional
  `aliases` and `id`. `scoped_help` gives the exact help command. Pass each
  word of `name` separately and match the form's `id` when present. In
  `compare`, both `diff` entries link to `lazydb help diff --json`.
  Select `rows` for local data or `schema` for live metadata.
- `reads` identifies the main data source or database operation. `local`
  needs no database, `catalog` reads live metadata, `query` executes
  read-only SQL, `plan` asks the database for an estimate and `inbox`
  receives MCP requests.
- `writes` describes the operation's effects beyond stdout and diagnostic
  logging. `none` produces no files, `files` creates new files and
  `optional_files` depends on the chosen flags. `interactive` opens a
  [draft](draft.md) without executing it. The operator can later save or
  run SQL, including writes on a writable target. `decision` sends an
  operator's approval or denial. Check scoped help for mode-specific
  rules. For example, `report deliver --dry-run` only plans offline.

Supply exactly one of `--json` and `--format json`. Unknown keys, prefixes
such as `re`, multiple keys, duplicate flags and extra options exit 2 with
empty stdout and an `invalid_input` JSON error on stderr. The diagnostic
omits the supplied value. Use the index below if a task is unavailable.

### Compare output bytes

With 70 registered forms and build label `dev`, the brief index used 7,821
bytes. Default task results used 1,150 bytes for `discovery`, 1,074 for
`delivery` and 529 for `verify`, including the final newline. Reproduce
with a fixed build label from the source tree, or compare your installed
binary with the same arguments.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -count=1 -v -run '^TestTaskHelpBytes$' ./internal/cli
lazydb help --brief --json | wc -c
lazydb help task discovery --json | wc -c
lazydb help task delivery --json | wc -c
lazydb help task verify --json | wc -c
```

## Start with the command index

1. Run `lazydb help --brief --json` and pick a `commands[]` entry by
   `name` and `description`.
2. Follow `scoped_help` to fetch just that operation's flags, examples and
   schemas. Pass each word of `name` as a separate argument.

```sh
lazydb help --brief --json | jq '.commands[] | select(.name == "report preview")'
lazydb help report preview --json
```

The index has `schema_version: 1` and the installed build's `version`. It
lists one entry per registered form in guide order. The two `diff` entries
share a name. Use their `id` (`rows` or `schema`) to select a form from
`lazydb help diff --json`. The separate `diff query` path takes two words.
The `aliases` array on `connections` also points to `connections list`.

Both steps work offline without a profile, credentials, stdin or a terminal.
Use `--brief` only with `help` and one of `--json` or `--format json`. Extra
flags and command words return status 2.

## Inspect one operation

Use `lazydb help COMMAND [SUBCOMMAND] --json` to inspect one operation offline.
Pass only the command words, even when the operation takes arguments or needs
a database. Help never opens the configuration, looks up a profile, reads
stdin or runs the example. `--format json` also works.

```sh
lazydb help query --json
lazydb help report --json
lazydb help report preview --json
lazydb help report compare --json
lazydb help report run --json
lazydb help report incremental --json
lazydb help report deliver --json
lazydb help report bundle --json
lazydb help report verify --json
lazydb help stats query --json
lazydb help connections list --json
```

`lazydb --help --json`, `lazydb help --json` and `lazydb query --help --json`
still return the complete guide. For an unknown command path, scoped help
returns status 2 with an `invalid_input` error on stderr and empty stdout.
It omits the supplied path from the diagnostic.

## Read the guide

`version` identifies the installed build and `path` is the selected command.
`subcommands`, when present, lists the next words you can inspect. For example,
`help report` describes direct SQL export and lists `list`, `presets`, `describe`,
`preview`, [`compare`](report-compare.md), `run`, [`incremental`](incremental-reports.md), [`deliver`](report-deliver.md), [`bundle`](report-bundle.md) and [`verify`](report-verify.md). A group like `config` has an empty `forms` array.

Each entry in `forms` describes a way to invoke the operation.

- `name`, `arguments` and `description` follow the global guide. `example`
  illustrates the syntax. Review examples before use, especially commands
  that change saved connections or create files.
- `flags` uses long names without the leading dashes. Read `type` and
  `default` as CLI strings. An omitted default means the value is required,
  unset or depends on the mode. A `stringArray` accepts repeated flags.
  `enum` lists choices, including individual names in a comma-separated
  metrics list. Numeric `minimum` and `maximum` are inclusive.
- Check `required`, `repeatable` and `requires` on each flag. The form's
  `exactly_one`, `at_most_one` and `at_least_one` refer to groups of flag
  names. Read `constraints` for conditional rules, such as the smaller limit
  for [paged queries](query-paging.md).
- `outputs` lists the available modes. Only the choices in `flags.format.enum`
  can be passed to `--format`. `file_formats` lists possible file destinations.
  `mcp`, `completion` and `watch` produce a protocol stream, a shell script and
  a terminal view respectively. They omit `result_schema`.

[Row comparison](diff.md) and [schema comparison](schema-diff.md) use the
same command word. Select by `id` in the guide. The IDs are metadata and do
not go on the command line.

```sh
lazydb help diff --json | jq '.forms[] | {id, arguments, flags: (.flags | keys)}'
lazydb help diff --json | jq '.forms[] | select(.id == "rows") | .result_schema'
lazydb help diff --json | jq '.forms[] | select(.id == "schema") | .result_schema'
```

## Validate JSON

Extract each schema as a standalone JSON Schema draft 2020-12 document.
Use the selected form's `result_schema` for JSON stdout on success and the
guide's `error_schema` for JSON stderr on failure. Exit status 1 indicates
a runtime failure and 2 indicates a usage error. See [error codes](errors.md)
for retry advice and handling sensitive diagnostics.

This example uses Python with the `jsonschema` package and the demo database.
It validates an ordinary result with SQL NULL and a usage error.

```python
import json
import subprocess
from jsonschema import Draft202012Validator

guide = json.loads(subprocess.check_output(["lazydb", "help", "query", "--json"]))
form, = guide["forms"]
for limit in ("2", "0"):
    run = subprocess.run(
        ["lazydb", "--demo", "query", "--json", "--limit", limit],
        input="SELECT id, NULL AS note FROM orders ORDER BY id",
        capture_output=True, text=True,
    )
    if run.returncode:
        error = json.loads(run.stderr)
        Draft202012Validator(guide["error_schema"]).validate(error)
        print(error["error"]["code"])
    else:
        result = json.loads(run.stdout)
        Draft202012Validator(form["result_schema"]).validate(result)
        print(result["row_count"], result["truncated"])
```

A schema describes the JSON shape. Check the result's completeness fields
before using its data. For instance, a truncated query includes
`next_page_token` only when paging. [Render](render.md) returns positional
rows without file destinations and a receipt when writing files.
[Explain](explain.md) returns SQLite operators or a native PostgreSQL plan.
These alternatives use `oneOf`. For `doctor`, the error schema accepts both
a failed check report and the standard usage error.

Before a release, [check agent JSON compatibility](json-compatibility.md)
against the recorded demo examples.
