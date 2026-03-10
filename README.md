# lazydb

> A keyboard-driven terminal UI for PostgreSQL — browse databases, inspect schemas, and run queries without leaving your terminal.

```
┌──────────────────────────────────────────────────────────┐
│ lazydb v0.1.0                        [mydb @ localhost]  │
├──────────────┬───────────────────────────────────────────┤
│  SIDEBAR     │  MAIN PANEL                               │
│              │                                           │
│  Databases   │  id  │ name       │ email                │
│  > mydb      │  ────┼────────────┼──────────────────    │
│    schemas   │  1   │ alice      │ alice@example.com    │
│    > public  │  2   │ bob        │ bob@example.com      │
│      tables  │  3   │ carol      │ carol@example.com    │
│      views   │                                           │
├──────────────┴───────────────────────────────────────────┤
│  SELECT * FROM users LIMIT 50;                           │
├──────────────────────────────────────────────────────────┤
│  ? help  c connect  tab panel  : query  q quit           │
└──────────────────────────────────────────────────────────┘
```

Inspired by [lazygit](https://github.com/jesseduffield/lazygit) and [k9s](https://github.com/derailed/k9s). Built with the [Charmbracelet](https://charm.sh) ecosystem.

---

## Features

- **Connection manager** — save and switch between multiple PostgreSQL connections
- **Schema browser** — navigate databases → schemas → tables/views in a tree sidebar
- **Table viewer** — browse rows with keyboard navigation and pagination
- **Structure inspector** — view columns, types, constraints, and indexes
- **Query editor** — write and run SQL directly, results displayed in-place
- **Keyboard-first** — no mouse required, vim-style bindings throughout
- **Single binary** — no runtime dependencies, no Electron, no browser

---

## Installation

```bash
# From source
git clone https://github.com/lealencar/lazydb
cd lazydb
go build -o lazydb ./cmd/lazydb
./lazydb

# Install globally
go install github.com/lealencar/lazydb/cmd/lazydb@latest
```

**Requirements:** Go 1.22+, PostgreSQL 12+

---

## Quick Start

```bash
# First launch — opens the connection form
lazydb

# Connect directly with a DSN
lazydb --dsn "postgres://user:pass@localhost:5432/mydb"

# Connect with a saved connection name
lazydb --conn mydb
```

On first run, lazydb creates `~/.config/lazydb/config.json` where connections are saved.

---

## Keybindings

### Global

| Key | Action |
|-----|--------|
| `tab` / `shift+tab` | Switch focus between panels |
| `c` | Open connection manager |
| `:` | Toggle query editor |
| `?` | Toggle help |
| `q` / `ctrl+c` | Quit |

### Sidebar

| Key | Action |
|-----|--------|
| `j` / `↓` | Move down |
| `k` / `↑` | Move up |
| `enter` / `→` | Expand / select |
| `←` / `esc` | Collapse / go up |
| `/` | Filter |

### Table Viewer

| Key | Action |
|-----|--------|
| `j` / `k` | Navigate rows |
| `h` / `l` | Navigate columns |
| `g` / `G` | Jump to top / bottom |
| `r` | Refresh |
| `y` | Copy cell value |
| `1` `2` `3` | Switch tab (Data / Structure / Indexes) |

### Query Editor

| Key | Action |
|-----|--------|
| `ctrl+enter` | Execute query |
| `ctrl+r` | Clear editor |
| `esc` | Close editor |

---

## Tech Stack

| Library | Role |
|---------|------|
| [Bubble Tea v2](https://github.com/charmbracelet/bubbletea) | TUI framework (Elm Architecture) |
| [Bubbles v2](https://github.com/charmbracelet/bubbles) | UI components: list, table, textarea, spinner, viewport |
| [Lip Gloss v2](https://github.com/charmbracelet/lipgloss) | Terminal styling and layout |
| [Huh v2](https://github.com/charmbracelet/huh) | Connection setup forms |
| [Harmonica](https://github.com/charmbracelet/harmonica) | Spring-based animations |
| [pgx v5](https://github.com/jackc/pgx) | PostgreSQL driver |

---

## Architecture

```
cmd/lazydb/           Entry point
internal/
  tui/                Bubble Tea models (Elm Architecture)
    components/       Sidebar, TableView, QueryEditor, ConnManager, StatusBar
  db/                 PostgreSQL layer (connection, schema introspection, query execution)
  config/             Config struct + JSON persistence (~/.config/lazydb/config.json)
```

See [TODO.md](./TODO.md) for the development roadmap.

---

## Contributing

This project is a learning exercise for Go and the Charmbracelet TUI ecosystem. Issues and PRs are welcome.

## License

MIT
