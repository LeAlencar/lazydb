package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

// Only an environment variable reference or a local file path is persisted.
func (p printer) profiles(cfg *config.Config, args []string, o options) int {
	fail := func(code int, err error) int { return report(p.err, p.machine, code, err) }
	if len(args) == 0 || (len(args) == 1 && args[0] == "list") {
		names := make([]string, len(cfg.Connections))
		for i, c := range cfg.Connections {
			names[i] = c.Name
		}
		if err := p.names("connections", names); err != nil {
			return fail(1, err)
		}
		return 0
	}
	if len(args) != 2 {
		return fail(2, errors.New("usage: connections add NAME (--env VAR | --sqlite FILE) or connections remove NAME --yes"))
	}
	action, name := args[0], args[1]
	switch action {
	case "add":
		if (o.env == "") == (o.sqlite == "") {
			return fail(2, errors.New("choose --env VARIABLE or --sqlite FILE"))
		}
		for _, c := range cfg.Connections {
			if c.Name == name {
				return fail(2, fmt.Errorf("connection %q already exists", name))
			}
		}
		c := config.Connection{Name: name, Env: o.env, Production: o.production}
		if o.sqlite != "" {
			path, err := filepath.Abs(o.sqlite)
			if err != nil {
				return fail(1, err)
			}
			info, err := os.Stat(path)
			if err != nil {
				return fail(1, errors.New("cannot access SQLite file"))
			}
			if !info.Mode().IsRegular() {
				return fail(2, errors.New("expected a regular SQLite file"))
			}
			c.Driver, c.Database = "sqlite", path
		}
		if err := c.Validate(); err != nil {
			return fail(2, err)
		}
		cfg.AddConnection(c)
	case "remove":
		if !o.yes {
			return fail(2, errors.New("pass --yes to remove the saved profile"))
		}
		i, err := cfg.Find(name)
		if err != nil {
			return fail(2, err)
		}
		cfg.RemoveConnection(i)
	default:
		return fail(2, errors.New("expected connections list, add or remove"))
	}
	if err := config.Save(cfg); err != nil {
		return fail(1, err)
	}
	if p.machine {
		return output(p.out, p.err, map[string]string{"action": action, "name": name})
	}
	fmt.Fprintln(p.out, map[string]string{"add": "Saved", "remove": "Removed"}[action], render.Cell(name))
	return 0
}

func (p printer) drivers() int {
	if p.machine {
		return output(p.out, p.err, map[string]any{"drivers": config.Engines})
	}
	r := &db.QueryResult{Columns: []string{"Engine", "Driver", "Example"}}
	for _, e := range config.Engines {
		r.Rows = append(r.Rows, []string{e.Name, e.ID, e.Example})
	}
	if err := p.table(r); err != nil {
		return report(p.err, false, 1, err)
	}
	return 0
}
