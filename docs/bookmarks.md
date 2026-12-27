# Query bookmarks

Save a draft by name without running it. **Ctrl+K** → **Save query bookmark**
takes the whole SQL editor, including comments and literals. **Ctrl+B** then
**m** opens bookmarks for the active profile. This works with
[SQL history](history.md) off.

## Try it in the demo

From the source checkout, start the in-memory demo. The temporary config
directory in this shell example keeps the demo bookmarks separate on Linux.

```sh
XDG_CONFIG_HOME="$(mktemp -d)" go run ./cmd/lazydb --demo
```

Press **:** to focus SQL, then **Ctrl+R** to clear the sample draft. Paste
this query into the editor.

```sql
SELECT id, status, total
FROM orders
WHERE status = {{status:text}} AND total >= {{minimum:int}}
ORDER BY id;
```

1. Press **Ctrl+K**, type `save query bookmark` and press **Enter**. Enter
   `Order totals`, `Sales/Orders` and `Find orders by status and minimum total`,
   pressing **Enter** after each field. Review the SQL and the plain-text
   storage warning. **Ctrl+Y** saves this one bookmark. **Esc** cancels.
2. Press **Ctrl+R** and type `SELECT 'keep me'` as an unsaved draft.
   Press **Ctrl+B** then **m**, type `sales` and press **Enter** to review.
   No query runs. Press **Enter** again to see the draft replacement
   confirmation, then **Esc** to keep the draft.
3. Find the bookmark again. From its review press **F5**. Enter `paid`
   and `50`, pressing **Enter** after each. Review the connection, SQL
   placeholders and bound values. Press **Ctrl+Y** to run. The result
   contains orders 101, 102, 104 and 106. The draft still says
   `SELECT 'keep me'`.
4. To remove the example, reopen its review, press **Ctrl+D** and confirm
   with **Ctrl+Y**. This leaves the editor and results alone.

![The demo bookmark review shows the folder, description, typed markers and actions](images/query-bookmark.png)

## Review, open or run

Choose **Search query bookmarks** in **Ctrl+K** or use **Ctrl+B** then **m**.
Type to search names, folders and descriptions. Use **↑** and **↓** to select
a match, then **Enter** to review it. Use arrows or **PgUp** and **PgDn** to
scroll. **Esc** cancels before confirmation.

- **Enter** in review loads the SQL into the editor without running it.
  An existing different draft requires **Ctrl+Y** to replace. This applies
  even when the editor is hidden. The original markers remain editable.
- **F5** in review runs one read-only statement after prompting for parameters
  and confirming with **Ctrl+Y**. The draft stays intact. The usual
  [driver restrictions](../README.md#read-only-query-limits), 1,000-row
  limit, two-minute timeout and **Ctrl+X** cancellation apply.
- In the SQL editor, **F5**, **Ctrl+Enter** and **F6** also prompt for typed
  markers. The confirmation includes the target and shows **PROD** on
  production profiles. Ordinary SQL without markers follows the regular
  editor rules and can write on a writable connection.
- **Ctrl+D** in review asks to delete the bookmark. **Ctrl+Y** confirms.

## Names and parameters

Names are unique across all folders in a profile. They ignore case and
equivalent Unicode spellings. Use 1–80 printable characters without slashes,
leading or trailing spaces, or the names `.` and `..`. Folders are optional.
Join folder names with `/` up to 160 characters total. The optional description
fits 512 printable characters. Bookmarks hold up to 64 KiB of SQL each and
each profile can hold 256 bookmarks. A duplicate never replaces an entry.

Use [report template syntax](report-templates.md#definition-and-value-rules).
Write `{{name:type}}` at an unquoted value position. Repeating the same
marker asks once and binds the same value at each occurrence. Native
placeholders and mixed types for one name are rejected. Enter one printable
line per prompt. Use `text` for strings including empty text, `int` for signed
64-bit decimal integers, `bool` for `true` or `false`, `date` for `YYYY-MM-DD`
or `month` for `YYYY-MM`. The driver receives values separately from the SQL.
Keep table names, column names and sort directions in the reviewed SQL.

## Privacy and scope

**The SQL and bookmark details are local plain text.** Keep secrets out of
them. Only confirming a save writes a bookmark. Searching an empty collection
creates no file. The SQLite file `bookmarks.db` lives beside `config.json`.
On Unix lazydb creates it with mode `0600` and refuses group or other access.
On Windows protect the containing directory. Backups can retain deleted data.

Use a saved profile or the dedicated demo. A one-off URL or file cannot access
bookmarks. A fingerprint covers the profile name, resolved connection and SSH
route. Two profiles using the same database have separate collections. Changing
a profile name, password, target or route may start a new collection.

Runs from review and typed editor runs skip persistent history. Parameter
inputs are shown in the confirmation and may appear in results or exports.
Bookmark storage excludes those inputs, result rows and connection settings.
Opening SQL in the editor also makes it a draft, subject to your separate
[session settings](sessions.md).
