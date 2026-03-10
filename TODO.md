# lazydb — Development Roadmap

> Phases are meant to be completed in order. Each phase produces a working, runnable state.

---

## Phase 0 — Project Setup ✅

- [x] Create directory structure (`cmd/`, `internal/`, components)
- [x] Initialize Go module (`go mod init`)
- [x] Write `README.md`
- [x] Write `TODO.md`
- [x] Scaffold skeleton Go files (compilable stubs)
- [x] Add all dependencies to `go.mod` via `go mod tidy`
- [x] Set up `.gitignore`
- [x] Verify `go build ./...` and `go vet ./...` pass
- [x] Add `cmd/lazydb/main.go` entry point

---

## Phase 1 — Config & Connection Store

> Goal: persist and load PostgreSQL connection details from disk.

- [x] Define `Config` struct with `[]Connection` slice (`internal/config/config.go`)
- [x] Implement `Load()` / `Save()` + `LoadFromPath()` / `SaveToPath()` (`internal/config/store.go`)
- [x] Create config directory on first run if it doesn't exist
- [x] Add `Validate()`, `AddConnection()`, `RemoveConnection()` helpers
- [x] Write unit tests: round-trip, missing file, permissions, DSN, validate (9 tests, all passing)

**Learning focus:** Go file I/O, `os.UserConfigDir()`, `encoding/json`

---

## Phase 2 — Connection Manager (huh form) ✅

> Goal: interactive form to add/select a PostgreSQL connection on first launch.

- [x] Build `connmanager.Model` using `huh.Form` with fields:
  - Name (string input)
  - Host (string input, default `localhost`)
  - Port (int input, default `5432`)
  - Database (string input)
  - Username (string input)
  - Password (string input, echo mode off)
  - SSL mode (select: disable / require / verify-full)
- [x] On submit: save to config, emit `ConnectionSavedMsg`, then actually connect to DB
- [x] Fix form data binding (heap-allocated `formData` struct to survive value receiver copies)
- [x] On cancel: quit or return to existing connection list
- [x] Show existing connections in a `bubbles/list` before "Add new"
- [x] Write unit tests (13 tests, all passing)

**Learning focus:** `huh` forms embedded in Bubble Tea, message passing

---

## Phase 3 — DB Layer ✅

> Goal: connect to PostgreSQL and introspect the schema.

- [x] `db.Connect(dsn string) (*pgxpool.Pool, error)` with ping check
- [ ] `db.ListDatabases(ctx, pool) ([]string, error)`
- [x] `db.ListSchemas(ctx, pool) ([]string, error)`
- [x] `db.ListTables(ctx, pool, schema) ([]TableInfo, error)` (includes views via `table_type`)
- [x] `db.DescribeTable(ctx, pool, schema, table) ([]ColumnInfo, error)` — name, type, nullable, default, pk
- [x] `db.ListIndexes(ctx, pool, schema, table) ([]IndexInfo, error)`
- [x] `db.ExecuteQuery(ctx, pool, sql) (*QueryResult, error)` — columns + rows
- [ ] Write unit tests with a test database (use `pgx` + `testcontainers-go` or mock)

**Learning focus:** `pgx/v5`, context propagation, `information_schema` queries

---

## Phase 4 — Sidebar Component ✅

> Goal: keyboard-navigable tree showing databases → schemas → tables/views.

- [x] `sidebar.Model` with schema/table tree using `bubbles/list`
- [x] Custom `list.Item` types for schemas and tables (with `[T]`/`[V]` icons)
- [x] Keyboard navigation: `j/k` move, `enter` selects table
- [ ] Filter with `/` (bubbles/list built-in filtering)
- [x] Emit `TableSelectedMsg{Schema, Table}` when user selects a table
- [x] Focus indicator: purple border when sidebar is active
- [ ] Loading spinner (`bubbles/spinner`) while fetching schema

