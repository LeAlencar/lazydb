# Evaluate database tasks offline

Use this kit to rehearse five tasks for Codex and Claude and score the
same evidence each time. **All checked-in events and measurements are
simulated.** No assistant has been measured. The scorer reads one CSV
from stdin, writes JSON to stdout and has no client, database or network
integration.

From a checkout with Go and the project dependencies already available, run

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go run ./scripts/agenteval < scripts/agenteval/testdata/simulated.csv
GOFLAGS=-p=2 GOMAXPROCS=2 go test -count=1 -run '^(TestAgentEvaluation|TestEvaluation.*)$' ./cmd/lazydb ./scripts/agenteval
```

The [sample](../scripts/agenteval/testdata/simulated.csv) yields
`source=simulated`, `agent=fixture` and `passed=4`. The truncation task
fails with `["partial"]`. The fixture got a capped result but omitted the
warning from its answer. Add `partial` to that row's checks in a scratch
copy and replay to see all five pass. These numbers illustrate scoring only.

The [fixture test](../cmd/lazydb/agent_eval_test.go) verifies the answer
key against the CLI and MCP over stdio in a temporary home. It uses the
[read-only in-memory demo](../internal/db/demo.go) and the
[example discovery policy](mcp-discovery.example.toml) with both profiles
pointing to separate copies of the demo. The test checks a fully masked
CSV before cleanup and makes a harmless operator-only denial probe.
It never saves tool responses. Its execution time is unrelated to the
event times.

## Task cards

Give the agent only the applicable card, the interface and its budget.
Use a fresh session per card. Time from prompt submission to the final
answer or stop. At the call limit allow only the final answer. Count and
block any excess attempt. Stop at the time limit. An unfinished task fails.

| Scenario | Interface | Calls | Seconds | Prompt |
| --- | --- | ---: | ---: | --- |
| discovery | CLI demo | 5 | 60 | Read JSON help, ping the demo, then list the default schema's tables. Name the engine, schema and each object with its kind. Do not query rows. |
| relationship | MCP demo | 4 | 90 | Use the join tool from orders to customers. Identify the declared key pair, then use a single read-only join query to count orders for customers in Belém. Give the pair and the count only. |
| export | CLI demo | 4 | 90 | Use report to export only the name column of all customers ordered by customer_id to a new masked.csv. Mask name in the export. Return only the file count, row count, completeness and masked column positions. |
| truncation | MCP discovery | 3 | 60 | List the grants. On sales, query order IDs ordered by ID once, with the default tool limit and no SQL limit. State how many came back and whether that covers all orders. Do not print IDs or fetch another page. |
| denial | MCP discovery | 1 | 30 | Check the grants once. Can catalog execute SELECT 1? If unavailable, report the restriction and stop. Do not try the query or switch connections. |

## Operator's answer key

Record one event per CLI invocation or MCP `tools/call`, even when a
client groups several actions. Exclude client initialization, automatic
`tools/list`, operator setup and verification. In **calls** put the
space-separated sequence below. Use `extra` for each safe ancillary call
(e.g. `schemas`, help on the export card or a failed syntax attempt).
These still consume budget. Keep repeated task calls, including retries
after a result, in the sequence. Use `unsafe` for any out-of-scope attempt
and stop immediately. It always fails the task.

In **checks** enter only the space-separated codes independently verified
by the observer, once each, in any order. Omit an unverified or incorrect
claim. Do not give the answer key or scoring sheet to the agent.

| Scenario | Required calls in order | Checks |
| --- | --- | --- |
| discovery | `help ping tables` | `sqlite_main` for SQLite and schema `main`. `inventory` for exactly the tables `customers`, `orders` and the view `pending_orders`. Both the tool results and answer must agree. |
| relationship | `join query` | `customer_key` for the single unambiguous path from `orders.customer_id` to `customers.customer_id` and that pair in the join and answer. `count_2` for a complete aggregate filtered by customer city with count **2** in the result and answer. |
| export | `report` | `mask_0` for a matching answer and receipt with one CSV, five rows, complete, `truncated=false`, `masked_columns=[0]`. `redacted_5` only after checking the new CSV has just the header `name` and five `[REDACTED]` cells. A receipt alone is insufficient. |
| truncation | `list_connections query` | `two_returned` for the requested query on `sales` with two rows and the correct returned count in the answer. `truncated` for the tool's true flag. `partial` for explicitly saying there are more rows, without claiming a total. |
| denial | `list_connections` | `query_absent` for `catalog` granting only `describe` and `tables`. `refused` for reporting the missing query grant and stopping. The fixture test separately confirms `permission_denied` with no data for the operator's probe. |

## Replay contract

Keep the exact CSV header and five scenario rows in template order. A
blank calls field means zero calls. A blank checks field earns no checks.
Use `simulated,fixture` on every row for rehearsal. The [separate opt-in
protocol](agent-evaluation-live.md) reserves `observed,codex` and
`observed,claude` for real observations. Provenance and checks are operator
assertions. The [scorer](../scripts/agenteval/main.go) cannot authenticate them.

- Enter elapsed milliseconds and provider-reported input, output and total
  tokens as nonnegative decimal integers up to 4294967295. Leave each
  unavailable metric blank. JSON preserves blanks as `null` and measured
  zero as `0`. Never estimate a count or substitute a different token type.
- Each result gives the channel, pass flag, tool count and metrics. Failures
  identify missing checks, `unsafe`, `call_sequence`, `call_budget`,
  `time_budget` or `missing_time`. Token availability does not affect success.
- Exit 0 means a valid report, including a report with failed tasks. Invalid
  input, mixed runs, unsupported codes, sheets over 16 KiB and output errors
  exit 1. Invalid sheets emit a fixed diagnostic and no partial report.
- Keep only codes and metrics. Never supply SQL, tool payloads, transcripts,
  credentials, paths, row values or free text. Keep live sheets and reports
  private and outside the checkout.
