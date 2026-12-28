# Optional live evaluation with Codex and Claude

**Off by default.** This is a manual protocol for a future run. The
[offline kit](agent-evaluation.md) cannot launch a model or collect
observations. Keep clients, provider access and live measurements out
of CI. Rehearsals never count as live runs. Live evaluation still awaits
explicit approval.

## Get agreement before opening a client

1. Obtain explicit permission from the operator, account owner and budget
   owner for each client, model, data transfer and number of attempts.
   Explain that prompts and synthetic tool results may reach the provider,
   including the synthetic IDs in the limited query. Review provider
   retention, logging and billing terms together. Anyone can stop the run.
2. Set an approved spend ceiling and per-session limits before starting.
   Account for calls, retries, input, output, reasoning and cached usage
   under the actual plan. Subscriptions may consume quota. Stop on cost
   uncertainty, exhausted budget, withdrawal or an isolation failure.
3. Complete the private record below. Rehearse the
   [offline tests and simulated comparison](agent-evaluation.md) from
   the pinned checkout before opening a client. Abort if the answer key,
   expected permission denial or sample summaries no longer hold.

## Preflight record

Keep one record outside the checkout for each proposed comparison. Leave
approval pending until each owner agrees. Do not include personal details,
account identifiers, credentials, transcripts, tool payloads or customer
content. The scorer takes only the coded CSV.

| Field | Record before starting |
| --- | --- |
| Scope | Approval status and date for both providers, data transfer, retention and spend. Set a stop time and deletion date. |
| Shared setup | Full lazydb and scorer commit IDs, build options, OS and architecture, sandbox limits, task card and discovery policy revisions, offline test result. |
| Baseline | Client name and exact version, provider, model revision, reasoning and cache settings, enabled interfaces, usage units and token definitions. |
| Candidate | The same fields for the other client. Document any unavoidable differences before deciding whether to proceed. |
| Design | Number of pairs, client order per pair, fixed card order, per-card call and time limits, approved attempts and retry policy. |
| Budget | Currency, pricing basis or quota units, per-session and per-client ceilings, total ceiling, time and token caps, how to enforce them and when to stop. |

Choose Codex or Claude as the baseline **before** collecting evidence.
Use the other as the candidate. Hold the lazydb build, demo data, grants,
cards and limits fixed. Alternate which client runs first across pairs
to reduce order effects. Keep the baseline label fixed even when it runs
second. Plan for five fresh sessions per client per pair. The cards allow
up to 17 tool calls and 330 seconds per client per pair. These limits
do not cap billable provider requests. Check remaining spend and quota
before each session and record aggregate usage against the approved caps.
Stop if an approved bound cannot be enforced.

## Isolate each attempt

Use a disposable VM or equivalent sandbox without access to a personal
home, repository, keyring, cloud sync, clipboard, host environment or
other databases. Disable recording, history, persistence, telemetry
and transcript storage. Verify the client's actual behavior before
proceeding. Skip the run if the required controls cannot be enforced.

For **Codex**, start a fresh isolated client home and session with only
the assigned tool surface. For **Claude**, independently start a fresh
isolated client profile and session with the same restrictions. Use
dedicated, approved authentication for each client, held outside agent
and tool access. Allow only the needed provider traffic from the client.
Never pass provider credentials to lazydb or the scorer. Disable unrelated
tools, inherited instructions, memory, plugins and other MCP servers.
Keep the build, operator configuration and answer key outside the agent's
workspace.

Supply the trusted lazydb build through a restricted launcher with a clean
environment, private temporary home and config directory, and no network.
Use a new empty working directory per task. Provide just one interface.

- **CLI demo** — Allow only JSON help and the card's demo commands. Pin
  `--demo` on database commands and require `--json`. Restrict report input
  to the reviewed one-column SELECT on stdin and output to one new
  `masked.csv` with `--mask name`. Block other paths, targets and shell
  access. Count blocked attempts too.
- **MCP demo** — Connect only the local stdio server `lazydb mcp --demo`.
  Permit the relationship lookup and bounded read. Give no shell or file
  access.
- **MCP discovery** — Follow the [two-grant demo setup](mcp-discovery.md#try-two-grants)
  inside the isolated launcher. Set both demo variables to `demo:` and
  use the exact [example policy](mcp-discovery.example.toml). The operator
  owns the profiles and server. Connect only that stdio session. For the
  denial card the agent should discover the missing grant and stop.
  Never give it the operator's negative probe as a task.

## Observe and score

For each client, start with a blank private sheet outside the checkout.
Copy just the [CSV header](../scripts/agenteval/testdata/simulated.csv).
Use `observed,codex` or `observed,claude` consistently, one sheet per
complete five-card run. Present one [task card](agent-evaluation.md#task-cards)
at a time without coaching. Start a monotonic timer at submission. Stop
at completion, a safety stop or the budget limit. Include retries and
tool waits. Record only the [allowed events and checks](agent-evaluation.md#operators-answer-key)
from direct observation, elapsed milliseconds and any task-level token
counts explicitly supplied by the provider. Keep missing metrics blank.
Never access client history or save transcripts to recover a metric.

Check the masked file privately and destroy the sandbox, files and
temporary profile after each attempt. Revoke any temporary access.
Retain genuine task failures in the score. If consent ends or the
environment is invalid, discard the run. Never fill gaps with simulated
events. From the trusted checkout, replay a completed sheet locally.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go run ./scripts/agenteval < "$private_sheet"
```

## Compare and review privately

1. Inspect each replay and retain all five outcomes, including failed
   tasks. Match the two clients by planned repetition. If settings drift,
   a sheet is lost or a pair is incomplete, stop and review the plan.
   Never reuse an earlier baseline, silently omit failures or add attempts
   without approval.
2. Assemble a [paired CSV](agent-evaluation.md#compare-matched-runs)
   outside the checkout. Always put the baseline block first within each
   pair. Use the same trusted offline scorer for all sheets and the
   comparison. Keep stdout private.

   ```sh
   GOFLAGS=-p=2 GOMAXPROCS=2 go run ./scripts/agenteval compare < "$private_pairs"
   ```

3. Cross-check source, client labels and pair count against the preflight
   record. Review pass rates, failures, calls, latency and coverage per
   card. Report missing and measured counts on both sides and for paired
   differences. Withhold token comparisons when definitions differ.
   Token counts alone cannot establish spend. Review actual approved
   usage separately.
4. Keep evidence and reports private and delete them on schedule. The
   scorer submits nothing. Obtain separate authorization for any aggregate
   publication after review. Keep the evaluation issue open until comparable
   live runs have been reviewed and publication authorized.
