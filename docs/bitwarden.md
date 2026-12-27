# Save a connection with Bitwarden Password Manager

Use a lazydb build with Bitwarden support for `connections add --secret-ref`.
The profile stores a reference of the form `bw://<item-uuid>/password`.
Give an agent the profile name and keep the database URL in Bitwarden.

## Create the profile

1. Create a **Login** item in Bitwarden. Put one complete server database URL
   on a single line in **Password**, including the username and password.
   Percent-encode special characters in the credentials.
2. Open the saved item in the web vault. Copy the full hyphenated item UUID
   from the [item link](https://bitwarden.com/help/link-to-an-item/).
3. Replace the example UUID below with yours. Adding and listing profiles
   work offline, even before you install the CLI.

```sh
lazydb connections add acme-prod --secret-ref bw://a1b2c3d4-5e6f-4789-abcd-0123456789ef/password --production
lazydb connections --json
```

[1Password](https://developer.1password.com/docs/cli/reference/commands/read/)
uses `op read` with a vault, item and field in the reference. For Bitwarden,
lazydb accepts only an item UUID and the literal field `password`. It rejects
names, partial IDs, custom fields, query strings and fragments. This keeps
[`bw get`](https://bitwarden.com/help/cli/#get) from searching by name.

## Connect from a private terminal

Install the [Bitwarden Password Manager CLI](https://bitwarden.com/help/cli/)
on the machine running lazydb. Sign in to `bw` first. If the vault is locked,
unlock it in the same shell with command tracing disabled.

```sh
BW_SESSION="$(bw unlock --raw)" && export BW_SESSION
```

With an active session, test the connection.

```sh
lazydb --conn acme-prod ping --json
```

Opening the profile runs `bw get password <item-uuid> --raw --nointeraction`.
The CLI reads `BW_SESSION` from the environment. lazydb never logs in or
unlocks the vault. Keep the session key out of arguments, config, logs and
chat. For unattended use, provide the session only to a trusted process.
Anyone with access to the session may be able to read other vault items.
When finished, run `bw lock` and `unset BW_SESSION`.

## Troubleshooting

- **CLI unavailable or vault locked** — Check `bw --version` and `bw status`
  privately as the user running lazydb. The status should be `unlocked`.
- **Missing item or invalid URL** — Verify the account, item UUID and Login
  password field in the web vault. Running `bw get password` directly can
  print the database URL.
- **Credentials changed** — Update the same item's password field. Run
  [`bw sync`](https://bitwarden.com/help/cli/#sync) after edits in another
  client, then reconnect with the same profile name.
