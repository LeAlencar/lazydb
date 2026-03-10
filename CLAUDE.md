# LazyDB

Keyboard-driven terminal UI for PostgreSQL, built in Go with the Charmbracelet TUI ecosystem.

## Build / Test / Lint

```bash
go build ./...          # Build all packages
go test ./...           # Run all tests
go vet ./...            # Lint
gofmt -w .              # Format
```

No entry point yet (`cmd/lazydb/main.go` not created). No Makefile or CI.

## Project Structure

```
internal/
  config/    # Connection & Config structs, JSON persistence (~/.config/lazydb/)
  db/        # PostgreSQL layer (pgx v5): connect, schema introspection, query execution
  tui/       # Bubble Tea v2 root model, keybindings, styles
    components/
      sidebar/       # Database/schema/table tree explorer
      tableview/     # Data/Structure/Indexes tabs
      queryeditor/   # SQL editor with results viewport
      connmanager/   # Connection setup form (huh)
      statusbar/     # Bottom status bar
```

## Code Conventions

- **Architecture**: Elm-style (Bubble Tea). Each component has `Model` struct + `Init`, `Update`, `View`.
- **Naming**: PascalCase exported, camelCase unexported. ALL_CAPS for enum-like constants.
- **Errors**: Explicit `if err != nil` checks. Deferred cleanup (`defer rows.Close()`).
- **Files**: One main type per file. Tests use `_test.go` in same package.
- **Testing**: Table-driven tests, `t.TempDir()` for file I/O, helper functions like `sampleConn()`.
- **Styles**: Centralized color palette in `tui/styles.go`. Dark theme, hex color codes.
- **Config**: JSON with 0600 permissions at `~/.config/lazydb/config.json`.

## Dependencies

- Go 1.22+ (module: `github.com/lealencar/lazydb`)
- Bubble Tea v2, Bubbles v2, Lip Gloss v2, Huh v2 (Charmbracelet stack)
- pgx v5 (PostgreSQL driver)
- Requires PostgreSQL 12+
