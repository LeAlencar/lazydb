# Edit repeated SQL names

Run `lazydb --demo`, press **:** to focus SQL, then **Ctrl+B**, **a** to
open a blank [buffer](sql-buffers.md). Paste this draft.

```sql
SELECT city, city FROM customers ORDER BY city
```

1. Leave the caret just after the final `city`. **Alt+N** highlights that
   name and wraps to the first match. The SQL header shows **2 cursors**.
2. Press **Alt+N** again to include the remaining `city`. Check the three
   highlights, then type `name`. The draft becomes
   `SELECT name, name FROM customers ORDER BY name`.
3. Press **Esc** to keep the edit and continue at the original occurrence.
   **Ctrl+Z** restores the original draft, caret and selection in one step.

If your terminal handles **Alt+N**, open **Ctrl+K** and choose **Select next
occurrence**. **Clear secondary cursors** returns to the primary cursor.
Before typing, clearing leaves the original caret or Shift selection intact.

## Matching and editing

- **Alt+N** matches whole names made of Unicode letters, marks, numbers,
  underscores and dollar signs. Use **Shift+arrows** to select an exact
  substring instead, including spaces, punctuation or several lines.
- Matches are case-sensitive and include text in comments and strings.
  Review the highlights before editing. The view follows each new match.
  Matching skips overlaps, duplicates and partial grapheme clusters.
- Select all the occurrences you want before editing. Typing, **Enter**,
  paste and snippets replace all the highlighted ranges. Continue typing
  at the resulting carets. **Backspace** and **Delete** remove each range
  or one adjacent grapheme at each caret. Coincident carets merge.
- Use terminal paste or **Ctrl+V**. Each caret receives the entire text.
  CRLF becomes LF. A combined edit must fit in 1 MiB and 10,000 lines.
  Use UTF-8 and spaces for indentation. If the editor cannot preserve an
  edit, the entire draft stays unchanged.

## Returning to one cursor

**Esc**, a cursor movement or a click in the SQL text ends simultaneous
editing. Each tab and buffer keeps its own cursors when you switch away.
While browsing results, **Esc** returns to SQL first.

**Ctrl+Z** works during editing or after **Esc**. It shares one undo slot
with [formatting](format.md). Further edits, clearing the buffer or loading
another draft replace or discard that undo. Before any change, **Ctrl+Z**
just clears the extra cursors.

Return to one cursor before running SQL (**F5**, **Ctrl+Enter**, **F6**),
formatting (**F10**), completing SQL (**F2**, **Ctrl+Space**) or opening
an external editor (**Ctrl+G**). Existing queries continue independently.
**Ctrl+X** still cancels a running query. Saving and estimated plans use
the whole draft.
