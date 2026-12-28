package cli

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/secretref"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

func (p printer) profiles(cfg *config.Config, args []string, o options, in io.Reader) int {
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
		return fail(2, errors.New("usage: connections add NAME [--client NAME] (--keyring | --secret-ref REF | --op-item REF --op-driver DRIVER | --env VAR | --sqlite FILE), migrate NAME --keyring --yes or remove NAME --yes"))
	}
	action, name := args[0], args[1]
	if err := config.ValidateConnectionName(name); err != nil {
		return fail(2, err)
	}
	if cfg.IsClientAlias(name) {
		return fail(2, errors.New("client aliases are only for --conn, use a saved connection name"))
	}
	p.audit.Target(name, false)
	switch action {
	case "add":
		sources := 0
		for _, set := range []bool{o.keyring, o.secretRef != "", o.opFields.Item != "", o.env != "", o.sqlite != ""} {
			if set {
				sources++
			}
		}
		if sources != 1 {
			return fail(2, errors.New("choose one of --keyring, --secret-ref REF, --op-item REF, --env VARIABLE or --sqlite FILE"))
		}
		for _, c := range cfg.Connections {
			if c.Name == name {
				return fail(2, fmt.Errorf("connection %q already exists", name))
			}
		}
		next := *cfg
		if o.client != "" {
			if err := next.AddClientProfile(o.client, name); err != nil {
				return fail(2, err)
			}
		}
		c := config.Connection{Name: name, Env: o.env, SecretRef: secretref.Reference(o.secretRef), OPFields: o.opFields, Production: o.production}
		if o.sshEndpoint != "" {
			ssh, err := sshtunnel.Parse(o.sshEndpoint, o.knownHosts)
			if err != nil {
				return fail(2, err)
			}
			c.SSH = ssh
		}
		if o.keyring {
			dsn, err := readProfileDSN(in, p.err)
			if err == nil {
				err = next.AddKeyringProfile(c, dsn)
			}
			if errors.Is(err, config.ErrInvalidDSN) {
				return fail(2, profileError(err))
			}
			if err != nil {
				return fail(1, err)
			}
			*cfg = next
			break
		}
		if o.sqlite != "" {
			path, err := filepath.Abs(o.sqlite)
			if err != nil {
				return fail(1, err)
			}
			info, err := os.Stat(path)
			if err != nil {
				return fail(1, errcode.Classify(err, errcode.InvalidProfile).New("cannot access SQLite file"))
			}
			if !info.Mode().IsRegular() {
				return fail(2, errcode.InvalidProfile.New("expected a regular SQLite file"))
			}
			c.Driver, c.Database = "sqlite", path
		}
		if err := c.Validate(); err != nil {
			return fail(2, profileError(err))
		}
		next.Connections = slices.Clip(cfg.Connections)
		next.AddConnection(c)
		if err := config.Save(&next); err != nil {
			return fail(1, err)
		}
		*cfg = next
	case "migrate":
		if !o.keyring || !o.yes {
			return fail(2, errors.New("pass --keyring --yes to migrate an inline server profile"))
		}
		i, err := cfg.Find(name)
		if err != nil {
			return fail(2, profileError(err))
		}
		if err := cfg.MigrateKeyring(i); err != nil {
			if errors.Is(err, config.ErrNotMigratable) || errors.Is(err, config.ErrInvalidDSN) {
				return fail(2, profileError(err))
			}
			return fail(1, err)
		}
	case "remove":
		if !o.yes {
			return fail(2, errors.New("pass --yes to remove the saved profile"))
		}
		i, err := cfg.Find(name)
		if err != nil {
			return fail(2, profileError(err))
		}
		if err := cfg.DeleteProfile(i); err != nil {
			return fail(1, err)
		}
	default:
		return fail(2, errors.New("expected connections list, add, import, migrate or remove"))
	}
	if p.machine {
		receipt := map[string]string{"action": action, "name": name}
		if o.client != "" {
			receipt["client"] = o.client
		}
		return output(p.out, p.err, receipt)
	}
	if o.client != "" {
		fmt.Fprintln(p.out, "Saved", render.Cell(name), "for client", render.Cell(o.client))
		return 0
	}
	fmt.Fprintln(p.out, map[string]string{"add": "Saved", "migrate": "Migrated", "remove": "Removed"}[action], render.Cell(name))
	return 0
}

const maxProfileBytes = 64 << 10

// Read a single private URL. Never fall back to echoed input on a terminal
// or pass through an error from a reader that may contain part of the value.
func readProfileDSN(in io.Reader, prompt io.Writer) (string, error) {
	readErr := errors.New("could not read database URL privately from stdin")
	if in == nil {
		return "", readErr
	}
	var data []byte
	var err error
	if isTerminal(in) {
		data, err = readHiddenURL(in.(*os.File), prompt)
	} else {
		if f, ok := in.(*os.File); ok {
			// A failed terminal probe must not turn a console into an
			// ordinary (possibly echoed) input stream.
			if info, err := f.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
				return "", readErr
			}
		}
		data, err = io.ReadAll(io.LimitReader(in, maxProfileBytes+3))
		if bytes.HasSuffix(data, []byte("\n")) {
			data = bytes.TrimSuffix(data[:len(data)-1], []byte("\r"))
		}
	}
	defer clear(data)
	if err != nil {
		return "", readErr
	}
	if len(data) == 0 || len(data) > maxProfileBytes {
		return "", config.ErrInvalidDSN
	}
	return string(data), nil
}

// Switch off echo before displaying the prompt. Raw mode lets Ctrl+C cancel
// even though main intercepts SIGINT, and avoids canonical line truncation.
func readHiddenURL(file *os.File, prompt io.Writer) (data []byte, err error) {
	state, err := term.MakeRaw(file.Fd())
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, term.Restore(file.Fd(), state))
		fmt.Fprintln(prompt)
	}()
	if _, err = fmt.Fprint(prompt, "Database URL (hidden) > "); err != nil {
		return nil, err
	}
	r := bufio.NewReader(file)
	for {
		b, err := r.ReadByte()
		if err != nil {
			return data, err
		}
		switch b {
		case '\r', '\n':
			return data, nil
		case 3, 4: // Ctrl+C, Ctrl+D
			return data, io.EOF
		}
		// Consume an oversized line privately without storing a prefix.
		if len(data) > maxProfileBytes {
			continue
		}
		switch b {
		case 21: // Ctrl+U
			clear(data)
			data = data[:0]
		case '\b', 127:
			_, n := utf8.DecodeLastRune(data)
			data = data[:len(data)-n]
		default:
			data = append(data, b)
		}
	}
}

func (p printer) drivers() int {
	drivers := driverInfo()
	p.audit.Result(len(drivers), false)
	if p.machine {
		return output(p.out, p.err, map[string]any{"drivers": drivers})
	}
	r := &db.QueryResult{Columns: []string{"Engine", "Driver", "Example"}}
	for _, e := range drivers {
		if !e.Available {
			e.Example = "Unavailable (requires cgo and -tags duckdb)"
		}
		r.Rows = append(r.Rows, []string{e.Name, e.ID, e.Example})
	}
	if err := p.table(r); err != nil {
		return report(p.err, false, 1, err)
	}
	return 0
}
