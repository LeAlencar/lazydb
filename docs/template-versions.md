# Review and restore a report template

The [template editor](report-template-editor.md) can retain the previous
definition when replacing a file. **History starts off on every review.**
Press **h** on **Replace template?** to opt in for that replacement and
check **History ON** before confirming. Going back to edit resets the
choice. Saving a new name creates no history.

**Private history contains plain-text SQL**, including comments and
literals. Review the existing source for sensitive information before
opting in. Use typed markers for inputs. The archive contains only the
template name, replacement times and unbound source. No profile, preset
defaults, run parameters, rows, paths or schedule settings are copied in.
The editor rejects recognizable connection strings and credential
assignments for retention. It cannot identify every secret in arbitrary SQL.

## Try a change and undo it

On Linux, use a temporary configuration and synthetic data.

```sh
export XDG_CONFIG_HOME="$(mktemp -d)"
unset LAZYDB_DSN
mkdir -m 700 -p "$XDG_CONFIG_HOME/lazydb/reports"
cat > "$XDG_CONFIG_HOME/lazydb/reports/orders.sql" <<'SQL'
SELECT id, status FROM orders WHERE id >= {{first:int}}
SQL
lazydb --demo
```

1. Open **Ctrl+K → Report template editor → orders**. Change the marker
   to `{{minimum:int}}`. Press **Ctrl+P** and check the SQL and references.
   Press **h**, then **Ctrl+Y**. The saved version contains `first`.
2. Open **Ctrl+K**, type `versions`, select **Report template history**
   and choose **orders**. **Tab** cycles to older versions and **Shift+Tab**
   reverses direction. Check the UTC timestamp and parameter changes.
   Minus lines belong to the current template and plus lines to the
   selected version. Expect `- minimum (int)` and `+ first (int)`.
   The comparison shows the entire SQL with the changed block in one hunk.
3. Scroll with **Up/Down**, **PgUp/PgDn** or **Home/End**. At **End of
   review**, press **r**. Check the name and time. Optionally press **h**
   to retain the current SQL too. Only **Ctrl+Y** here restores the version.
   **Esc** returns to the diff. Another **Esc** closes it.
4. Check the restored marker offline with
   `lazydb report describe orders --json`. To delete **all** retained
   versions of this template, reopen the diff, press **Ctrl+D**, check
   the name and count and press **Ctrl+Y**. The active file stays in place.

## References and storage

- Replacement and version reviews show local [presets](report-presets.md)
  and [schedules](report-schedules.md) by name, including paused schedules
  and those using a matching preset. Names are compared case-insensitively
  to cover case-insensitive filesystems. References are a snapshot at open
  time across profiles. Unreadable files and missing presets can prevent a
  complete match. Recheck affected defaults and schedule plans separately.
  Review and restore never run SQL or modify those files.
- The last five opted-in replacements per name are kept newest first in
  `reports/.versions/NAME.json` beside the templates. The directory must
  be private (0700 on Unix), with private regular files (0600). Protect
  the parent directories and Windows ACLs. Symbolic links are rejected.
  This is independent of SQL history and report receipts. Deletion cannot
  remove external backups.
- A restore requires the original name, the reviewed current file and the
  reviewed history. If the template was removed or moved, you can still
  delete the history. Restore never creates a missing template. Reopen after
  changes. Invalid source must pass the editor's validation before restore.
- The editor serializes writers using the same staging file as ordinary
  saves. An opted-in backup is published before replacing the current SQL.
  A failure between the two file renames can leave a backup of the still
  current SQL. Inspect both before retrying. An interrupted write can also
  leave a private temporary file. Check for active writers before cleanup.
