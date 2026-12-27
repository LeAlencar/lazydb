# Favorite tables, views and SQL

Try it with the bundled database.

```sh
lazydb --demo
```

1. Press **Ctrl+S** on the open `main.orders` table to star it.
2. Press **Ctrl+K**, type `pending_orders` and press **Ctrl+S** on the view.
   The star appears beside its name. Press **Esc**.
3. Press **Ctrl+K** and type `*pnd` to find the view among your favorites.
   Press **Enter** to open it.
4. Restart the demo. Press **Ctrl+K** and type `*` to list both stars.
   Use the arrows and **Ctrl+S** to remove one.

You can also toggle a star on the highlighted Explorer object or a table or
view in a `#` catalog search. The palette offers **Search favorites** and
**Add to favorites** or **Remove from favorites** for the focused object.
**Esc** closes the palette without opening anything.

With [SQL history](history.md) enabled, the same group includes the statements
you starred in **F3** or **Ctrl+K** then `@`. **Enter** replaces the editor
draft with the saved SQL without running it. **Ctrl+S** in Favorites clears
the SQL star and keeps the statement in history. Ungrouped profiles sharing
one resolved connection can share SQL. For [client workspaces](clients.md),
both SQL history and object stars also follow the client and profile name.

## Scope and storage

Object stars work even when history is off. They follow the exact profile
name, resolved connection, SSH route and catalog. A one-off connection has
its own scope. Changing credentials, renaming a profile or switching databases
can give you a different list. Schema, object name, letter case and kind
(table or view) must match. Before opening an object, lazydb checks the live
catalog. A missing or inaccessible entry stays removable. If the object was
renamed, remove the old star and star the new name.

The first object star creates `favorites.db` beside the configuration file
shown by `lazydb config path`. It stores a target fingerprint, plain-text
schema and object names, and the object kind. It contains no connection
strings, row values or saved SQL. On Unix the file is private to the owner
(mode `0600`). Windows uses directory permissions. To clear all object stars,
close lazydb and remove `favorites.db`. Starred SQL stays in `history.db`.
