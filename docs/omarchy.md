# Use the active Omarchy palette

On Linux, run `lazydb config path` and add `"omarchy": true` to your
[appearance](../README.md#appearance) or to one named appearance profile.
The setting is off by default. This example keeps a custom accent and uses
the terminal theme when the palette is unavailable.

```json
{
  "appearance": {
    "omarchy": true,
    "theme": "terminal",
    "colors": { "accent": "#81E6C3" }
  }
}
```

Run `lazydb config check` to validate the JSON. The interactive browser
reads the palette at startup and whenever you apply that appearance with
**Ctrl+K**. After switching Omarchy themes, restart lazydb or reapply the
profile. **t** switches to lazydb's built-in dark or light colors for the
session. Your explicit `colors` always win, including after a toggle.

## What lazydb reads

lazydb reads `~/.local/state/omarchy/current/theme/colors.toml`. If that file
is missing, it tries `~/.config/omarchy/current/theme/colors.toml` for older
installations, respecting `XDG_CONFIG_HOME` for this second location. It only
reads a regular file of at most 16 KiB. The file itself cannot be a symlink.
lazydb never runs Omarchy commands or theme scripts and never writes to
either location.

The palette must contain distinct foreground and background colors. Colors
are quoted `#RRGGBB` strings in a flat TOML file. The first available key
in each row supplies the color.

| lazydb color | Omarchy keys, in order |
| --- | --- |
| `background` | `background`, `bg`, `color0` |
| `foreground` | `foreground`, `fg`, `color7` |
| `accent` | `accent`, `blue`, `color4` |
| `secondary` | `cyan`, `color6` |
| `error` | `red`, `color1` |
| `success` | `green`, `color2` |
| `warning` | `yellow`, `color3` |
| `sidebar` | `dark_background`, `dark_bg` |
| `bar` | `lighter_background`, `lighter_bg` |
| `selection` | `selection`, `selection_background` |
| `muted` | `dark_foreground`, `dark_fg`, `muted`, `color8` |
| `border` | `muted`, `color8` |

Missing optional colors use lazydb's dark or light defaults. The palette's
`mode` or legacy `theme_type` selects those defaults. Without either key,
lazydb infers the mode from the background. If Omarchy uses the foreground
or accent as its selection background, lazydb keeps its default selection
color so the selected text stays visible.

If the palette is missing, unreadable, oversized or invalid, lazydb quietly
uses the configured `theme` (`auto` by default). On other operating systems
lazydb skips the file lookup and uses that same fallback. You can share
the configuration across machines.
