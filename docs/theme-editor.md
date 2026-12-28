# Preview and save a terminal theme

Open **Ctrl+K** in the browser or SQL editor, type **Edit theme** and press
**Enter**. The preview uses a sample query and grid. The **PROD** label and
error are examples. Nothing runs against a database.

Try **Down**, **Enter**, type `#B49CFF` and press **Enter** again. The accent
changes as soon as the color is valid. Compare the SQL keyword, selection
marker and selected cell. Use **Esc** to discard the draft or **Ctrl+S** to
save and apply it across tabs.

| Keys | Action |
| --- | --- |
| **Up/Down** or **j/k** | Move between settings. **Home/End** jump to the first or last. |
| **Left/Right** or **h/l** on Palette | Cycle through automatic, dark, light, terminal and the [built-in palettes](palettes.md). Existing overrides stay in place. |
| **Enter** on a color | Type or paste `#RRGGBB` or an ANSI index from `0` to `255`. **Ctrl+U** clears the input, **Enter** accepts it into the draft and **Esc** cancels that field. |
| **d** on a color | Remove the override marked `*` and inherit the palette value. |
| **Enter** on a style | Toggle bold, italic, icons or reduced motion. The preview itself is static. |
| **r** | Reset all changes to the appearance shown when the editor opened. |
| **Esc** outside a field | Close without changing the session or writing the configuration. |
| **Ctrl+S** outside a field | Save the appearance named in the header. |

The editor starts with the active session palette, including a selection
made with **t** or **Ctrl+K**. **Base** edits `appearance`. A named appearance
edits its entry in `appearance_profiles`. Saving leaves the startup
`appearance_profile` unchanged. Choose **Restore base appearance** or a
different profile in **Ctrl+K** before opening the editor to change targets.

Automatic detection stays active when you save **auto**. An enabled
[Omarchy palette](omarchy.md) retains its fallback and external colors.
Replacing it with another source requires **Ctrl+Y** after **Ctrl+S**.
The editor never changes your terminal font or palette files.
`LAZYDB_REDUCE_MOTION=1` still forces reduced motion.

## Reading the preview

At 32×12 the settings scroll above the sample. The marker beside a row and
column identifies the selection even without color. The editing controls
keep their original colors so you can undo a hard-to-read combination.

The contrast line shows the lowest [text contrast](terminal-cues.md#measured-contrast)
across the background, sidebar, bar and selection. **! Low** flags a known
pair below 4.5:1. ANSI indexes and native colors depend on the terminal.
Color reduction and reverse video can also affect what you see.
