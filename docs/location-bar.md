# Jump from the location bar

Click the name on the active tab, press **Ctrl+B** then **.** (period),
or search for **Location bar** in **Ctrl+K**. Type part of a level or
name, use **Up/Down** and **Enter**, or click a row. **Esc** dismisses
the list. Clicking a different tab still switches to it.

| Level | Where it goes |
| --- | --- |
| Client | [Client workspaces](clients.md), with the current client selected when available. |
| Profile | [Home](home.md) on Profiles. A saved profile stays selected when both the client and profile still match. |
| Schema | The schema heading in Explorer, with its tables expanded. |
| Table | The current Data grid with its existing filters and selection. |
| Record | The selected table row in [record view](records.md), when a row is loaded. |
| Previous | A fresh read of the chosen page and record from this tab's history. |

Opening either directory leaves the current connection alone. Choose a
profile or tab explicitly to change targets. **Esc** returns to the same
draft. After jumping to Schema, Table or Record, **Backspace** restores
the previous focus once, until you change panels or load another page.
Jumping to Previous adds the departure point to the tab's history, so
**Backspace** takes you back there. **Ctrl+B** then **Backspace** still
[steps back through history](relationships.md#return-to-a-previous-row)
without adding a visit.

The bar retains **PROD** on guarded tabs. It uses public names, **demo**
or **Temporary** for an unnamed connection. Keep secrets out of names.
The path omits host, database path, credentials, row keys and cell values.
On a narrow screen the bar drops older visits and shortens names to fit.
Open the list to see the individual levels.

## Try a round trip

1. Run `LAZYDB_REDUCE_MOTION=1 lazydb --demo`. Press **j**, **l**, **o**,
   **O**, **Enter**, **j** to reach the second matching child order.
2. Open the location bar. The wide path includes
   `demo / orders › customers › main.orders`. Resize to 32×12. The
   compressed path reads `demo/main.orders`.
3. Type `previousorders`, then **Enter** to revisit the original
   order. **Backspace** restores the filtered child page and selection.
4. Press **:** and type a draft without executing it. Press **Ctrl+B**,
   **.**, type `schema` and press **Enter**. Press **Backspace** to
   resume editing. Click the active label and choose **Record**.

From source, print the wide and compact frames and exercise two saved
profiles over the same temporary SQLite table with this test.

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestLocation' -count=1 -v
```
