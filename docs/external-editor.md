# Edit a SQL draft in an external editor

Press **Ctrl+G** while typing SQL, or open **Ctrl+K** and choose **Edit SQL in external editor**. lazydb hands the terminal to your editor with the whole draft from the active [SQL buffer](sql-buffers.md), including any text outside the selection.

## Try it with Neovim

```sh
VISUAL='nvim -n -i NONE' lazydb --demo
```

1. Press **:** and then **Ctrl+G**.
2. In Neovim, press **ggdG** and **i**, then type `SELECT 'hello' AS greeting;`.
3. Press **Esc**, type `:wq` and press **Enter**. The new draft appears in the SQL pane. The old results stay in place.
4. Review the draft and press **F5** when you want to run it. The usual production confirmation still applies.

Your editor saves a temporary copy. Press **Ctrl+S** back in lazydb to save the buffer to disk.

Quit without saving to keep the draft unchanged. In Neovim, use `:cq` to cancel even after writing the file. lazydb ignores edits on a nonzero exit, if the active tab or buffer changed or if the original draft changed. A successful save of an empty file clears the draft.

If **Ctrl+C** interrupts the editor and it exits with an error, lazydb keeps the original SQL and shows a cancellation notice. Press **Esc** to return to the draft. **Ctrl+C** typed in lazydb still follows the normal quit flow.

## Editor settings and privacy

lazydb uses the first nonblank value of `VISUAL`, then `EDITOR`. Set one to a trusted editor that waits until you finish, such as `nvim`, `nano` or `code --wait`. Quote paths or arguments containing spaces. lazydb splits quoted arguments, appends the SQL filename and launches the program directly. Shell expansions and pipelines are unavailable.

The draft is plain text in a private temporary directory. On Unix the directory starts with mode `0700` and the file with `0600`. lazydb removes the directory when the editor exits, including on failure. Editors and plugins may keep separate backups, swap files or history. The example disables Neovim's swap file and ShaDa history.

Use UTF-8 with spaces for indentation. The limit is 1 MiB and 10,000 lines. lazydb converts CRLF line endings to LF and rejects edits the SQL pane cannot preserve exactly, including tabs and control characters. Keep a separate copy of larger edits.
