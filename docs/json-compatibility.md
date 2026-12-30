# Check agent JSON before a release

Run the CLI and MCP compatibility tests from a checkout with Go and the module
dependencies already cached.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 GOPROXY=off go test -count=1 -run '^TestAgentJSON' ./internal/cli
```

The normal test suite runs both baselines. The [test harness](../internal/cli/json_compat_test.go)
calls the current CLI entry point in process with a fixed build label of
`test`. It uses temporary home, config and delivery directories and the
in-memory demo. It needs no Git tags, installed lazydb, network, existing profiles
or external database.

## What v0.7.0 protects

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

## What v0.8.0 adds

The [v0.8.0 fixture](../internal/cli/testdata/json-compat/v0.8.0.json)
was captured from published source `333f5a98b24a61563be939d98293e4b811581c31`
with the [additional test cases](../internal/cli/json_compat_v080_test.go).
The two releases have separate files. Running the tests never downloads
a release executable. Invocation arguments live in Go and the fixtures
are read only as expected data.

- Discover commands through the compact index, list one short-lived
  [task grant](mcp-grants.md) and inspect [capabilities](capabilities.md)
  for the [example discovery policy](mcp-discovery.example.toml).
  Compare the grant ID and timestamps with the creation receipt in memory,
  then omit them. Conflicting target selectors must exit 2 with a diagnostic
  on stderr and empty stdout.
- Save a synthetic template that returns `id` and `status` for orders starting
  at a bound integer ID. Preview two of the three rows with `status` masked.
  Check the [delivery plan](report-deliver.md), an unverified mask at index 0
  (exit 1, empty stdout, no ZIP) and successful delivery requiring index 1.
  Check the actual ZIP against the receipt, including the CSV redactions.
  Only a fixed synthetic ZIP basename appears in the receipt.
- Run the MCP server over in-memory stdio with separate demo profiles.
  Check the negotiated initialization result, tool schemas, the public
  `list_connections` response, a two-row capped query on `sales` and denial
  of that query on `catalog`. The denied tool returns `isError=true` and
  `_meta.error` without structured data. The server exits 0 with empty
  stderr. The JSON-RPC envelopes are checked and discarded. For successful
  calls, verify that the text block decodes to the structured JSON, then
  omit the duplicate text and record the default `isError=false`.

Each check runs the v0.8.0 cases twice with fresh homes and requires
identical normalized captures. Installed CLI capabilities and plan checks
can grow and change order. The explicitly granted tool sets and required
input names can change order but must stay the same sets. New optional
fields are compatible. ZIP sizes and digests can change with encoding,
provided they match the archive created by the test.

The comparator tests exercise compatible additions and incompatible edits.
For instance, adding a CLI command is safe. Moving a mask to position 0
or changing the MCP query's SQL NULL to empty text fails at the respective
paths `$.delivery.stdout.metadata.masked_columns[0]` and
`$.mcp.stdout.query.structuredContent.rows[0][1]`.

## Review a refresh

1. Run the check above against the existing baseline. Investigate any
   failure before accepting a new contract.
2. Use a local checkout of the intended published source with the test
   harness and fixtures present. For v0.8.0, bring the two test files
   linked above and the JSON fixtures into the release source without
   changing production code. Run the command for the cases being reviewed.
   Each one writes a new candidate, prints its path and still checks the
   corresponding baseline.

   ```sh
   GOFLAGS=-p=2 GOMAXPROCS=2 GOPROXY=off go test -count=1 -v -run '^TestAgentJSONCompatibility$' ./internal/cli -args -capture-agent-json
   GOFLAGS=-p=2 GOMAXPROCS=2 GOPROXY=off go test -count=1 -v -run '^TestAgentJSONV080Compatibility$' ./internal/cli -args -capture-agent-json
   ```

3. Repeat the capture and compare the candidates with `cmp`. Review the
   diff against the matching file, for example
   `git diff --no-index internal/cli/testdata/json-compat/v0.8.0.json CANDIDATE`.
   Review each change in fields, types, values, codes, exits and streams.
   Check that every example is synthetic and contains no private paths,
   credentials, generated IDs or timestamps. Discard unapproved candidates.
4. After explicit review, give the approved file the new release name,
   update the baseline filename in the test and the provenance in this
   guide, then rerun the checks. Include the reviewed diff and the reason
   for any intentional compatibility change in the PR.
