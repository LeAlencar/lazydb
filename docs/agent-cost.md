# Measure what a client reads

Run five fixed tasks against the CLI and MCP stdio server in fresh temporary
homes. The [fixture client](../cmd/lazydb/agent_cost_test.go) uses only
`--demo`, the in-memory SQLite dataset. No saved profiles, network, model,
telemetry or client transcripts are involved. These are exact UTF-8 byte
counts. They give no estimate of model tokens, price, latency or success rate.
The [scoring kit](agent-evaluation.md) and [opt-in live study](agent-evaluation-live.md)
have their own call and evidence rules.

## Replay and compare

From the repository root with Go dependencies cached and `jq` available, run

```sh
export GOFLAGS=-p=2 GOMAXPROCS=2 GOPROXY=off
work=$(mktemp -d)
go test -count=1 -run '^TestAgentCost' ./cmd/lazydb -args -agent-cost="$work/current.json"
base=cmd/lazydb/testdata/agent-cost-v0.8.0.json
jq -s '
  .[0].journeys as $base | .[1].journeys | to_entries[] |
  .key as $task | .value.total as $now |
  {task: $task, calls: $now.calls, bytes: $now.bytes,
   delta_calls: ($now.calls - $base[$task].total.calls),
   delta_bytes: ($now.bytes - $base[$task].total.bytes)}
' "$base" "$work/current.json"
jq '.journeys.recovery.stages' "$work/current.json"
```

The test runs the CLI entry point in subprocesses. It repeats the entire
replay and requires identical JSON before creating the requested new file.
With no `-agent-cost` it runs the same checks without writing a summary.
Pass `-skill-binary=/absolute/path/to/lazydb` after `-args` to exercise a
trusted local executable instead. The summary reports `schema_version` 1,
the comparison's `reference_version` and the measured build's `version` from
the compact index. Deltas above are current minus reference. Compare the
same build labels when isolating a code change. For example, the shorter
`dev` label saves three bytes per CLI help or index response versus `v0.8.0`.

## Measurement boundary

Each journey starts cold. Each stage aggregates `calls` and `bytes` and each
journey's `total` is the sum of its stages. Only responses used by the
fixture count. Requests, prompts, local validation work, temporary files,
the summary itself and the second replay are excluded.

- CLI counts one call per invocation. Read stdout on success and stderr on
  the expected usage error, including JSON escaping and the final newline.
  Read the [compact index](command-help.md) once per task and scoped help
  once per needed command path. Stop on missing or ambiguous operations.
- MCP counts three requests per task. Read the decoded `instructions` from
  `initialize`, the complete `tools/list` result serialized as compact JSON
  by Go's `encoding/json`, then the single JSON text block from `tools/call`.
  Exclude protocol framing, notifications, other handshake fields and the
  duplicate structured result. The list must fit one page and advertise the
  requested tool exactly once. This client counts the guidance even if an
  interactive client might cache it.

## Local reference

The [recorded summary](../cmd/lazydb/testdata/agent-cost-v0.8.0.json) used
Linux amd64 and `make build VERSION=v0.8.0` at release source
`333f5a98b24a61563be939d98293e4b811581c31`. Run the command above with
`-skill-binary="$PWD/bin/lazydb"` after `-args` to measure that build.
There is no size threshold in CI.

| Task | Interface | Calls | Bytes | Decision checked |
| --- | --- | ---: | ---: | --- |
| schema | CLI | 7 | 19,195 | Ping, list tables in `main`, describe `orders` and find its key columns |
| join | MCP | 3 | 20,204 | Accept only the complete, unambiguous direct path from `orders` to `customers` on `customer_id` |
| preview | MCP | 3 | 19,817 | Read two cities ordered by customer ID and require `truncated=true` |
| delivery | CLI | 5 | 22,653 | Export five masked names with `report --require-complete` and check the manifest with `report verify --require-mask 0` |
| recovery | CLI | 4 | 12,489 | Read `invalid_input` and `correct_input` for a zero limit, then retry once with two rows |

For example, preview reads 184 instruction bytes, 19,547 tool list bytes
and 86 result bytes. Recovery reads the same result with a trailing newline
after a 111-byte diagnostic. Both use
`SELECT city FROM customers ORDER BY customer_id` with a client limit of two.
A partial result stays partial. Delivery separately checks the CSV header
and every redaction as an operator check outside the measured responses.
