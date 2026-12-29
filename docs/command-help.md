# Discover a command and validate its output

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

With 64 registered forms and build version `dev`, the index measured 7,010
bytes and the full guide measured 44,641 bytes, including the final newline.
Compare your build with `lazydb help --brief --json | wc -c` and
`lazydb --help --json | wc -c`.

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