**Learning focus:** Bubble Tea component composition, custom `list.Item`

---

## Phase 5 — Table Data Viewer ✅

> Goal: display table rows in a scrollable, navigable grid.

- [x] `tableview.Model` with 3 tabs: **Data**, **Structure**, **Indexes**
- [x] **Data tab**: use `bubbles/table` with dynamic columns from query result
- [x] Fetch first 200 rows on load (`LIMIT 200`)
- [x] **Structure tab**: columns list with `bubbles/table` (name, type, nullable, default, PK)
- [x] **Indexes tab**: indexes list with `bubbles/table` (name, columns, unique)
- [x] Tab switching with `1`/`2`/`3` keys
- [x] Focus indicator: purple border when main panel is active
- [x] Async loading with status bar feedback ("loading...", row count)
- [ ] Pagination: `n/p` for next/prev page
- [ ] Row count display: "Showing 1–200 of N rows"
- [ ] `bubbles/spinner` while query is running
- [ ] `y` to copy selected cell to clipboard (`golang.design/x/clipboard`)
- [ ] `r` to refresh data

**Learning focus:** `bubbles/table`, Bubble Tea commands for async DB calls

---

## Phase 6 — Query Editor

> Goal: write and run arbitrary SQL, see results inline.

- [ ] `queryeditor.Model` with `bubbles/textarea` for input
- [ ] Collapsible panel (toggle with `:`)
- [ ] `ctrl+enter` to execute query
- [ ] Results shown in `bubbles/viewport` below editor
- [ ] Error messages styled in red with `lipgloss`
- [ ] Query history: `ctrl+p/n` to cycle through previous queries
- [ ] Syntax highlighting (basic: keywords in bold via lipgloss)

**Learning focus:** `bubbles/textarea`, `bubbles/viewport`, command execution

---

## Phase 7 — Keybindings & Help Panel

> Goal: centralized, discoverable keybinding system.

- [ ] Define all keybindings in `internal/tui/keys.go` using `bubbles/key`
- [ ] `bubbles/help` component showing short/full help views
- [ ] `?` toggles full keybinding overlay
- [ ] Status bar shows context-sensitive key hints

**Learning focus:** `bubbles/key`, `bubbles/help`

---

## Phase 8 — Animations & Polish

> Goal: smooth UX with harmonica spring animations and consistent visual design.

- [ ] Sidebar panel slide animation using `harmonica.NewSpring`
- [ ] Query editor panel expand/collapse animation
- [ ] Lipgloss theme: define a full color palette (dark/light)
- [ ] Theme switching: `t` to toggle dark/light
- [ ] Consistent border styles throughout (lipgloss `Border()`)
- [ ] Window resize handling (`tea.WindowSizeMsg`)
- [ ] Status bar: show query execution time, row count, connection latency

**Learning focus:** `harmonica`, lipgloss layout, `tea.WindowSizeMsg`

---

## Phase 9 — Distribution

> Goal: release-ready single binary.

- [ ] Set up `goreleaser` for cross-platform builds (macOS, Linux, Windows)
- [ ] Add `Makefile` with `build`, `run`, `test`, `lint` targets
- [ ] Record demo GIF with `vhs` (Charmbracelet tape recorder)
- [ ] Add GIF to `README.md`
- [ ] CI with GitHub Actions: `go test ./...` on push
- [ ] Tag `v0.1.0` release

**Learning focus:** Go build tooling, goreleaser, CI/CD

---

## Backlog / Future Ideas

- [ ] MySQL / SQLite support (abstract `db` layer behind an interface)
- [ ] Export query results to CSV / JSON
- [ ] Table row insert/update/delete (with confirmation prompt via huh)
- [ ] Saved queries / snippets
- [ ] Connection via SSH tunnel
- [ ] `lazydb --version` and `lazydb --help` CLI flags
- [ ] Shell completions (`cobra` + completion commands)
