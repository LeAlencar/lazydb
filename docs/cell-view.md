# Inspect one loaded cell

Press **i** on a cell in the table, a [record](records.md), SQL results
after **Ctrl+O**, or a saved report sample. In the browser you can also
choose **Inspect cell** in **Ctrl+K**. If a custom browser shortcut owns
**i**, use **Alt+I** in the grid. Offline interactive **render**, including
paged files, and **diff** use **i** too.

**Esc** or **q** closes the viewer. The original grid or record keeps its
scroll position, pin, selected field, row and search. The viewer reads
only the selected value as loaded, with any existing masks applied.
Opening, searching and scrolling issue no query or page request. The
viewer has no editing, export or clipboard commands.

## Try it in the demo

Run `lazydb --demo`, press **:** and **Ctrl+R**, then paste this query.

```sql
SELECT '{"city":"東京","city":"Lima"}' AS note,
       '<r><a>café</a></r>' AS doc,
       x'001bff41' AS bytes, NULL, '', 'NULL', zeroblob(4097);
```

1. Press **F5**, **Ctrl+O**, then **i**. Type `/city` and press **Enter**.
   **n** selects the second key. Both values are visible in source order.
2. Press **t** for quoted text, then **Esc**. Move right and press **i**
   for the XML view. Close it and repeat for the hex bytes `00 1b ff 41`.
3. Continue through SQL NULL, `""`, `"NULL"` and a 4,097-byte binary cell.
   The final cell reports truncation. **G** shows the end of its preview.

To reproduce the small monochrome terminal frame from source, run

```sh
GOFLAGS=-p=2 GOMAXPROCS=2 go test ./internal/tui -run '^TestCellViewDemo$' -count=1 -v
```

## Navigation and limits

| Key | Action |
| --- | --- |
| **↑ ↓** or **k j** | Scroll one wrapped line |
| **PgUp PgDn** | Scroll one screen |
| **Home End** or **g G** | Reach the beginning or end of the preview |
| **/**, type or paste, **Enter** | Find literal, case-sensitive text in the current display, including across soft wraps |
| **n N** | Cycle through non-overlapping matches in either direction |
| **Ctrl+U**, **Esc** while typing | Clear the input or cancel the new search. Submit an empty search to remove the previous one. |
| **t** | Switch between formatted JSON or XML and quoted text, repeating the search |
| **Esc** or **q** | Return to the original cell |

The size counts bytes of the loaded value. **truncated** beside the size
means the viewer shows a prefix of at most 64 KiB of text or 4 KiB of
binary data. **rows truncated** refers to the source result. The hex
view uses the driver's binary metadata and shows hexadecimal offsets.
Search accepts up to 128 bytes of input and stays within the preview.

Text uses quotes and visible escapes for control characters. Complete
UTF-8 JSON objects and arrays keep duplicate names, order and number
spelling. XML shows indented source tokens and omits whitespace-only
text between elements. Use **t** to review the original spacing. The
viewer never loads external resources or processes stylesheets or DTDs.
Malformed, unsupported or overly complex input falls back to escaped text.
Formatting allows 32 nested levels, 4,096 tokens and 256 KiB of formatted
output. Use the separate [JSON tree](json.md) for expandable paths.

To try a mask offline, pipe the following synthetic data to the viewer.
Press **i** on the first column. Only `[REDACTED]` is available to search.

```sh
printf '%s\n' '[{"note":"example","id":1}]' | lazydb render --interactive --mask note
```
