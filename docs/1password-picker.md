# Choose a 1Password field in Connections

Use one field containing a [complete server database URL](1password.md).
For example, put the URL in the `database_url` field of the `Orders` item
in the `Work` vault. Use public names for the vault, item and field.
Anyone looking at the terminal can see these labels.

1. [Sign in privately](1password.md#connect-from-a-terminal) before
   starting `lazydb`. If a database is already open, press **c** in the
   browser to open Connections.
2. Press **a**, name the profile `orders-prod`, and select **1Password**.
3. Press **Enter** to browse. Choose **Work**, **Orders**, then
   **database_url**. At each step, type to filter by label or ID, use
   **Up/Down** to move, and press **Enter** to select. **Ctrl+U** clears
   the filter. Check the selected ID when labels repeat.
4. Review the selection. Press **Space** to enable **Production** if this
   profile should require SQL confirmation. Press **Ctrl+Y** to save and
   connect. The profile stores the name, production setting and a public
   `op://` reference built from the three IDs.

**Shift+Tab** goes back one step. **Esc** cancels the new profile.
Both stop a pending lookup. **F2** switches to manual entry, including
before the first lookup. Type or paste a public reference such as
`op://Work/Orders/database_url` and press **Enter** to review. Never paste
the database URL itself. Manual entry validates the reference offline.
The connection attempt still needs an authenticated `op` session.

## What the picker reads

Browsing runs [`op vault list`](https://developer.1password.com/docs/cli/reference/management-commands/vault/),
then [`op item list` and `op item get`](https://developer.1password.com/docs/cli/reference/management-commands/item/)
for the chosen vault and item. The CLI can include field values in the
item JSON. lazydb discards those properties and passes only IDs and safe
labels to the picker. It uses the ID for unsafe or missing labels. Filters
are local. The picker never calls `op read`. Only the connection attempt
reads and checks the selected URL.

Each lookup allows 10 seconds, 2 MiB of output and 4,096 choices. If no
choices appear, check the CLI installation, session and vault permissions
privately, then press **Enter** to retry. For oversized lists or ambiguous
IDs, use **F2** with a verified reference. A failed connection leaves the
saved profile available for another attempt.
