# Check agent JSON before a release

Run the CLI compatibility tests from a checkout with Go and the module
dependencies already cached.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 GOPROXY=off go test -count=1 -run '^TestAgentJSON' ./internal/cli
```

The normal test suite includes this check. The [test](../internal/cli/json_compat_test.go)
calls the current CLI entry point in process with a fixed build label of
`test`. It uses temporary home, config and delivery directories and the
in-memory demo. It needs no Git tags, installed lazydb, network, profiles
or external database.

## What the baseline protects

The [v0.7.0 examples](../internal/cli/testdata/json-compat/v0.7.0.json)
come from release source `1be17e8cad6d3e3efc77e355e7fda4da53d7dfc8`.
Each case records the exit status and both streams. A whole stream recorded
as `null` means zero bytes. Every nonempty stream must be one JSON object.

- [Compact discovery and scoped query help](command-help.md) preserve the
  command names, form IDs, aliases, flags, result schema and advertised
  error codes, actions and retry rules.
- A query preserves duplicate labels and positional values. A second query
  with a two-row cap checks truncation. Invalid usage exits 2 and a failed
  query exits 1, both with a [structured error](errors.md) on stderr only.
- [Context](catalog.md) includes the orders table and paired foreign key
  columns. A masked CSV export returns a [receipt](receipts.md) and writes
  a manifest for two [verification](report-verify.md) cases. Requiring the
  missing mask at position 0 returns a finding on stdout **and** an error
  on stderr, with exit status 1.

For example, the test sends this SQL to `--demo query --json` on stdin.

```sql
SELECT 42 AS id, NULL AS value, '' AS value, 'NULL' AS value, '東京' AS label
```

The returned row is `["42",null,"","NULL","東京"]`. Replacing the SQL NULL
with the text `"NULL"` fails at `$.query.stdout.rows[0][1]`. The path starts
with the case name and uses zero-based array indexes.

The comparator requires the recorded object fields and JSON types. Extra
object members are welcome. Discovery lists can grow and change order,
including new operations, flags, output choices and error codes. Nullable
cell types stay fixed. Display wording can change. File sizes and digests
are checked for format. Result arrays retain their order and length.
These examples cover representative invocations only.

## Review a refresh

1. Run the check above against the existing baseline. Investigate any
   failure before accepting a new contract.
2. From the intended release source, run the following command. It writes
   a separate candidate, prints its path and still checks the old baseline.

   ```sh
   GOFLAGS=-p=2 GOMAXPROCS=2 GOPROXY=off go test -count=1 -v -run '^TestAgentJSONCompatibility$' ./internal/cli -args -capture-agent-json
   ```

3. Compare the printed file with the current baseline using
   `git diff --no-index internal/cli/testdata/json-compat/v0.7.0.json CANDIDATE`.
   Review each change in fields, types, values, codes, exits and streams.
   Check that every example is synthetic and contains no local paths or
   credentials. Discard an unapproved candidate.
4. After explicit review, give the approved file the new release name,
   update the baseline filename in the test and the provenance in this
   guide, then rerun the checks. Include the reviewed diff and the reason
   for any intentional compatibility change in the PR.
