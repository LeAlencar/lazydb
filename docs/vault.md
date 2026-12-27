# Use a database URL from HashiCorp Vault KV

Store one complete [server database URL](../README.md#connect) as a string
in a dedicated Vault KV secret. Give the database account only the privileges
needed for the task. Share the lazydb profile name with the agent.

## Set up access

Install the official [Vault CLI 1.11 or later](https://developer.hashicorp.com/vault/docs/commands/kv)
on the machine running lazydb. Configure the server address, TLS trust and
namespace through the Vault CLI. For personal use, authenticate privately
before connecting. For unattended use, arrange for the CLI to retrieve a
short-lived token without a prompt, for example through a trusted
[token helper](https://developer.hashicorp.com/vault/docs/commands/token-helper).
lazydb never runs `vault login`.

Grant the identity [read access](https://developer.hashicorp.com/vault/docs/concepts/policies)
to the exact secret path. The CLI selects a field after reading the secret,
so the identity can read every field at that path. Keep unrelated credentials
in separate secrets. No list or write access is needed.

| KV engine | Profile reference | Policy path |
| --- | --- | --- |
| v2 | `vault://secret/clients/acme/orders#database_url` | `secret/data/clients/acme/orders` |
| v1 | `vault://legacy/orders#url` | `legacy/orders` |

For the [KV v2 example](https://developer.hashicorp.com/vault/docs/secrets/kv/kv-v2/cookbook/read-data),
the policy includes the API's `data/` segment. Omit that segment from the
reference. For KV v1 use the second policy path in the same rule.

```hcl
path "secret/data/clients/acme/orders" {
  capabilities = ["read"]
}
```

## Save and use the profile

In a private terminal with a Vault-enabled build of lazydb, save the
reference and use the profile name to check the connection.

```sh
lazydb connections add acme-orders --production \
  --secret-ref 'vault://secret/clients/acme/orders#database_url'
lazydb --conn acme-orders ping --json
```

The profile's `secret_ref` stores the reference. Keep tokens, passwords and
server settings out of it. The mount, key and field names may appear in
shell history and process arguments. Choose names that contain no secrets.

Use `vault://<mount>/<key-path>#<field>` with a single mount name and one
or more slash-separated key segments. Each name, including the field, starts
with an ASCII letter, digit or `_`. Subsequent characters may also include
`.` and `-`. Case is preserved. The reference is limited to 4096 bytes.
Spaces, percent escapes, query strings and inline options are rejected.

Validation, profile listing and dry runs work offline. At connection time
the first example maps to
[`vault kv get`](https://developer.hashicorp.com/vault/docs/commands/kv/get)
with `-mount=secret`, `-field=database_url` and `clients/acme/orders` as
separate arguments. Running that command directly would print the database
URL. After rotation, reconnect to read the latest value. If access expires,
renew it outside lazydb and retry by profile name.

An agent with shell access under the same identity can also use the Vault
CLI directly. To limit an agent to database queries, expose only the
[read-only MCP tools](mcp.md) for that profile and keep shell access separate.
