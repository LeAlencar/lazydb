# Color presets

Open **Ctrl+K** in the browser or SQL editor, type the palette name and press **Enter** on the entry marked **preset**. This changes the colors across all tabs for this session. Your current color overrides, plain icons, editor draft and layout stay in place. Use **Restore base appearance** to reload the `appearance` object, or select a saved profile to reload that profile.

| Appearance | `theme` value | Variant |
| --- | --- | --- |
| [Catppuccin Mocha](https://catppuccin.com/palette/#mocha) | `catppuccin` | Mocha with mauve keywords and peach numbers |
| [Tokyo Night](https://github.com/folke/tokyonight.nvim/blob/main/lua/tokyonight/colors/night.lua) | `tokyo-night` | Night with blue keywords and lavender functions |
| [Gruvbox Dark](https://github.com/morhetz/gruvbox) | `gruvbox` | Dark medium with gold keywords and orange numbers |
| [Nord](https://www.nordtheme.com/docs/colors-and-palettes/) | `nord` | Polar Night background with frost blue accents |

## Start with a preset

Run `lazydb config path` and add the fields you want to your existing configuration. This example starts with Tokyo Night, changes the accent and uses plain navigation markers.

```json
{
  "appearance": {
    "theme": "tokyo-night",
    "colors": {"accent": "#89DDFF"},
    "icons": false
  }
}
```

If you use `appearance_profile`, set `theme` in that profile instead. Run `lazydb config check` and restart lazydb. See [appearance settings](../README.md#appearance) for all color keys and profile examples.

The default `auto` still follows the terminal background. You can also set `dark`, `light` or `terminal`. Terminal mode leaves the main canvas transparent and uses ANSI colors. Pressing **t** in the browser switches from any of the four dark presets to light, then alternates between dark and light.

## Contrast

See the [measured ratios and manual color-vision checks](terminal-cues.md#measured-contrast) for dark, light and all four presets.

The presets adapt the original colors for selected rows, SQL highlighting and the **PROD** label. Tests check a minimum [text contrast ratio of 4.5:1](https://www.w3.org/TR/WCAG22/#contrast-minimum) on the canvas, sidebar, bars and selection. These checks use the built-in RGB values. Custom overrides and terminals with limited color support can change the result.
