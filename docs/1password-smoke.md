# Check 1Password profile resolution in a disposable vault

The [smoke command](../scripts/opsmoke) is disabled by default. A live run
requires separate operator authorization for a new disposable vault. Keep
it out of CI, agent sessions and recorded terminals. It never opens a
database, lists vaults or writes to 1Password.

## Test locally without 1Password

From the checkout on Unix, run the same fake-provider tests included in
`go test ./...`.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test -count=1 ./scripts/opsmoke
```

Each child process sees only a temporary fake `op` on its search path.
The tests cover missing consent, CI, scope checks, failures, redaction and
cleanup. Passing them provides no evidence of live access.

## Prepare the fixture after authorization

1. Use a private, disposable environment with a trusted Go toolchain and
   the official [1Password CLI](1password.md#set-up-privately) on an
   absolute `PATH`. Use a clean checkout of the revision under test.
2. In a test account, create a **new, empty vault** for this run. Never
   reuse a personal or customer vault. Create exactly one synthetic item.
   Start its title with `lazydb-smoke-` and add a unique suffix. Give it
   one unsectioned text field named `database_url` with this exact dummy
   value, including the reserved `.invalid` host.

   ```text
   postgres://smoke:synthetic@lazydb.invalid/fixture
   ```

3. Create a [service account](1password.md#run-unattended) with **read
   access only to this vault**. Check the grant privately. The harness
   cannot verify the token's full scope. Keep the token and the vault and
   item IDs private. Use IDs of 26 lowercase letters or digits, without
   names, URLs or field references.

## Run once in a private Bash terminal

Run from the repository root. This builds before reading hidden inputs.
The subshell discards the inputs on exit. Leave tracing, screen sharing and
session recording off. The provider receives the reference in its process
arguments, so use an isolated host.

```bash
(
  set +x
  set -eu
  umask 077
  work=$(mktemp -d)
  trap 'rm -rf -- "$work"' EXIT
  GOFLAGS=-p=2 GOMAXPROCS=2 go build -o "$work/opsmoke" ./scripts/opsmoke
  read -rs -p 'Disposable vault ID: ' LAZYDB_TEST_OP_VAULT_ID
  printf '\n'
  read -rs -p 'Synthetic item ID: ' LAZYDB_TEST_OP_ITEM_ID
  printf '\n'
  read -rs -p 'Read-only test service account token: ' LAZYDB_TEST_OP_TOKEN
  printf '\n'
  export LAZYDB_TEST_OP_VAULT_ID LAZYDB_TEST_OP_ITEM_ID LAZYDB_TEST_OP_TOKEN
  TMPDIR="$work" "$work/opsmoke" --live-disposable-vault
)
```

The command refuses to run if `CI` or `GITHUB_ACTIONS` is set. It clears
the inherited environment and uses temporary home, config and cache
directories. It passes only the test token for authentication. It runs
`op item list` for the selected vault and stops before reading any field
unless the single visible item matches the supplied ID and title prefix.

The harness saves and reloads two temporary [URL profiles](1password.md).
It resolves the fixture, requests a deliberately absent item in the same
vault and resolves the fixture again. Both reads must match the dummy URL.
The middle lookup must return no value and the exact redacted provider
error. An invalid URL or timeout fails the check. A provider refusal and
a transient provider failure can produce the same error.

## Clean up and record the result

On success or failure, revoke the disposable service account and remove
only the vault and item created for this run. The command removes its
temporary profiles on exit. After an interrupted run, verify cleanup in
the disposable environment. Investigate any failure privately.

After a separately authorized live run, record only the date, tested
commit, CLI version, pass or fail for profile resolution, unavailable item
and redaction, and whether cleanup was confirmed. Leave untested steps
marked as such. Keep the issue open until a sanitized live result is
recorded. Never attach transcripts, provider output, credentials, URLs,
references, names, IDs, screenshots or customer data.
