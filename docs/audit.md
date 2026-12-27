# Private audit log

Auditing is off by default. Set `LAZYDB_AUDIT_DIR` to a **dedicated absolute
directory** under a trusted, private parent on a local disk. Try a disposable
demo on Unix with a fresh directory and two commands.

```sh
export LAZYDB_AUDIT_DIR="$(mktemp -d)"
lazydb --demo query 'SELECT id FROM orders ORDER BY id' --limit 2 --json
printf '[{"id":1}]\n' | lazydb render --json
cat "$LAZYDB_AUDIT_DIR/audit.jsonl"
```

For [MCP](mcp.md), set the same variable in the environment of the
`lazydb mcp` process and restart it. The client cannot set it through a
tool call. A long-running server writes one line per `tools/call` as each
call finishes. A separate CLI `mcp` line covers the session when it ends
or fails to start. Help, version, the interactive database browser, MCP
handshakes, [connection setup](setup.md) and malformed messages rejected
before tool dispatch are outside the log. Dry runs of [reports](report-dry-run.md) and
[connection imports](connections-import.md) also skip audit setup, even
when validation fails. A successful `connections import --apply` records
the batch size with profile `none`. Offline commands such as `render` still
need no profile.

In [MCP discovery mode](mcp-discovery.md), each recognized connection uses
the hash of its saved profile. The session, `list_connections` and requests
without a recognized selection use `none`. The listing count includes only
the returned public names.

## Read a record

Each line is one JSON object. For example, the first command above produces
a record like this one.

```json
{"timestamp":"2026-12-01T10:30:00Z","source":"cli","action":"query","profile":"demo","duration_ms":3,"status":"ok","count":2,"truncated":true}
```

- `timestamp` is UTC completion time. `duration_ms` measures elapsed time
  before writing the log. Concurrent calls can finish in a different order.
- `source` is `cli` or `mcp`. Only known command and tool names appear as
  `action`. An unrecognized name becomes `unknown`.
- `profile` is `demo`, `direct` for unnamed targets, `none` for operations
  without a target, or `profile:` followed by the first 32 hexadecimal digits
  of SHA-256 of the exact saved name. A [client alias](clients.md) uses
  the same ID as its saved profile, even when connection setup fails.
  If a `--conn` value contains a slash and selection never succeeds, the
  log records `none` because the saved identity is unknown.
  A renamed profile gets a new ID. An
  operator can match a known name with `printf %s analytics | sha256sum`.
- `status` is `ok`, `error`, `cancelled` or `timeout`. A successful `count`
  is the number of rows returned or exported, differences, names, matches,
  tables, columns for `describe`, parameters for `report describe` and `describe_report`, rows across dashboard sections or paths
  for `join`. `truncated` follows the result. Failures and commands without
  collections use zero and false.

No SQL, arguments, parameter values, object names, report names, paths,
connection details, row contents or error messages are recorded. The log
is plaintext. Counts and timing can reveal activity, and someone can guess
profile names by hashing candidates. Keep the files private. A process
running as the same user can read, alter, delete or bypass the log. Use
database roles and server-side auditing for independent enforcement.

## Storage and removal

Lazydb creates the directory with mode `0700` and files with `0600` on
Unix. The directory and files must belong to the current user with no
group or other access. Lazydb also rejects symlinks and hard-linked files
on Unix. On Windows, files inherit directory permissions. Choose a directory
whose ACL grants access only to trusted accounts. Use a trusted local
filesystem with locking. All writers share `audit.lock`. When the next
line would exceed 1 MiB, lazydb renames `audit.jsonl` to `audit.1.jsonl`,
replacing the older backup. Read the backup first for earlier events.

Logging is best effort. Unsafe permissions, a relative path, a full disk or
another storage failure produce a fixed JSON warning on stderr at most once
per invocation or MCP session. Later calls retry. The command's exit code,
stdout and tool responses are unchanged. An interruption or storage error
can leave missing or incomplete records.

Stop writers first. For the disposable directory above, remove just the
known files, then remove the empty directory and disable auditing.

```sh
rm -f -- "${LAZYDB_AUDIT_DIR:?}/audit.jsonl" "$LAZYDB_AUDIT_DIR/audit.1.jsonl" "$LAZYDB_AUDIT_DIR/audit.lock"
rmdir -- "$LAZYDB_AUDIT_DIR"
unset LAZYDB_AUDIT_DIR
```

Also remove the variable from the MCP launch environment before restarting.

A `watch` session records one CLI operation. Individual refreshes are outside the log.
