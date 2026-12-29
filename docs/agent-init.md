# Set up a project for Codex or Claude Code

Put a trusted `lazydb` on PATH. Use a project you control, with the client
closed. This example uses a temporary directory and the in-memory demo.
Choose `claude` for Claude Code or `codex` for Codex.

```sh
project="$(mktemp -d)"
client=codex
lazydb agent init --client "$client" --output-dir "$project" --demo
lazydb agent init --client "$client" --output-dir "$project" --demo --apply
lazydb agent init --client "$client" --output-dir "$project" --demo --json
```

The first command previews the files, server entry and tool list. Only
`--apply` writes files. In this clean project the last command should show
`unchanged` for both files. Review the generated entry before opening the
project in the client. Check the client's trust and approval prompts and
verify the actual tools with `tools/list`. Try this task.

> Use the lazydb skill and only the lazydb MCP server. Count the rows in
> orders and return just the count.

The demo has **7** orders. The [regression test](../internal/cli/agent_test.go)
parses each generated configuration and runs the demo query over local
MCP stdio with no model or installed client.

## Project files

| Client | Portable skill | Project MCP configuration | Entry |
| --- | --- | --- | --- |
| Codex | [`.agents/skills/lazydb/SKILL.md`](https://developers.openai.com/codex/skills/) | [`.codex/config.toml`](https://developers.openai.com/codex/mcp/) | `[mcp_servers.lazydb]` with `command` and `args` |
| Claude Code | [`.claude/skills/lazydb/SKILL.md`](https://code.claude.com/docs/en/skills) | [`.mcp.json`](https://code.claude.com/docs/en/mcp#project-scope) | `mcpServers.lazydb` with `type` set to `stdio`, `command` and `args` |

The binary embeds the [portable skill](../skills/lazydb/SKILL.md).
Codex loads project MCP settings in trusted projects. Claude Code normally
asks before using project servers interactively. Unattended sessions can
load them without a prompt. Review changes before sharing a project.
Initialization never starts a client, edits approval or trust settings,
opens a database, reads a keyring or runs a credential provider.

Use an existing directory other than your home or a filesystem root.
Keep the project stable during setup. The command checks both destinations
before writing, rejects symlinks at the project root or in managed paths
and reads regular files up to 1 MiB. New files use mode `0600` and new
directories use `0700` where supported. Publishing requires hard links.

- **create** means a missing file. Repeat with `--apply` to create it.
- **unchanged** means the skill or import snippet matches byte for byte,
  or the existing server has equivalent arguments and settings.
- **manual_import** leaves the existing configuration untouched. For Codex,
  merge the table from `lazydb-mcp.toml` into `.codex/config.toml`. For
  Claude Code, copy only the `lazydb` member from `lazydb-mcp.json` into
  the existing `mcpServers` object, creating the object if needed. Repeat
  the preview and check for `unchanged`. Keep all other settings.

Malformed TOML or JSON, duplicate keys, a conflicting server (including
extra settings on that entry), a different skill or a conflicting import
file stop setup. Review conflicts manually or choose a fresh directory.
The check covers file syntax, server mappings and the lazydb entry.
The client validates its other settings. After an interrupted write,
repeat the preview before retrying.

## Choose one target

Each command below previews a different setup. Use a separate project for
each. Profile names and absolute policy paths appear in the plan and client
files, so use public names and paths without sensitive details.

```sh
lazydb agent init --client codex --output-dir . --conn analytics
lazydb agent init --client claude --output-dir . --policy /operator/catalog.toml
lazydb agent init --client codex --output-dir . --discovery /operator/connections.toml
```

- `--demo` and `--conn NAME` use the [default tools](mcp.md#default-tools),
  including `query`. Use a restricted database role. The operator must
  already have saved the exact profile. Use a public name suitable for
  [profile import](connections-import.md), without aliases or URLs.
- `--policy FILE` checks a [fixed policy](mcp-policy.md) and its exact
  saved profile offline. Only explicitly granted tools appear. An empty
  tool list stays empty. A granted `run_report` can write masked files.
- `--discovery FILE` lists the union of active [discovery grants](mcp-discovery.md)
  and `list_connections`. Check each public connection's own tool list.
  Expired and empty grants stay hidden. Discovery defers profile lookup
  until an authorized call.

The generated arguments reference existing policies by absolute path.
Keep policies, report templates, credentials and the launcher under operator
control. Check the effective grants again at session start. Runtime expiry,
profile availability, masks, report files and limits still apply. A client
with unrestricted shell or configuration access can bypass MCP boundaries.
The command creates no grants, copies no connection settings or environment
values and never falls back to `LAZYDB_DSN`.

## Automation and removal

`lazydb help agent init --json` describes flags and schemas. Piped output
defaults to JSON. Read `applied`, `directory`, `files[].path`, `files[].action`,
`mode`, `tools`, optional per-connection `connections` and the new entry in
`mcp_config`. Follow `import` when present, even if `applied` is true.
`next` and `remove` describe verification and cleanup. Exit 2 indicates
invalid arguments or a target problem. Exit 1 indicates a project or
runtime failure. JSON errors go to stderr.

To remove the setup, close the client. Remove only the server entry you
added and the unchanged skill and import snippet you created. You can
delete a generated configuration file if it still contains only that entry.
Keep pre-existing files, unrelated settings and operator policies. Remove
empty directories you created and reload the project.
